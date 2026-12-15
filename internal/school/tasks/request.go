package tasks

import "time"

// 请求体（入站 JSON 形状）与视图转换。
//
// 从 handler.go 拆出：请求体是传输层契约；转换函数属于「模型→对外形状」，
// 和响应体定义放一起更内聚。

// syncRequest 是任务板同步/回执的请求体。
//
// op 区分两种写：op=sync（回传解析结果，默认）与 op=ack（标记已读/忽略）。
// 合并成一个端点是决策④的结果——两者都是写、都走认证、都要幂等。
type syncRequest struct {
	Op        string       `json:"op"`
	Semester  string       `json:"semester"`
	FetchedAt string       `json:"fetchedAt"`
	Courses   []SyncCourse `json:"courses"`

	// op=ack 时使用。
	Action   string   `json:"action"`
	TaskKeys []string `json:"taskKeys"`
}

// registerDeviceRequest 是设备注册请求体。
//
// 只收设备自身的属性；userID 永远来自认证上下文，不接受 body 传入
// （否则可以给别人的账号注册推送，从而接收别人的作业提醒）。
type registerDeviceRequest struct {
	Platform string `json:"platform"`
	Token    string `json:"token"`
	APNSEnv  string `json:"apnsEnv"`
	DeviceID string `json:"deviceId"`
}

func viewOf(it Item) boardItemView {
	v := boardItemView{
		TaskKey:      it.TaskKey,
		ClassID:      it.ClassID,
		TaskID:       it.TaskID,
		CourseName:   it.CourseName,
		TaskName:     it.TaskName,
		TaskType:     it.TaskType,
		Status:       it.Status,
		CanSubmit:    it.CanSubmit,
		CanResubmit:  it.CanResubmit,
		IsNew:        it.IsNew(),
		Read:         it.ReadAt != nil,
		Dismissed:    it.DismissedAt != nil,
		FirstSeenAt:  formatTime(&it.FirstSeenAt),
		LastSyncedAt: formatTime(&it.LastSyncedAt),
	}
	if it.Deadline != nil {
		v.Deadline = it.Deadline.Format(time.RFC3339)
	}
	return v
}

func formatTime(t *time.Time) string {
	if t == nil || t.IsZero() {
		return ""
	}
	return t.UTC().Format(time.RFC3339)
}
