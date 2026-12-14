package chat_test

// 群搜索与「群可被搜索」开关的守护测试（2026-12-14）。
//
// 守住：
//  1. 按群名模糊匹配能搜到
//  2. **纯数字时精确匹配群 id 排第一**（用户拿到一个群 id 搜它，第一眼就要看到）
//  3. 关闭 searchable 的群搜不到
//  4. 已解散的群搜不到
//  5. 单聊搜不到（只搜群）
//  6. 非管理员不能改群的 searchable

import (
	"context"
	"strconv"
	"testing"

	"nongyu-backend-plus/internal/content/chat"
)

// 按群名搜到。
func TestSearchGroups_ByTitle(t *testing.T) {
	svc, _, _ := newTestService(t)
	ctx := context.Background()

	if _, err := svc.CreateGroup(ctx, 1, "高数学习群", []int64{2, 3}); err != nil {
		t.Fatal(err)
	}
	hits, err := svc.SearchGroups(ctx, "高数", 20)
	if err != nil {
		t.Fatalf("搜索失败：%v", err)
	}
	if len(hits) != 1 || hits[0].Title != "高数学习群" {
		t.Fatalf("应搜到 1 个群，实际 %+v", hits)
	}
}

// **关键**：纯数字时精确匹配群 id 的排第一。
func TestSearchGroups_ExactIDFirst(t *testing.T) {
	svc, _, _ := newTestService(t)
	ctx := context.Background()

	// 造一个标题里带 "1" 的群，以及一个 id 为 1 的群
	g1, err := svc.CreateGroup(ctx, 1, "群A", []int64{2})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.CreateGroup(ctx, 1, "编号1的群", []int64{2}); err != nil {
		t.Fatal(err)
	}

	hits, err := svc.SearchGroups(ctx, strconv.FormatInt(g1.ID, 10), 20)
	if err != nil {
		t.Fatal(err)
	}
	if len(hits) == 0 {
		t.Fatal("应至少搜到一个")
	}
	if !hits[0].Exact || hits[0].ID != g1.ID {
		t.Fatalf("精确匹配群 id 的应排第一，实际 %+v", hits[0])
	}
}

// 关闭 searchable 后搜不到。
func TestSearchGroups_HiddenWhenSearchableFalse(t *testing.T) {
	svc, _, _ := newTestService(t)
	ctx := context.Background()

	view, err := svc.CreateGroup(ctx, 1, "秘密群", []int64{2})
	if err != nil {
		t.Fatal(err)
	}
	if err := svc.SetGroupSearchable(ctx, 1, view.ID, false); err != nil {
		t.Fatalf("关闭搜索失败：%v", err)
	}
	hits, err := svc.SearchGroups(ctx, "秘密", 20)
	if err != nil {
		t.Fatal(err)
	}
	if len(hits) != 0 {
		t.Fatalf("关闭可搜索后不该被搜到，实际 %+v", hits)
	}
}

// 已解散的群搜不到。
func TestSearchGroups_DissolvedHidden(t *testing.T) {
	svc, _, _ := newTestService(t)
	ctx := context.Background()

	view, _ := svc.CreateGroup(ctx, 1, "将解散的群", []int64{2})
	if err := svc.DissolveGroup(ctx, 1, view.ID); err != nil {
		t.Fatal(err)
	}
	hits, _ := svc.SearchGroups(ctx, "将解散", 20)
	if len(hits) != 0 {
		t.Fatalf("已解散的群不该被搜到，实际 %+v", hits)
	}
}

// 单聊搜不到（只搜群）。
func TestSearchGroups_DirectNotSearched(t *testing.T) {
	svc, _, _ := newTestService(t)
	ctx := context.Background()

	if _, err := svc.OpenDirect(ctx, 1, 2); err != nil {
		t.Fatal(err)
	}
	hits, _ := svc.SearchGroups(ctx, "1", 20)
	for _, h := range hits {
		if h.Title == "" {
			// 单聊没有标题，本来就不会命中
		}
	}
	// 单聊不应该出现在结果里（它 type=direct）
	conv, _ := svc.ConversationByID(ctx, 1)
	if conv != nil && conv.Type == chat.TypeDirect {
		for _, h := range hits {
			if h.ID == conv.ID {
				t.Fatalf("单聊不该出现在群搜索里：%+v", h)
			}
		}
	}
}

// 非管理员不能改群的 searchable。
func TestSetGroupSearchable_Permission(t *testing.T) {
	svc, _, _ := newTestService(t)
	ctx := context.Background()

	view, _ := svc.CreateGroup(ctx, 1, "权限测试群", []int64{2, 3})

	// 群主能改
	if err := svc.SetGroupSearchable(ctx, 1, view.ID, false); err != nil {
		t.Fatalf("群主应能改：%v", err)
	}
	// 普通成员不能改
	if err := svc.SetGroupSearchable(ctx, 2, view.ID, true); err == nil {
		t.Fatal("普通成员不该能改群的 searchable")
	}
}

// 单聊不能设置 searchable。
func TestSetGroupSearchable_DirectForbidden(t *testing.T) {
	svc, _, _ := newTestService(t)
	ctx := context.Background()

	conv, _ := svc.OpenDirect(ctx, 1, 2)
	if err := svc.SetGroupSearchable(ctx, 1, conv.ID, false); err == nil {
		t.Fatal("单聊不该能设置 searchable")
	}
}

// 空关键字报错。
func TestSearchGroups_EmptyQuery(t *testing.T) {
	svc, _, _ := newTestService(t)
	ctx := context.Background()

	if _, err := svc.SearchGroups(ctx, "  ", 20); err == nil {
		t.Fatal("空关键字应报错")
	}
}
