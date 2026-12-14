package chat_test

// 消息撤回的守护测试（2026-12-14）。
//
// 守住的关键点：
//  1. 发送者能撤自己的，**别人不能**（群主也不行）
//  2. 2 分钟时间窗外不能撤
//  3. 撤回后 body 清空、recalled=true，但 **seq 保留**（不能重排/消失）
//  4. 幂等：再撤一次不报错、不覆盖原撤回时间
//  5. 撤回后历史里这条还在（留痕），只是内容为空

import (
	"context"
	"testing"
	"time"

	"nongyu-backend-plus/internal/content/chat"
)

// 发一条消息后撤回它。
func TestRecall_OwnerCanRecallOwn(t *testing.T) {
	svc, _, _ := newTestService(t)
	ctx := context.Background()

	conv, err := svc.OpenDirect(ctx, 1, 2)
	if err != nil {
		t.Fatal(err)
	}
	msg, err := svc.Send(ctx, 1, conv.ID, chat.SendInput{Kind: "text", Body: "我发错了"})
	if err != nil {
		t.Fatal(err)
	}

	v, _, err := svc.Recall(ctx, 1, conv.ID, msg.ID)
	if err != nil {
		t.Fatalf("撤回失败：%v", err)
	}
	if !v.Recalled {
		t.Fatal("撤回后 recalled 应为 true")
	}
	if v.Body != "" {
		t.Fatalf("撤回后 body 应清空，实际 %q", v.Body)
	}
}

// **关键**：不能撤别人的消息（包括群主撤成员的消息）。
func TestRecall_CannotRecallOthers(t *testing.T) {
	svc, _, _ := newTestService(t)
	ctx := context.Background()

	conv, _ := svc.OpenDirect(ctx, 1, 2)
	// 用户 1 发消息
	msg, _ := svc.Send(ctx, 1, conv.ID, chat.SendInput{Kind: "text", Body: "用户1说的话"})

	// 用户 2 想撤用户 1 的消息
	if _, _, err := svc.Recall(ctx, 2, conv.ID, msg.ID); err == nil {
		t.Fatal("不能撤别人的消息")
	}
}

// 群主也不能撤成员的群消息。
func TestRecall_OwnerCannotRecallMemberMessage(t *testing.T) {
	svc, _, _ := newTestService(t)
	ctx := context.Background()

	view, err := svc.CreateGroup(ctx, 1, "测试群", []int64{2, 3})
	if err != nil {
		t.Fatal(err)
	}
	// 成员 2 发消息
	msg, _ := svc.Send(ctx, 2, view.ID, chat.SendInput{Kind: "text", Body: "成员2说的话"})

	// 群主 1 想撤成员的：拒绝
	if _, _, err := svc.Recall(ctx, 1, view.ID, msg.ID); err == nil {
		t.Fatal("群主不该能撤别人的消息（撤回不是审查工具）")
	}
}

// 超过 2 分钟不能撤。
func TestRecall_WindowExpired(t *testing.T) {
	svc, clock := newTestServiceWithClock(t)
	ctx := context.Background()

	conv, _ := svc.OpenDirect(ctx, 1, 2)
	msg, _ := svc.Send(ctx, 1, conv.ID, chat.SendInput{Kind: "text", Body: "旧消息"})

	// 拨快时钟 3 分钟
	clock.Advance(3 * time.Minute)

	if _, _, err := svc.Recall(ctx, 1, conv.ID, msg.ID); err == nil {
		t.Fatal("超过 2 分钟应拒绝撤回")
	}
}

// 2 分钟内可以撤。
func TestRecall_WithinWindowOK(t *testing.T) {
	svc, clock := newTestServiceWithClock(t)
	ctx := context.Background()

	conv, _ := svc.OpenDirect(ctx, 1, 2)
	msg, _ := svc.Send(ctx, 1, conv.ID, chat.SendInput{Kind: "text", Body: "刚发的"})

	clock.Advance(90 * time.Second) // 1.5 分钟

	if _, _, err := svc.Recall(ctx, 1, conv.ID, msg.ID); err != nil {
		t.Fatalf("1.5 分钟内应能撤回：%v", err)
	}
}

