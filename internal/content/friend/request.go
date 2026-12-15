package friend

// 请求体（入站 JSON 形状）。
//
// 从 handler.go 拆出：请求体是传输层契约，不是 handler 逻辑。

type sendBody struct {
	ToUserID int64  `json:"toUserId"`
	Message  string `json:"message"`
}
