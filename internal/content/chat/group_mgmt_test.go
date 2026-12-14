package chat_test

// 群管理的守护测试。
//
// 重点锁住**权限分级**：
//   - 管理员能做的（审批/禁言/踢普通成员）
//   - 管理员**不能**做的（踢管理员、解散、转让、改群名）
//   - 禁言真的拦住发消息，但管理权豁免

import (
	"context"
	"strings"
	"testing"
	"time"

	"nongyu-backend-plus/internal/content/chat"
)

// setupGroup 建群并返回群 id。
func setupGroup(t *testing.T, svc *chat.Service, owner int64, others ...int64) int64 {
	t.Helper()
	view, err := svc.CreateGroup(context.Background(), owner, "管理测试群", others)
	if err != nil {
		t.Fatalf("建群失败：%v", err)
	}
	return view.ID
}

// 群主可增删管理员。
func TestSetMemberRole_OwnerCanPromote(t *testing.T) {
	svc, _, _ := newTestService(t)
	ctx := context.Background()
	convID := setupGroup(t, svc, 1, 2, 3)

	if err := svc.SetMemberRole(ctx, 1, convID, 2, chat.RoleAdmin); err != nil {
		t.Fatalf("升管理员失败：%v", err)
	}
	// 降回普通成员。
	if err := svc.SetMemberRole(ctx, 1, convID, 2, chat.RoleMember); err != nil {
		t.Fatalf("降级失败：%v", err)
	}
}

// **关键**：管理员不能再任命管理员（防权力扩散）。
func TestSetMemberRole_AdminCannotPromote(t *testing.T) {
	svc, _, _ := newTestService(t)
	ctx := context.Background()
	convID := setupGroup(t, svc, 1, 2, 3)

	if err := svc.SetMemberRole(ctx, 1, convID, 2, chat.RoleAdmin); err != nil {
		t.Fatalf("升管理员失败：%v", err)
	}
	// 2 号是管理员，想把 3 号也升成管理员：应被拒。
	if err := svc.SetMemberRole(ctx, 2, convID, 3, chat.RoleAdmin); err == nil {
		t.Fatal("管理员不该能任命其他管理员")
	}
}

// 不能通过 SetMemberRole 直接设成 owner。
func TestSetMemberRole_CannotSetOwner(t *testing.T) {
	svc, _, _ := newTestService(t)
	ctx := context.Background()
	convID := setupGroup(t, svc, 1, 2)

	err := svc.SetMemberRole(ctx, 1, convID, 2, chat.RoleOwner)
	if err == nil {
		t.Fatal("不该能直接设 owner，应该走转让")
	}
	if !strings.Contains(err.Error(), "transfer-owner") {
		t.Fatalf("应提示用转让接口，实际：%v", err)
	}
}

// 转让群主：原群主变普通成员，新群主接手。
func TestTransferOwner_Swaps(t *testing.T) {
	svc, _, _ := newTestService(t)
	ctx := context.Background()
	convID := setupGroup(t, svc, 1, 2)

	if err := svc.TransferOwner(ctx, 1, convID, 2); err != nil {
		t.Fatalf("转让失败：%v", err)
	}

	// 2 号现在是群主：能解散。
	if err := svc.DissolveGroup(ctx, 2, convID); err != nil {
		t.Fatalf("新群主应能解散：%v", err)
	}
}

// 转让后原群主不能再做群主操作。
func TestTransferOwner_OldOwnerLosesPower(t *testing.T) {
	svc, _, _ := newTestService(t)
	ctx := context.Background()
	convID := setupGroup(t, svc, 1, 2)

	if err := svc.TransferOwner(ctx, 1, convID, 2); err != nil {
		t.Fatalf("转让失败：%v", err)
	}
	// 1 号已不是群主：不能再解散。
	if err := svc.DissolveGroup(ctx, 1, convID); err == nil {
		t.Fatal("原群主转让后不该能解散")
	}
}

