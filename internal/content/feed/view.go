package feed

import "time"

// 响应体（对外 JSON 形状）。
//
// 从 handler.go 拆出：这些 struct 是**协议契约**，不是 handler 逻辑。

// errorResponse 与其它域保持同形。
type errorResponse struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

// itemView 是单条内容的对外视图。
//
// 不直接序列化 Item：里面 Payload 是 []byte（会被 base64 成乱码），
// 且将来可能加内部字段（排序权重等）不该透出去。
type itemView struct {
	ID         int64  `json:"id"`
	SourceType string `json:"sourceType"`
	SourceID   int64  `json:"sourceId"`
	Title      string `json:"title"`
	Summary    string `json:"summary,omitempty"`
	CoverURL   string `json:"coverUrl,omitempty"`

	FeedAt    string `json:"feedAt"`
	Pinned    bool   `json:"pinned"`
	ExpiresAt string `json:"expiresAt,omitempty"`

	Sponsored bool `json:"sponsored,omitempty"`

	ClickCount    int `json:"clickCount"`
	LikeCount     int `json:"likeCount"`
	FavoriteCount int `json:"favoriteCount"`
	ReplyCount    int `json:"replyCount"`

	// Payload 原样透出为 JSON（不是 base64 串）。
	// 各源特有字段由客户端按 sourceType 解释。
	Payload any `json:"payload,omitempty"`
}

// listResponse 是 GET /feed 的响应。
type listResponse struct {
	Items   []itemView `json:"items"`
	Next    string     `json:"next,omitempty"`
	HasMore bool       `json:"hasMore"`

	// Refresh 只在「无条件第一页且数据过期」时出现。
	//
	// 客户端拿到它就按 recipe 抓 i川农，再 POST 回灌端点（带 ingestToken）。
	// 其它情况（翻页/筛选/搜索/数据还新）该字段为空。
	Refresh *RefreshHint `json:"refresh,omitempty"`
}

func viewOf(it *Item) itemView {
	v := itemView{
		ID:            it.ID,
		SourceType:    string(it.SourceType),
		SourceID:      it.SourceID,
		Title:         it.Title,
		Summary:       it.Summary,
		CoverURL:      it.CoverURL,
		FeedAt:        it.FeedAt.UTC().Format(time.RFC3339),
		Pinned:        it.Pinned,
		Sponsored:     it.Sponsored,
		ClickCount:    it.ClickCount,
		LikeCount:     it.LikeCount,
		FavoriteCount: it.FavoriteCount,
		ReplyCount:    it.ReplyCount,
	}
	if it.ExpiresAt != nil {
		v.ExpiresAt = it.ExpiresAt.UTC().Format(time.RFC3339)
	}
	// Payload 是原始 JSON 字节，直接作为 any 传给 gin 会被 base64。
	// 这里保留原始字节由 gin 的 json 编码处理需要先解成 any；
	// 解析失败时丢空——payload 是附加信息，不值得因此让整条内容不可见。
	if len(it.Payload) > 0 {
		var raw any
		if err := jsonUnmarshal(it.Payload, &raw); err == nil {
			v.Payload = raw
		}
	}
	return v
}
