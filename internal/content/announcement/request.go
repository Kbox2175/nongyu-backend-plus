package announcement

import "time"

// 请求体（入站 JSON 形状）。
//
// 从 handler.go 拆出：请求体是传输层契约，不是 handler 逻辑。

// createRequest 是管理端创建入参。字段名用 camelCase（Spec 的信封约定）。
type createRequest struct {
	Title         string       `json:"title"`
	Body          string       `json:"body"`
	EffectiveFrom *time.Time   `json:"effectiveFrom"`
	ExpiresAt     *time.Time   `json:"expiresAt"`
	Pinned        bool         `json:"pinned"`
	Audience      audienceView `json:"audience"`
	Publish       bool         `json:"publish"`
}

// updateRequest 用指针区分「没传」与「传了空」。
type updateRequest struct {
	Title              *string       `json:"title"`
	Body               *string       `json:"body"`
	EffectiveFrom      *time.Time    `json:"effectiveFrom"`
	ClearEffectiveFrom bool          `json:"clearEffectiveFrom"`
	ExpiresAt          *time.Time    `json:"expiresAt"`
	ClearExpiresAt     bool          `json:"clearExpiresAt"`
	Pinned             *bool         `json:"pinned"`
	Audience           *audienceView `json:"audience"`
	// Action 是状态机动作：publish / revoke。为空表示只改字段。
	Action string `json:"action"`
}
