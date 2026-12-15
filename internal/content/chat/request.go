package chat

// 请求体（入站 JSON 形状）。
//
// 从 handler.go 拆出：请求体是传输层契约，不是 handler 逻辑。

type openDirectRequest struct {
	PeerID int64 `json:"peerId"`
}

type createGroupRequest struct {
	Title     string  `json:"title"`
	MemberIDs []int64 `json:"memberIds"`
}

type addMembersRequest struct {
	UserIDs []int64 `json:"userIds"`
}
