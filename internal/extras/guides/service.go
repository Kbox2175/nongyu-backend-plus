package guides

import (
	"context"
	"time"

	"nongyu-backend-plus/internal/apperr"
)

// Service 是引导配置的业务门面。
type Service struct {
	repo Repo
	now  func() time.Time
}

// New 构造 Service。
func New(repo Repo) *Service {
	if repo == nil {
		panic("guides: New 需要非 nil 的 Repo")
	}
	return &Service{repo: repo, now: time.Now}
}

// WithClock 注入时钟（测试用）。
func (s *Service) WithClock(now func() time.Time) *Service {
	s.now = now
	return s
}

// Get 取一份引导配置。
//
// 注意**不检查用户是否已看过**：
// 契约要求「seenVersion < version 时客户端触发」，但那是客户端的判定；
// 服务端始终返回配置（否则客户端没法知道 version）。
func (s *Service) Get(ctx context.Context, key string) (*Guide, error) {
	if err := ValidateKey(key); err != nil {
		// key 不合法与「不存在」都按不存在处理（不暴露「这个 key 格式不对」
		// 这类信号——它不是安全边界，只是避免把 400/404 混着返回）。
		return nil, ErrNotFound
	}
	return s.repo.Get(ctx, key)
}

// SeenRequest 是上报已看/已跳过的入参。
type SeenRequest struct {
	Version int  `json:"version"`
	Skipped bool `json:"skipped"`
}

// MarkSeen 记录「某用户已看到/跳过某 guide 的某版本」。
//
// 校验 version 合法（≥1）且不高于配置当前版本——
// 高于配置版本说明客户端搞错了（或配置回滚过），记下来会让
// 「seenVersion < version」判定永远为假、引导再也不展示。
func (s *Service) MarkSeen(ctx context.Context, userID int64, key string, in SeenRequest) error {
	if userID <= 0 {
		return apperr.Errorf(apperr.CodeUnauthorized, "缺少已认证身份")
	}
	if err := ValidateKey(key); err != nil {
		return apperr.Errorf(apperr.CodeValidationFailed, "%s", "guideKey 不合法")
	}
	if in.Version < 1 {
		return apperr.Errorf(apperr.CodeValidationFailed, "version 必须 ≥ 1")
	}

	g, err := s.repo.Get(ctx, key)
	if err != nil {
		return err
	}
	// 客户端上报的版本不能超过配置当前版本。
	// 允许相等（正常情况），不允许更高（客户端读到了未来版本或配置被回滚）。
	if in.Version > g.Version {
		return apperr.Errorf(apperr.CodeValidationFailed,
			"version 超过配置当前版本（当前 %d）", g.Version)
	}
	return s.repo.MarkSeen(ctx, userID, key, in.Version, in.Skipped)
}

// SeenVersion 返回某用户对某 guide 已见的最高版本。
func (s *Service) SeenVersion(ctx context.Context, userID int64, key string) (int, error) {
	return s.repo.SeenVersion(ctx, userID, key)
}

// Upsert 写入/更新一份配置（管理端）。
func (s *Service) Upsert(ctx context.Context, g *Guide) error {
	if err := ValidateKey(g.GuideKey); err != nil {
		return apperr.Errorf(apperr.CodeValidationFailed, "%s", err.Error())
	}
	if g.Version < 1 {
		return apperr.Errorf(apperr.CodeValidationFailed, "version 必须 ≥ 1")
	}
	if err := validateSteps(g.Steps); err != nil {
		return apperr.Errorf(apperr.CodeValidationFailed, "%s", err.Error())
	}
	return s.repo.Upsert(ctx, g)
}
