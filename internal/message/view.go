package message

import "time"

// 响应体（对外 JSON 形状）。
//
// 从 handler.go 拆出：这些 struct 是**协议契约**，不是 handler 逻辑。

// messageView 是客户端看到的消息形状，字段名一律 camelCase（Spec 信封约定）。
//
// readAt / deletedAt **不用 omitempty**：nil 时显式输出 null，客户端才能观察到
// 「通知 upsert 把 readAt 重置为 null（变回未读）」这一外部可观察行为。
// source* / senderId 用 omitempty：内部信没有 source、通知没有实名发送者。
type messageView struct {
	ID             int64      `json:"id"`
	RecipientID    int64      `json:"recipientId"`
	Kind           string     `json:"kind"`
	SourceDomain   string     `json:"sourceDomain,omitempty"`
	SourceObjectID string     `json:"sourceObjectId,omitempty"`
	Title          string     `json:"title"`
	Body           string     `json:"body"`
	Hits           int        `json:"hits"`
	ReadAt         *time.Time `json:"readAt"`
	DeletedAt      *time.Time `json:"deletedAt"`
	CreatedAt      time.Time  `json:"createdAt"`
	SenderID       int64      `json:"senderId,omitempty"`
}

func toView(m *Message) messageView {
	return messageView{
		ID: m.ID, RecipientID: m.RecipientID, Kind: string(m.Kind),
		SourceDomain: m.SourceDomain, SourceObjectID: m.SourceObjectID,
		Title: m.Title, Body: m.Body, Hits: m.Hits,
		ReadAt: m.ReadAt, DeletedAt: m.DeletedAt, CreatedAt: m.CreatedAt,
		SenderID: m.SenderID,
	}
}

type listResponse struct {
	Items []messageView `json:"items"`
	Next  string        `json:"next,omitempty"`
}
