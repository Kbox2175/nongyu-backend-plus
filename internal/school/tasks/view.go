package tasks

// 响应形状（对外 JSON）。
//
// 从 handler.go 拆出：这些 struct 是**协议契约**，不是 handler 逻辑。

// errorResponse 与其它子域保持同形。
type errorResponse struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

// boardItemView 是任务板单条的对外视图。
//
// 单独定义而不是直接序列化 Item：Item 里有 UserID 等内部字段，
// 直接透出会把「谁的任务」带进响应（同一响应体被转发或落日志时即泄漏）。
type boardItemView struct {
	TaskKey     string `json:"taskKey"`
	ClassID     string `json:"classId"`
	TaskID      string `json:"taskId"`
	CourseName  string `json:"courseName"`
	TaskName    string `json:"taskName"`
	TaskType    string `json:"taskType,omitempty"`
	Deadline    string `json:"deadline,omitempty"`
	Status      string `json:"status"`
	CanSubmit   bool   `json:"canSubmit"`
	CanResubmit bool   `json:"canResubmit"`

	IsNew        bool   `json:"isNew"`
	Read         bool   `json:"read"`
	Dismissed    bool   `json:"dismissed"`
	FirstSeenAt  string `json:"firstSeenAt"`
	LastSyncedAt string `json:"lastSyncedAt"`
}

// summaryView 是汇总视图。
type summaryView struct {
	Total           int    `json:"total"`
	Unsubmitted     int    `json:"unsubmitted"`
	Unread          int    `json:"unread"`
	NearestDeadline string `json:"nearestDeadline,omitempty"`
}

// syncStateView 是同步水位视图。
//
// Stale 让客户端知道「这次拿的是旧数据」：同步失败时后端不清库，
// 只把 stale 置 true，避免一次网络抖动就把任务板清空。
type syncStateView struct {
	LastSyncAt string `json:"lastSyncAt,omitempty"`
	Stale      bool   `json:"stale"`
}

// boardResponse 是 GET /school/tasks/board 的响应。
type boardResponse struct {
	Items     []boardItemView `json:"items"`
	Summary   summaryView     `json:"summary"`
	SyncState syncStateView   `json:"syncState"`
}

// registerDeviceResponse 是注册成功回执。
type registerDeviceResponse struct {
	OK       bool   `json:"ok"`
	Platform string `json:"platform"`
}

// unregisterDeviceResponse 是禁用回执。
type unregisterDeviceResponse struct {
	Disabled int `json:"disabled"`
}