// 只有群主能转让。
func TestTransferOwner_OnlyOwner(t *testing.T) {
	svc, _, _ := newTestService(t)
	ctx := context.Background()
	convID := setupGroup(t, svc, 1, 2, 3)

	svc.SetMemberRole(ctx, 1, convID, 2, chat.RoleAdmin)
	// 管理员不能转让。
	if err := svc.TransferOwner(ctx, 2, convID, 3); err == nil {
		t.Fatal("管理员不该能转让群主")
	}
}

// 全群禁言：普通成员发不了，群主/管理员能发。
func TestMuteGroup_BlocksMembersNotAdmins(t *testing.T) {
	svc, _, _ := newTestService(t)
	ctx := context.Background()
	convID := setupGroup(t, svc, 1, 2, 3)
	svc.SetMemberRole(ctx, 1, convID, 2, chat.RoleAdmin)

	until := time.Now().Add(time.Hour)
	if err := svc.MuteGroup(ctx, 1, convID, until); err != nil {
		t.Fatalf("禁言失败：%v", err)
	}

	// 3 号普通成员：发不了。
	if _, err := svc.Send(ctx, 3, convID, chat.SendInput{Kind: "text", Body: "hi"}); err == nil {
		t.Fatal("普通成员被禁言后不该能发")
	}
	// 1 号群主：能发。
	if _, err := svc.Send(ctx, 1, convID, chat.SendInput{Kind: "text", Body: "通知"}); err != nil {
		t.Fatalf("群主不受全群禁言影响，应能发：%v", err)
	}
	// 2 号管理员：能发。
	if _, err := svc.Send(ctx, 2, convID, chat.SendInput{Kind: "text", Body: "补充"}); err != nil {
		t.Fatalf("管理员不受全群禁言影响，应能发：%v", err)
	}
}

// 解除禁言后能发。
func TestMuteGroup_UnmuteRestores(t *testing.T) {
	svc, _, _ := newTestService(t)
	ctx := context.Background()
	convID := setupGroup(t, svc, 1, 2)

	svc.MuteGroup(ctx, 1, convID, time.Now().Add(time.Hour))
	// 解除（零值）。
	if err := svc.MuteGroup(ctx, 1, convID, time.Time{}); err != nil {
		t.Fatalf("解除禁言失败：%v", err)
	}
	if _, err := svc.Send(ctx, 2, convID, chat.SendInput{Kind: "text", Body: "hi"}); err != nil {
		t.Fatalf("解除后应能发：%v", err)
	}
}

// 单人禁言只影响那个人。
func TestMuteMember_OnlyTargetsOne(t *testing.T) {
	svc, _, _ := newTestService(t)
	ctx := context.Background()
	convID := setupGroup(t, svc, 1, 2, 3)

	if err := svc.MuteMember(ctx, 1, convID, 3, time.Now().Add(time.Hour)); err != nil {
		t.Fatalf("禁言失败：%v", err)
	}

	// 3 号发不了。
	if _, err := svc.Send(ctx, 3, convID, chat.SendInput{Kind: "text", Body: "hi"}); err == nil {
		t.Fatal("被禁言的成员不该能发")
	}
	// 2 号不受影响。
	if _, err := svc.Send(ctx, 2, convID, chat.SendInput{Kind: "text", Body: "hi"}); err != nil {
		t.Fatalf("其他人不受影响：%v", err)
	}
}

// **关键**：管理员不能禁言其他管理员。
func TestMuteMember_AdminCannotMuteAdmin(t *testing.T) {
	svc, _, _ := newTestService(t)
	ctx := context.Background()
	convID := setupGroup(t, svc, 1, 2, 3)
	svc.SetMemberRole(ctx, 1, convID, 2, chat.RoleAdmin)
	svc.SetMemberRole(ctx, 1, convID, 3, chat.RoleAdmin)

	err := svc.MuteMember(ctx, 2, convID, 3, time.Now().Add(time.Hour))
	if err == nil {
		t.Fatal("管理员不该能禁言其他管理员")
	}
}

