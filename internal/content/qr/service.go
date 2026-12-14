package qr

// 二维码的签发与解析逻辑。

import (
	"context"
	"crypto/rand"
	"encoding/base32"
	"errors"
	"fmt"
	"strings"
	"time"

	"nongyu-backend-plus/internal/apperr"
)

// errNoRepo 表示二维码存储未接入（本地无库且没配内存实现时）。
//
// 用普通 error 而不是 apperr 的内部错误码：本仓没有 CodeInternal，
// 未预期的错误一律返回裸 error 由上层兜成 500。
var errNoRepo = errors.New("qr: 二维码存储未接入")

// 有效期。
//
// 个人码 7 天、群码 7 天——都是「贴出去让人扫」的场景，
// 太短会导致反复重发，太长会让泄露的码长期有效。
//
// 刻意不做「长期有效」：二维码一旦截图流出就不受控，
// 给一个上限能限制损失窗口。
const (
	userCodeTTL  = 7 * 24 * time.Hour
	groupCodeTTL = 7 * 24 * time.Hour
	// codeLen 是随机码的字节数。base32 编码后约 16 字符。
	//
	// 16 字符 × 5 bit = 80 bit 熵，暴力枚举不可行；
	// 再长会让二维码变密，扫起来更费劲。
	codeLen = 10
)

// Service 是二维码域的服务。
type Service struct {
	repo  Repo
	clock func() time.Time
}

// Options 构造参数。
type Options struct {
	Repo  Repo
	Clock func() time.Time
}

// New 构造服务。clock 为 nil 时用系统时间。
func New(o Options) *Service {
	clock := o.Clock
	if clock == nil {
		clock = time.Now
	}
	return &Service{repo: o.Repo, clock: clock}
}

// IssueInput 是签发一张码的入参。
type IssueInput struct {
	Kind     Kind
	TargetID int64
	IssuedBy int64
	// Refresh 为真时先吊销该目标的所有有效码。
	//
	// 个人码刷新与群码刷新都用它：不吊销的话「刷新」只是多发一张，
	// 旧码仍然有效，用户以为旧的失效了其实没有。
	Refresh bool
}

// Issue 签发一张二维码。
func (s *Service) Issue(ctx context.Context, in IssueInput) (*Token, error) {
	if s.repo == nil {
		return nil, errNoRepo
	}
	if !in.Kind.Valid() {
		return nil, apperr.Errorf(apperr.CodeValidationFailed, "kind 取值非法")
	}
	if in.TargetID <= 0 || in.IssuedBy <= 0 {
		return nil, apperr.Errorf(apperr.CodeValidationFailed, "目标或签发人非法")
	}

	now := s.clock()
	if in.Refresh {
		if _, err := s.repo.RevokeByTarget(ctx, in.Kind, in.TargetID, now); err != nil {
			return nil, err
		}
	}

	code, err := newCode()
	if err != nil {
		return nil, fmt.Errorf("生成二维码失败: %w", err)
	}

	ttl := groupCodeTTL
	if in.Kind == KindUser {
		ttl = userCodeTTL
	}

	t := &Token{
		Code:      code,
		Kind:      in.Kind,
		TargetID:  in.TargetID,
		IssuedBy:  in.IssuedBy,
		ExpiresAt: now.Add(ttl),
		CreatedAt: now,
	}
	if err := s.repo.Create(ctx, t); err != nil {
		return nil, err
	}
	return t, nil
}

