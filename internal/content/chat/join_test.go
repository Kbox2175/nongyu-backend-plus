package chat_test

// 扫码加群与入群申请的守护测试。
//
// 核心不变量：
//  1. join_policy=open 直接进群；approval 生成待审批申请
//  2. 已在群里幂等返回 joined，不重复申请
//  3. 只有群主能审批；非群主看本群申请一律 404（不泄露群存在）
//  4. 审批只能对 pending 生效，不能覆盖已处理的决定
//  5. 撤回只能撤自己的、只能撤 pending

import (
	"context"
	"strings"
	"testing"

	"nongyu-backend-plus/internal/content/chat"
)

// createGroupWithPolicy 建一个指定 join_policy 的群，返回群 id。
//
// 建群至少要 1 个其他成员（不能只有群主），所以塞一个 99 号占位。
// 后续测试用 2/3 号作为「外部扫码者」，与 99 号不冲突。
func createGroupWithPolicy(t *testing.T, svc *chat.Service, owner int64, policy chat.JoinPolicy) int64 {
	t.Helper()
	view, err := svc.CreateGroup(context.Background(), owner, "测试群", []int64{99})
	if err != nil {
		t.Fatalf("建群失败：%v", err)
	}
	if err := svc.SetJoinPolicy(context.Background(), owner, view.ID, policy); err != nil {
		t.Fatalf("设置策略失败：%v", err)
	}
	return view.ID
}

// open 策略：扫码直接进群。
func TestJoinByID_OpenJoinsDirectly(t *testing.T) {
	svc, _, _ := newTestService(t)
	ctx := context.Background()

	convID := createGroupWithPolicy(t, svc, 1, chat.JoinOpen)

	res, err := svc.JoinByID(ctx, 2, convID, "")
	if err != nil {
		t.Fatalf("加入失败：%v", err)
	}
	if res.Status != chat.JoinStatusJoined {
		t.Fatalf("open 策略应直接进群，实际 %s", res.Status)
	}

	in, err := svc.IsMember(ctx, convID, 2)
	if err != nil {
		t.Fatal(err)
	}
	if !in {
		t.Fatal("加入后应成为成员")
	}
}

// approval 策略：生成待审批申请，不直接进群。
func TestJoinByID_ApprovalCreatesRequest(t *testing.T) {
	svc, _, _ := newTestService(t)
	ctx := context.Background()

	convID := createGroupWithPolicy(t, svc, 1, chat.JoinApproval)

	res, err := svc.JoinByID(ctx, 2, convID, "我是同学")
	if err != nil {
		t.Fatalf("申请失败：%v", err)
	}
	if res.Status != chat.JoinStatusPending {
		t.Fatalf("approval 策略应生成申请，实际 %s", res.Status)
	}
	if res.RequestID <= 0 {
		t.Fatal("应返回申请 id")
	}

	// 申请阶段不能进群。
	in, _ := svc.IsMember(ctx, convID, 2)
	if in {
		t.Fatal("审批前不该是成员")
	}
}

// 已在群里：幂等返回 joined，不生成重复申请。
func TestJoinByID_AlreadyMemberIsIdempotent(t *testing.T) {
	svc, _, _ := newTestService(t)
	ctx := context.Background()

	convID := createGroupWithPolicy(t, svc, 1, chat.JoinApproval)

	// 第一次申请。
	first, _ := svc.JoinByID(ctx, 2, convID, "")
	// 第二次申请：应返回同一条申请，不新建。
	second, err := svc.JoinByID(ctx, 2, convID, "")
	if err != nil {
		t.Fatalf("重复申请应成功：%v", err)
	}
	if second.RequestID != first.RequestID {
		t.Fatalf("重复申请应复用同一条，实际 %d -> %d", first.RequestID, second.RequestID)
	}

	// 群主同意后，再次扫码应返回 joined。
	if _, err := svc.HandleJoinRequest(ctx, 1, first.RequestID, true); err != nil {
		t.Fatalf("审批失败：%v", err)
	}
	res, err := svc.JoinByID(ctx, 2, convID, "")
	if err != nil {
		t.Fatalf("已入群后再扫码应成功：%v", err)
	}
	if res.Status != chat.JoinStatusJoined {
		t.Fatalf("已在群里应返回 joined，实际 %s", res.Status)
	}
}

