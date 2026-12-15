package chat_test

// 管理端群管理（2026-12-15）的守护测试。
//
// 守住：
//  1. 管理端列表**不受 searchable 过滤**（已关搜索的群也要看得到）
//  2. 默认不含已解散，includeDissolved=true 才含
//  3. q 为空 = 看全部（不是只看标题含空串）
//  4. 详情：群可查；单聊按「群不存在」报 404（不暴露「这是个单聊」）
//  5. 强制关搜索：关掉后用户端 SearchGroups 搜不到
//  6. 强制关搜索只对群有效——对单聊 id 报 not_found

import (
	"context"
	"testing"

	"nongyu-backend-plus/internal/content/chat"
)

// 管理端列表能列出已关搜索的群（用户搜不到，管理端看得见）。
func TestAdminListGroups_IncludesHiddenGroups(t *testing.T) {
	svc, _, _ := newTestService(t)
	ctx := context.Background()

	view, err := svc.CreateGroup(ctx, 1, "隐藏群", []int64{2})
	if err != nil {
		t.Fatal(err)
	}
	// 用户端关掉搜索
	if err := svc.SetGroupSearchable(ctx, 1, view.ID, false); err != nil {
		t.Fatal(err)
	}

	// 用户端搜不到
	if hits, _ := svc.SearchGroups(ctx, "隐藏", 20); len(hits) != 0 {
		t.Fatalf("用户端不该搜到，实际 %+v", hits)
	}

	// 管理端看得见
	items, err := svc.AdminListGroups(ctx, "隐藏", 20, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 1 || items[0].GroupID != view.ID {
		t.Fatalf("管理端应看到隐藏群，实际 %+v", items)
	}
	if items[0].Searchable {
		t.Fatal("searchable 应为 false")
	}
}

// 默认不含已解散；includeDissolved=true 含。
func TestAdminListGroups_Dissolved(t *testing.T) {
	svc, _, _ := newTestService(t)
	ctx := context.Background()

	view, _ := svc.CreateGroup(ctx, 1, "已解散群", []int64{2})
	if err := svc.DissolveGroup(ctx, 1, view.ID); err != nil {
		t.Fatal(err)
	}

	// 默认不含
	items, _ := svc.AdminListGroups(ctx, "已解散", 20, false)
	if len(items) != 0 {
		t.Fatalf("默认不该含已解散群，实际 %+v", items)
	}
	// 含
	items, _ = svc.AdminListGroups(ctx, "已解散", 20, true)
	if len(items) != 1 {
		t.Fatalf("includeDissolved=true 应含已解散群，实际 %d", len(items))
	}
	if !items[0].Dissolved {
		t.Fatal("dissolved 应为 true")
	}
}

// q 为空 = 看全部群（管理端默认列表行为）。
func TestAdminListGroups_EmptyQueryListsAll(t *testing.T) {
	svc, _, _ := newTestService(t)
	ctx := context.Background()

	svc.CreateGroup(ctx, 1, "群一", []int64{2})
	svc.CreateGroup(ctx, 1, "群二", []int64{2})

	items, err := svc.AdminListGroups(ctx, "", 20, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(items) < 2 {
		t.Fatalf("q 为空应列出全部群，实际 %d", len(items))
	}
}

// 详情：群可查。
func TestAdminGroupDetail_Found(t *testing.T) {
	svc, _, _ := newTestService(t)
	ctx := context.Background()

	view, _ := svc.CreateGroup(ctx, 1, "详情群", []int64{2, 3})
	item, err := svc.AdminGroupDetail(ctx, view.ID)
	if err != nil {
		t.Fatal(err)
	}
	if item.Title != "详情群" || item.MemberCount != 3 {
		t.Fatalf("详情不符合预期：%+v", item)
	}
}

// 详情：单聊按「群不存在」报 404（管理端群管理只管群）。
func TestAdminGroupDetail_DirectIsNotFound(t *testing.T) {
	svc, _, _ := newTestService(t)
	ctx := context.Background()

	conv, err := svc.OpenDirect(ctx, 1, 2)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.AdminGroupDetail(ctx, conv.ID); err == nil {
		t.Fatal("单聊不该作为群返回")
	}
}

// 强制关搜索后，用户端搜不到。
func TestAdminSetGroupSearchable_ClosesUserSearch(t *testing.T) {
	svc, _, _ := newTestService(t)
	ctx := context.Background()

	view, _ := svc.CreateGroup(ctx, 1, "关搜索群", []int64{2})
	if err := svc.AdminSetGroupSearchable(ctx, view.ID, false); err != nil {
		t.Fatal(err)
	}
	hits, _ := svc.SearchGroups(ctx, "关搜索", 20)
	if len(hits) != 0 {
		t.Fatalf("管理端关掉后用户不该搜到，实际 %+v", hits)
	}
	// 管理端看得到且 searchable=false
	item, err := svc.AdminGroupDetail(ctx, view.ID)
	if err != nil {
		t.Fatal(err)
	}
	if item.Searchable {
		t.Fatal("searchable 应为 false")
	}
}

// 强制关搜索只对群有效——单聊 id 报 not_found。
func TestAdminSetGroupSearchable_DirectIsNotFound(t *testing.T) {
	svc, _, _ := newTestService(t)
	ctx := context.Background()

	conv, _ := svc.OpenDirect(ctx, 1, 2)
	if err := svc.AdminSetGroupSearchable(ctx, conv.ID, false); err == nil {
		t.Fatal("单聊不该能设置群搜索")
	}
}

// 不存在的 id 报错。
func TestAdminSetGroupSearchable_NotFound(t *testing.T) {
	svc, _, _ := newTestService(t)
	ctx := context.Background()

	if err := svc.AdminSetGroupSearchable(ctx, 999999, false); err == nil {
		t.Fatal("不存在的群应报错")
	}
}

// 编译期确认 chat 包被引用。
var _ = chat.TypeGroup