// 普通成员不能禁言。
func TestMuteMember_MemberCannot(t *testing.T) {
	svc, _, _ := newTestService(t)
	ctx := context.Background()
	convID := setupGroup(t, svc, 1, 2, 3)

	if err := svc.MuteMember(ctx, 2, convID, 3, time.Now().Add(time.Hour)); err == nil {
		t.Fatal("普通成员不该能禁言")
	}
}

// 禁言时长上限。
func TestMute_RejectsTooLong(t *testing.T) {
	svc, _, _ := newTestService(t)
	ctx := context.Background()
	convID := setupGroup(t, svc, 1, 2)

	// 超过 30 天。
	if err := svc.MuteGroup(ctx, 1, convID, time.Now().Add(40*24*time.Hour)); err == nil {
		t.Fatal("超过 30 天应被拒")
	}
	// 过去时间。
	if err := svc.MuteGroup(ctx, 1, convID, time.Now().Add(-time.Hour)); err == nil {
		t.Fatal("过去时间应被拒")
	}
}

// 解散后谁都不能发，包括群主。
func TestDissolve_BlocksEveryone(t *testing.T) {
	svc, _, _ := newTestService(t)
	ctx := context.Background()
	convID := setupGroup(t, svc, 1, 2)

	if err := svc.DissolveGroup(ctx, 1, convID); err != nil {
		t.Fatalf("解散失败：%v", err)
	}

	if _, err := svc.Send(ctx, 1, convID, chat.SendInput{Kind: "text", Body: "hi"}); err == nil {
		t.Fatal("解散后群主也不该能发")
	}
	if _, err := svc.Send(ctx, 2, convID, chat.SendInput{Kind: "text", Body: "hi"}); err == nil {
		t.Fatal("解散后成员不该能发")
	}
}

// 只有群主能解散；管理员不行。
func TestDissolve_OnlyOwner(t *testing.T) {
	svc, _, _ := newTestService(t)
	ctx := context.Background()
	convID := setupGroup(t, svc, 1, 2)
	svc.SetMemberRole(ctx, 1, convID, 2, chat.RoleAdmin)

	if err := svc.DissolveGroup(ctx, 2, convID); err == nil {
		t.Fatal("管理员不该能解散群")
	}
}

// 解散是幂等的。
func TestDissolve_Idempotent(t *testing.T) {
	svc, _, _ := newTestService(t)
	ctx := context.Background()
	convID := setupGroup(t, svc, 1, 2)

	if err := svc.DissolveGroup(ctx, 1, convID); err != nil {
		t.Fatalf("首次解散失败：%v", err)
	}
	if err := svc.DissolveGroup(ctx, 1, convID); err != nil {
		t.Fatalf("重复解散应幂等：%v", err)
	}
}

// 改群名仅群主；改公告群主与管理员都行。
func TestUpdateGroupInfo_Permissions(t *testing.T) {
	svc, _, _ := newTestService(t)
	ctx := context.Background()
	convID := setupGroup(t, svc, 1, 2)
	svc.SetMemberRole(ctx, 1, convID, 2, chat.RoleAdmin)

	// 管理员改群名：拒绝。
	if err := svc.UpdateGroupInfo(ctx, 2, convID, "新群名", ""); err == nil {
		t.Fatal("管理员不该能改群名")
	}
	// 管理员改公告：允许。
	if err := svc.UpdateGroupInfo(ctx, 2, convID, "", "今晚八点开会"); err != nil {
		t.Fatalf("管理员应能改公告：%v", err)
	}
	// 群主改群名：允许。
	if err := svc.UpdateGroupInfo(ctx, 1, convID, "新群名", ""); err != nil {
		t.Fatalf("群主应能改群名：%v", err)
	}
}

// 普通成员不能改任何资料。
func TestUpdateGroupInfo_MemberCannot(t *testing.T) {
	svc, _, _ := newTestService(t)
	ctx := context.Background()
	convID := setupGroup(t, svc, 1, 2, 3)

	if err := svc.UpdateGroupInfo(ctx, 3, convID, "", "我要发公告"); err == nil {
		t.Fatal("普通成员不该能改公告")
	}
}
