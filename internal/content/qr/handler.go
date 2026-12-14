package qr

// 二维码的 HTTP 端点。
//
// ## 路由分组
//
// 全部挂在**会话**路由上：二维码是「我签发我的码」「我扫一个码」，
// 都需要身份。匿名扫码（不登录先看预览）刻意不做——那会让
// 「谁扫过我的码」完全不可追踪。

import (
	"net/http"

	"github.com/gin-gonic/gin"

	"nongyu-backend-plus/internal/apperr"
)

// CtxUserIDOf 从请求上下文取当前用户 id。
type CtxUserIDOf func(c *gin.Context) (int64, bool)

// TargetInfo 是解析结果的**目标侧**信息，由装配层提供。
//
// qr 包不知道「用户」和「群」长什么样（那是 friend / chat 的事），
// 所以解析后的预览信息由外部填。这样加新的目标类型时
// 只需注册一个新的 TargetResolver，本包不用改。
type TargetInfo struct {
	// Title 是展示名：昵称或群名。
	Title string
	// AvatarURL 可选。
	AvatarURL string
	// MemberCount 群聊才有意义。
	MemberCount int
	// Exists 为假表示目标已不存在（用户注销 / 群解散）。
	//
	// 码还在但目标没了，是必须处理的情况：否则客户端会弹出
	// 一张空白的确认卡。
	Exists bool
}

// TargetResolver 按 (kind, targetID) 取目标预览信息。
//
// viewerID 传进去是因为「是否已是好友 / 是否已在群」这类判断
// 与观察者有关——同一个码，好友扫和陌生人扫看到的不一样。
type TargetResolver func(c *gin.Context, kind Kind, targetID, viewerID int64) (TargetInfo, error)

// Relations 描述观察者与目标的关系。
type Relations struct {
	// IsFriend 仅 kind=user 有意义。
	IsFriend bool `json:"isFriend"`
	// AlreadyJoined 仅 kind=group 有意义。
	AlreadyJoined bool `json:"alreadyJoined"`
}

// RelationResolver 判断观察者与目标的关系。
type RelationResolver func(c *gin.Context, kind Kind, targetID, viewerID int64) Relations

// RegisterSession 挂载二维码端点。
//
//	resolveTarget / resolveRelation 由装配层注入（见 internal/app）。
//	两者都可为 nil：为 nil 时解析只返回裸信息，不影响主流程。
func RegisterSession(r gin.IRouter, svc *Service, userIDOf CtxUserIDOf,
	resolveTarget TargetResolver, resolveRelation RelationResolver) {
	h := &handler{
		svc: svc, userIDOf: userIDOf,
		resolveTarget: resolveTarget, resolveRelation: resolveRelation,
	}
	r.GET("/social/qr/me", h.myCode)
	r.POST("/social/qr/resolve", h.resolve)
	r.DELETE("/social/qr/me", h.revokeMyCode)
}

type handler struct {
	svc             *Service
	userIDOf        CtxUserIDOf
	resolveTarget   TargetResolver
	resolveRelation RelationResolver
}

// codeResp 是签发码的响应。
type codeResp struct {
	Code      string `json:"code"`
	ExpiresAt string `json:"expiresAt"`
}

// myCode 返回我的个人二维码。
//
// 已有有效码就复用，没有才新建——否则用户每打开一次页面就多一张
// 有效码，泄露面随使用次数线性增长。
func (h *handler) myCode(c *gin.Context) {
	me, ok := h.userIDOf(c)
	if !ok {
		apperr.WriteGin(c, apperr.Errorf(apperr.CodeUnauthorized, "缺少已认证身份"))
		return
	}

	t, err := h.svc.IssueOrReuse(c.Request.Context(), KindUser, me, me)
	if err != nil {
		apperr.WriteGin(c, err)
		return
	}
	c.JSON(http.StatusOK, codeResp{
		Code:      t.Code,
		ExpiresAt: t.ExpiresAt.Format("2006-01-02T15:04:05Z07:00"),
	})
}

// revokeMyCode 吊销我的个人码（换一张新的前先失效旧的）。
func (h *handler) revokeMyCode(c *gin.Context) {
	me, ok := h.userIDOf(c)
	if !ok {
		apperr.WriteGin(c, apperr.Errorf(apperr.CodeUnauthorized, "缺少已认证身份"))
		return
	}
	if _, err := h.svc.RevokeByTarget(c.Request.Context(), KindUser, me); err != nil {
		apperr.WriteGin(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"ok": true})
}

type resolveReq struct {
	Code string `json:"code"`
}

// resolveResp 是统一解析的响应：客户端据此弹出确认卡。
type resolveResp struct {
	Kind          string `json:"kind"`
	TargetID      int64  `json:"targetId"`
	Title         string `json:"title"`
	AvatarURL     string `json:"avatarUrl,omitempty"`
	MemberCount   int    `json:"memberCount,omitempty"`
	IsFriend      bool   `json:"isFriend"`
	AlreadyJoined bool   `json:"alreadyJoined"`
}

// resolve 统一解析一个码。
func (h *handler) resolve(c *gin.Context) {
	me, ok := h.userIDOf(c)
	if !ok {
		apperr.WriteGin(c, apperr.Errorf(apperr.CodeUnauthorized, "缺少已认证身份"))
		return
	}
	var in resolveReq
	if err := c.ShouldBindJSON(&in); err != nil {
		apperr.WriteGin(c, apperr.Errorf(apperr.CodeValidationFailed, "请求体非法"))
		return
	}

	t, err := h.svc.Resolve(c.Request.Context(), in.Code)
	if err != nil {
		apperr.WriteGin(c, err)
		return
	}

	out := resolveResp{Kind: string(t.Kind), TargetID: t.TargetID}

	// 目标预览：由装配层注入的解析器提供。
	if h.resolveTarget != nil {
		info, err := h.resolveTarget(c, t.Kind, t.TargetID, me)
		if err != nil {
			apperr.WriteGin(c, err)
			return
		}
		if !info.Exists {
			// 码有效但目标没了（用户注销 / 群解散）。
			// 报 not_found 而不是返回空标题——让客户端能给出准确提示。
			apperr.WriteGin(c, apperr.Errorf(apperr.CodeNotFound, "该二维码对应的对象已不存在"))
			return
		}
		out.Title = info.Title
		out.AvatarURL = info.AvatarURL
		out.MemberCount = info.MemberCount
	}

	if h.resolveRelation != nil {
		rel := h.resolveRelation(c, t.Kind, t.TargetID, me)
		out.IsFriend = rel.IsFriend
		out.AlreadyJoined = rel.AlreadyJoined
	}

	c.JSON(http.StatusOK, out)
}