// IssueOrReuse 返回某目标当前有效的码；没有才新建。
//
// ## 为什么不每次都新建
//
// 用户每打开一次「我的二维码」页面就签一张新码，会让有效码的数量
// 随使用次数线性增长——泄露面也跟着增长，而用户完全没有感知。
// 复用同一张码让「我的码」真的是「我的那一张码」。
//
// 想要换码时显式调 RevokeByTarget 再 IssueOrReuse。
func (s *Service) IssueOrReuse(ctx context.Context, kind Kind, targetID, issuedBy int64) (*Token, error) {
	if s.repo == nil {
		return nil, errNoRepo
	}
	now := s.clock()

	// 找一张该目标当前有效的码。
	// 没有「按目标查单条」的接口，用 RevokeByTarget 的反向不合适，
	// 所以这里依赖 Repo 的 ListActiveByTarget。
	if t, err := s.repo.ListActiveByTarget(ctx, kind, targetID); err == nil && t != nil && t.Usable(now) {
		return t, nil
	}

	return s.Issue(ctx, IssueInput{Kind: kind, TargetID: targetID, IssuedBy: issuedBy})
}

// IssueGroup 为群签发二维码（实现 chat.QRIssuer）。
//
// 与 IssueOrReuse 的区别：群码允许显式刷新（吊销旧码），
// 因为群主换码是正常需求（旧码贴到了不该贴的地方）。
func (s *Service) IssueGroup(ctx context.Context, convID, ownerID int64, refresh bool) (string, time.Time, error) {
	if refresh {
		t, err := s.Issue(ctx, IssueInput{
			Kind: KindGroup, TargetID: convID, IssuedBy: ownerID, Refresh: true,
		})
		if err != nil {
			return "", time.Time{}, err
		}
		return t.Code, t.ExpiresAt, nil
	}
	// 不刷新：复用当前有效码。
	t, err := s.IssueOrReuse(ctx, KindGroup, convID, ownerID)
	if err != nil {
		return "", time.Time{}, err
	}
	return t.Code, t.ExpiresAt, nil
}

// RevokeByTarget 吊销某目标的全部有效码，返回吊销数量。
func (s *Service) RevokeByTarget(ctx context.Context, kind Kind, targetID int64) (int64, error) {
	if s.repo == nil {
		return 0, errNoRepo
	}
	return s.repo.RevokeByTarget(ctx, kind, targetID, s.clock())
}

// Resolve 按码反查目标。
//
// 三种失败要区分开，因为给用户的提示不同：
//   - 不存在 → 「无效的二维码」
//   - 已过期 → 「二维码已过期，请让对方重新生成」
//   - 已吊销 → 「二维码已失效」
//
// 合成一个「无效」会让用户无从判断该做什么。
func (s *Service) Resolve(ctx context.Context, code string) (*Token, error) {
	code = strings.TrimSpace(code)
	if code == "" {
		return nil, apperr.Errorf(apperr.CodeValidationFailed, "缺少 code")
	}
	if s.repo == nil {
		return nil, errNoRepo
	}

	t, err := s.repo.FindByCode(ctx, code)
	if err != nil {
		if err == ErrTokenNotFound {
			return nil, apperr.Errorf(apperr.CodeNotFound, "无效的二维码")
		}
		return nil, err
	}

	now := s.clock()
	if t.RevokedAt != nil {
		return nil, apperr.Errorf(apperr.CodeNotFound, "二维码已失效")
	}
	if t.Expired(now) {
		return nil, apperr.Errorf(apperr.CodeNotFound, "二维码已过期，请让对方重新生成")
	}
	return t, nil
}

// Revoke 吊销一张码（幂等）。
func (s *Service) Revoke(ctx context.Context, code string) error {
	if s.repo == nil {
		return errNoRepo
	}
	err := s.repo.Revoke(ctx, strings.TrimSpace(code), s.clock())
	if err == ErrTokenNotFound {
		return nil // 幂等：已经不存在等于已经失效
	}
	return err
}

// newCode 生成一个随机短码。
//
// 用 crypto/rand 而不是 math/rand：后者是可预测的，
// 猜到一个码就能枚举其他人的码。
//
// base32 去掉了容易混淆的字符集问题（无 0/O、1/I 的歧义在这里不适用，
// 因为 base32 本身就不含 0 和 1），且全大写便于口头转述。
func newCode() (string, error) {
	b := make([]byte, codeLen)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	enc := base32.StdEncoding.WithPadding(base32.NoPadding)
	return enc.EncodeToString(b), nil
}