// **关键**：撤回后 seq 保留（消息还在历史里，只是内容为空）。
func TestRecall_KeepsSeqAndRow(t *testing.T) {
	svc, _, _ := newTestService(t)
	ctx := context.Background()

	conv, _ := svc.OpenDirect(ctx, 1, 2)
	m1, _ := svc.Send(ctx, 1, conv.ID, chat.SendInput{Kind: "text", Body: "第一条"})
	m2, _ := svc.Send(ctx, 1, conv.ID, chat.SendInput{Kind: "text", Body: "第二条"})

	if _, _, err := svc.Recall(ctx, 1, conv.ID, m1.ID); err != nil {
		t.Fatal(err)
	}

	// 历史里应还有两条，第一条 recalled 但 seq 不变
	msgs, err := svc.History(ctx, 1, conv.ID, 0, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(msgs) != 2 {
		t.Fatalf("撤回不该删行，历史应仍有 2 条，实际 %d", len(msgs))
	}
	// 两条的 seq 都还在（顺序：倒序返回，最新在前）
	if msgs[0].Seq != 2 || msgs[1].Seq != 1 {
		t.Fatalf("seq 应保持 2、1，实际 %d、%d", msgs[0].Seq, msgs[1].Seq)
	}
	if !msgs[1].Recalled {
		t.Fatal("第一条应标记为已撤回")
	}
	if msgs[1].Body != "" {
		t.Fatalf("已撤回的消息 body 应为空，实际 %q", msgs[1].Body)
	}
	// 第二条不受影响
	if msgs[0].Body != "第二条" || msgs[0].Recalled {
		t.Fatalf("第二条不该受影响：%+v", msgs[0])
	}
	_ = m2
}

// 幂等：再撤一次不报错、不覆盖原时间。
func TestRecall_Idempotent(t *testing.T) {
	svc, clock := newTestServiceWithClock(t)
	ctx := context.Background()

	conv, _ := svc.OpenDirect(ctx, 1, 2)
	msg, _ := svc.Send(ctx, 1, conv.ID, chat.SendInput{Kind: "text", Body: "x"})

	v1, _, err := svc.Recall(ctx, 1, conv.ID, msg.ID)
	if err != nil {
		t.Fatal(err)
	}
	t1 := *v1.RecalledAt

	// 推进时钟后再撤一次
	clock.Advance(30 * time.Second)
	v2, _, err := svc.Recall(ctx, 1, conv.ID, msg.ID)
	if err != nil {
		t.Fatalf("重复撤回不该报错：%v", err)
	}
	if v2.RecalledAt != nil && !v2.RecalledAt.Equal(t1) {
		t.Fatalf("重复撤回不该覆盖原时间：%v → %v", t1, v2.RecalledAt)
	}
}

// 非成员不能撤（会话不可见）。
func TestRecall_NonMemberDenied(t *testing.T) {
	svc, _, _ := newTestService(t)
	ctx := context.Background()

	conv, _ := svc.OpenDirect(ctx, 1, 2)
	msg, _ := svc.Send(ctx, 1, conv.ID, chat.SendInput{Kind: "text", Body: "x"})

	// 3 号不是这个单聊成员
	if _, _, err := svc.Recall(ctx, 3, conv.ID, msg.ID); err == nil {
		t.Fatal("非成员不该能撤")
	}
}

// 撤回不存在的消息 → not_found。
func TestRecall_NotFound(t *testing.T) {
	svc, _, _ := newTestService(t)
	ctx := context.Background()

	conv, _ := svc.OpenDirect(ctx, 1, 2)
	if _, _, err := svc.Recall(ctx, 1, conv.ID, 999999); err == nil {
		t.Fatal("不存在的消息应报错")
	}
}
