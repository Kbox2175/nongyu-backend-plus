package feed

// 请求体（入站 JSON 形状）。
//
// 从 handler.go 拆出：请求体是传输层契约，不是 handler 逻辑。

// submitActivitiesRequest 是回灌请求体。
//
// activities 直接复用 ActivityInput：字段名与上游 actList 对齐，
// 客户端只需把解析结果原样塞进来。
type submitActivitiesRequest struct {
	// IngestToken 是 cacheMiss 下发的回灌票据（严格一次性）。
	//
	// 必填。没有它就无法追溯「这批内容是谁提交的」，也无法阻止
	// 一次票据被无限复用去灌库。
	IngestToken string `json:"ingestToken"`

	Activities []ActivityInput `json:"activities"`
}