// 单聊不能「加入」。
func TestJoinByID_DirectRejected(t *testing.T) {
	svc, _, _ := newTestService(t)
	ctx := context.Background()

	view, err := svc.OpenDirect(ctx, 1, 2)
	if err != nil {
		t.Fatalf("建单聊失败：%v", err)
	}

	_, err = svc.JoinByID(ctx, 3, view.ID, "")
	if err == nil {
		t.Fatal("单聊不该能加入")
	}
	if !strings.Contains(err.Error(), "不是群聊") {
		t.Fatalf("应提示不是群聊，实际：%v", err)
	}
}

// 群主同意后申请人进群。
func TestHandleJoinRequest_AcceptAddsMember(t *testing.T) {
	svc, _, _ := newTestService(t)
	ctx := context.Background()

	convID := createGroupWithPolicy(t, svc, 1, chat.JoinApproval)
	res, _ := svc.JoinByID(ctx, 2, convID, "让我进")

	view, err := svc.HandleJoinRequest(ctx, 1, res.RequestID, true)
	if err != nil {
		t.Fatalf("同意失败：%v", err)
	}
	if view.Status != string(chat.JoinAccepted) {
		t.Fatalf("状态应为 accepted，实际 %s", view.Status)
	}

	in, _ := svc.IsMember(ctx, convID, 2)
	if !in {
		t.Fatal("同意后应进群")
	}
}

// 群主拒绝后申请人不进群。
func TestHandleJoinRequest_RejectDoesNotAdd(t *testing.T) {
	svc, _, _ := newTestService(t)
	ctx := context.Background()

	convID := createGroupWithPolicy(t, svc, 1, chat.JoinApproval)
	res, _ := svc.JoinByID(ctx, 2, convID, "")

	view, err := svc.HandleJoinRequest(ctx, 1, res.RequestID, false)
	if err != nil {
		t.Fatalf("拒绝失败：%v", err)
	}
	if view.Status != string(chat.JoinRejected) {
		t.Fatalf("状态应为 rejected，实际 %s", view.Status)
	}

	in, _ := svc.IsMember(ctx, convID, 2)
	if in {
		t.Fatal("拒绝后不该进群")
	}
}

// **关键**：非群主不能审批。
func TestHandleJoinRequest_OnlyOwner(t *testing.T) {
	svc, _, _ := newTestService(t)
	ctx := context.Background()

	convID := createGroupWithPolicy(t, svc, 1, chat.JoinApproval)
	res, _ := svc.JoinByID(ctx, 2, convID, "")

	// 3 号不是成员：应 404（不泄露群存在）。
	if _, err := svc.HandleJoinRequest(ctx, 3, res.RequestID, true); err == nil {
		t.Fatal("非成员不该能审批")
	}

	// 2 号是申请人但不是群主：也不能自己批自己。
	if _, err := svc.HandleJoinRequest(ctx, 2, res.RequestID, true); err == nil {
		t.Fatal("申请人不能自己审批")
	}
}

// 已处理的申请不能被再次处理。
func TestHandleJoinRequest_CannotHandleTwice(t *testing.T) {
	svc, _, _ := newTestService(t)
	ctx := context.Background()

	convID := createGroupWithPolicy(t, svc, 1, chat.JoinApproval)
	res, _ := svc.JoinByID(ctx, 2, convID, "")

	if _, err := svc.HandleJoinRequest(ctx, 1, res.RequestID, true); err != nil {
		t.Fatalf("首次审批失败：%v", err)
	}
	// 再拒绝一次：应失败，不能覆盖「已同意」。
	if _, err := svc.HandleJoinRequest(ctx, 1, res.RequestID, false); err == nil {
		t.Fatal("已处理的申请不该能被再次处理")
	}
}

