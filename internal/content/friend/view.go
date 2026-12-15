package friend

import "time"

// 视图（对外 JSON 形状；只含关系字段，用户画像由客户端另查）。
//
// 从 handler.go 拆出：这些 struct 是**协议契约**，不是 handler 逻辑。

type requestView struct {
	ID         int64     `json:"id"`
	FromUserID int64     `json:"fromUserId"`
	ToUserID   int64     `json:"toUserId"`
	Message    string    `json:"message"`
	Status     string    `json:"status"`
	CreatedAt  time.Time `json:"createdAt"`
	UpdatedAt  time.Time `json:"updatedAt"`
}

func toRequestView(r *Request) requestView {
	return requestView{ID: r.ID, FromUserID: r.FromUserID, ToUserID: r.ToUserID, Message: r.Message,
		Status: string(r.Status), CreatedAt: r.CreatedAt, UpdatedAt: r.UpdatedAt}
}

type friendView struct {
	UserID    int64     `json:"userId"`
	CreatedAt time.Time `json:"createdAt"`
}

type listResponse[T any] struct {
	Items []T    `json:"items"`
	Next  string `json:"next,omitempty"`
}
