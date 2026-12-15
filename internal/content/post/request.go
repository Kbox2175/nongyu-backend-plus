package post

// 请求体（入站 JSON 形状）。
//
// 从 handler.go 拆出：请求体是传输层契约，不是 handler 逻辑。
// 匿名 struct（此前写在 patchHandler / adminUpdateHandler 里）在此命名，
// 内容不变，仅提升为可复用、可独立演进的类型。

// createRequest 是 POST /posts 的请求体。
type createRequest struct {
	Board       string   `json:"board"`
	Title       string   `json:"title"`
	Body        string   `json:"body"`
	Attachments []string `json:"attachments"`
	// Anonymous 为真时对外不展示作者。省略即 false（实名），
	// 与历史行为一致——老客户端不传这个字段也不受影响。
	Anonymous bool `json:"anonymous"`
	// Detail 是该类型的结构化字段（形状由规则表决定，服务端校验并剔除多余键）。
	Detail map[string]any `json:"detail"`
}

// updateRequest 是 PATCH /posts/:id 与 PATCH /admin/posts/:id 共用的请求体。
//
// 三个字段都是指针：nil 表示「没传、别改」，与零值（空串/空数组）区分开。
// 这是 PATCH 语义的关键——空串是「清空标题」，不传是「标题不动」。
type updateRequest struct {
	Title       *string        `json:"title"`
	Body        *string        `json:"body"`
	Attachments *[]string      `json:"attachments"`
	Detail      map[string]any `json:"detail"`
}

// toUpdateInput 把请求体翻成 service 层的 UpdateInput。
func (in updateRequest) toUpdateInput() UpdateInput {
	return UpdateInput{
		Title: in.Title, Body: in.Body, Attachments: in.Attachments,
		Detail: in.Detail,
	}
}

// moderateRequest 是 POST /admin/posts/:id/approve|reject 的可选请求体。
type moderateRequest struct {
	Reason string `json:"reason"`
}