// 撤回只能撤自己的。
func TestCancelJoinRequest_OnlyOwn(t *testing.T) {
	svc, _, _ := newTestService(t)
	ctx := context.Background()

	convID := createGroupWithPolicy(t, svc, 1, chat.JoinApproval)
	res, _ := svc.JoinByID(ctx, 2, convID, "")

	// 3 号撤 2 号的申请：应失败。
	if err := svc.CancelJoinRequest(ctx, 3, res.RequestID); err == nil {
		t.Fatal("不能撤别人的申请")
	}
	// 2 号自己撤：应成功。
	if err := svc.CancelJoinRequest(ctx, 2, res.RequestID); err != nil {
		t.Fatalf("撤回自己的申请应成功：%v", err)
	}
	// 撤回后再撤：应失败（已不是 pending）。
	if err := svc.CancelJoinRequest(ctx, 2, res.RequestID); err == nil {
		t.Fatal("已撤回的不能再次撤回")
	}
}

// 改策略：仅群主可改，非法值被拒。
func TestSetJoinPolicy_OnlyOwnerAndValid(t *testing.T) {
	svc, _, _ := newTestService(t)
	ctx := context.Background()

	convID := createGroupWithPolicy(t, svc, 1, chat.JoinApproval)

	// 群主改成 open：成功。
	if err := svc.SetJoinPolicy(ctx, 1, convID, chat.JoinOpen); err != nil {
		t.Fatalf("群主改策略失败：%v", err)
	}
	// 验证真的生效：外部用户现在能直接进。
	res, err := svc.JoinByID(ctx, 2, convID, "")
	if err != nil {
		t.Fatalf("加入失败：%v", err)
	}
	if res.Status != chat.JoinStatusJoined {
		t.Fatalf("改成 open 后应直接进群，实际 %s", res.Status)
	}

	// 非群主改：失败。
	if err := svc.SetJoinPolicy(ctx, 99, convID, chat.JoinApproval); err == nil {
		t.Fatal("非群主不该能改策略")
	}

	// 非法值：失败。
	if err := svc.SetJoinPolicy(ctx, 1, convID, chat.JoinPolicy("bogus")); err == nil {
		t.Fatal("非法策略值应被拒")
	}
}

// 单聊不能设加入策略。
func TestSetJoinPolicy_DirectRejected(t *testing.T) {
	svc, _, _ := newTestService(t)
	ctx := context.Background()

	view, err := svc.OpenDirect(ctx, 1, 2)
	if err != nil {
		t.Fatalf("建单聊失败：%v", err)
	}
	if err := svc.SetJoinPolicy(ctx, 1, view.ID, chat.JoinOpen); err == nil {
		t.Fatal("单聊不该能设加入策略")
	}
}

// 群主看本群申请；非群主看本群申请应 404。
func TestListJoinRequests_Permission(t *testing.T) {
	svc, _, _ := newTestService(t)
	ctx := context.Background()

	convID := createGroupWithPolicy(t, svc, 1, chat.JoinApproval)
	svc.JoinByID(ctx, 2, convID, "")
	svc.JoinByID(ctx, 3, convID, "")

	// 群主能看到 2 条。
	list, err := svc.ListJoinRequests(ctx, 1, convID, chat.JoinPending, 50)
	if err != nil {
		t.Fatalf("群主查询失败：%v", err)
	}
	if len(list) != 2 {
		t.Fatalf("应有 2 条待处理，实际 %d", len(list))
	}

	// 非成员看不到。
	if _, err := svc.ListJoinRequests(ctx, 9, convID, chat.JoinPending, 50); err == nil {
		t.Fatal("非成员不该能看本群申请")
	}
}

// 看自己发出的申请：不带 conversationId。
func TestListJoinRequests_MyRequests(t *testing.T) {
	svc, _, _ := newTestService(t)
	ctx := context.Background()

	c1 := createGroupWithPolicy(t, svc, 1, chat.JoinApproval)
	c2 := createGroupWithPolicy(t, svc, 1, chat.JoinApproval)
	svc.JoinByID(ctx, 2, c1, "")
	svc.JoinByID(ctx, 2, c2, "")

	mine, err := svc.ListJoinRequests(ctx, 2, 0, chat.JoinPending, 50)
	if err != nil {
		t.Fatalf("查询失败：%v", err)
	}
	if len(mine) != 2 {
		t.Fatalf("我应有 2 条申请，实际 %d", len(mine))
	}
}
