package message

// 请求体（入站 JSON 形状）。
//
// 从 handler.go 拆出：请求体是传输层契约，不是 handler 逻辑。

// createRequest 是 POST /messages 的入参。
//
// senderId **故意不在请求体里**：实名可见的内部信，发送者只能由会话注入，
// 客户端自报会被忽略（ShouldBindJSON 没有该字段，JSON 里多写也不会覆盖）。
type createRequest struct {
	Kind        string `json:"kind"`
	RecipientID int64  `json:"recipientId"`
	Title       string `json:"title"`
	Body        string `json:"body"`
}
