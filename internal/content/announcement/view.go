package announcement

import "time"

// 响应体（对外 JSON 形状）。
//
// 从 handler.go 拆出：这些 struct 是**协议契约**，不是 handler 逻辑。

// publicView 是读者侧看到的公告形状。
//
// 刻意不含 status / publishRevision / audience：草稿与撤回对读者不可见，
// 受众条件也不应把「这条只发给某些人」暴露给读者。
type publicView struct {
	ID            int64      `json:"id"`
	Title         string     `json:"title"`
	Body          string     `json:"body"`
	PublishedAt   *time.Time `json:"publishedAt"`
	EffectiveFrom *time.Time `json:"effectiveFrom"`
	ExpiresAt     *time.Time `json:"expiresAt"`
	Pinned        bool       `json:"pinned"`
}

// adminView 是管理端看到的公告形状，多出状态、修订号与受众。
type adminView struct {
	ID              int64        `json:"id"`
	Title           string       `json:"title"`
	Body            string       `json:"body"`
	Status          string       `json:"status"`
	PublishedAt     *time.Time   `json:"publishedAt"`
	EffectiveFrom   *time.Time   `json:"effectiveFrom"`
	ExpiresAt       *time.Time   `json:"expiresAt"`
	Pinned          bool         `json:"pinned"`
	PublishRevision int          `json:"publishRevision"`
	Audience        audienceView `json:"audience"`
}

type audienceView struct {
	Scope   string `json:"scope"`
	Roles   []int  `json:"roles,omitempty"`
	College string `json:"college,omitempty"`
	Grade   string `json:"grade,omitempty"`
}

func toPublic(a *Announcement) publicView {
	return publicView{
		ID: a.ID, Title: a.Title, Body: a.Body,
		PublishedAt: a.PublishedAt, EffectiveFrom: a.EffectiveFrom,
		ExpiresAt: a.ExpiresAt, Pinned: a.Pinned,
	}
}

func toAdmin(a *Announcement) adminView {
	return adminView{
		ID: a.ID, Title: a.Title, Body: a.Body, Status: string(a.Status),
		PublishedAt: a.PublishedAt, EffectiveFrom: a.EffectiveFrom,
		ExpiresAt: a.ExpiresAt, Pinned: a.Pinned,
		PublishRevision: a.PublishRevision,
		Audience: audienceView{
			Scope: string(a.Audience.Scope), Roles: a.Audience.Roles,
			College: a.Audience.College, Grade: a.Audience.Grade,
		},
	}
}

// listResponse 是读者侧列表响应。信封只带 code（成功时为空且在 JSON 里省略），
// 数据放 items —— 与仓库既有端点「直接回业务字段」的风格一致。
type listResponse struct {
	Items []publicView `json:"items"`
	Next  string       `json:"next,omitempty"`
}

type adminListResponse struct {
	Items []adminView `json:"items"`
	Next  string      `json:"next,omitempty"`
}
