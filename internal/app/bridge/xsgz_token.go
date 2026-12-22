package bridge

// XSGZTokenSource 用服务端保管的 go-admin-tgt 现换学工 access token。
//
// 为什么放在装配层：xsgz 包不 import schoolauth（避免与学校认证互相依赖），
// 所以「取 tgt → 换 token」这两步的桥接放在 composition root。
//
// 换 token 走的是现有 FetchToken（/gateway/xg-agg-pc/cas/login），2026-12-22
// 已实测该 token 可以直接调移动端 sign-in 子应用，无需再 EnterHall。

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"nongyu-backend-plus/internal/platform"
	"nongyu-backend-plus/internal/school/schoolauth"
	"nongyu-backend-plus/internal/school/xsgz"
)

// XSGZTokenSource 实现 xsgz.TokenSource。
type XSGZTokenSource struct {
	TGT  *schoolauth.TGTManager
	Doer platform.HTTPDoer
}

// 编译期断言：桥接必须满足 xsgz.TokenSource。
var _ xsgz.TokenSource = XSGZTokenSource{}

// NewXSGZTokenSource 构造桥接；mgr 为 nil 时 Token 返回 ErrSchoolAuth。
func NewXSGZTokenSource(mgr *schoolauth.TGTManager, doer platform.HTTPDoer) XSGZTokenSource {
	return XSGZTokenSource{TGT: mgr, Doer: doer}
}

// Token 取该用户的学校 tgt（必要时续期），再用它换学工 access token。
func (s XSGZTokenSource) Token(ctx context.Context, userID string) (string, error) {
	if s.TGT == nil {
		return "", fmt.Errorf("%w：tgt 保管未启用", xsgz.ErrSchoolAuth)
	}
	tgt, err := s.TGT.EnsureFresh(ctx, userID, schoolauth.Credential{})
	if err != nil {
		// 本地没有记录、记录被学校判失效、或没有可用 tgt：都属于「要重新走学校登录」。
		if errors.Is(err, schoolauth.ErrCredentialRejected) ||
			platform.IsNotFound(err) ||
			strings.Contains(err.Error(), "没有可用的 tgt") {
			return "", fmt.Errorf("%w：%v", xsgz.ErrSchoolAuth, err)
		}
		return "", err
	}
	token, err := xsgz.FetchToken(ctx, s.Doer, "", tgt, schoolauth.DecryptYWTB)
	if err != nil {
		return "", fmt.Errorf("换学工 token 失败：%w", err)
	}
	return token, nil
}
