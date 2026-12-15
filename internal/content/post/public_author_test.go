package post_test

// 「某用户的公开帖子」与「公开帖统计」的守护测试（2026-12-14）。
//
// 守住：
//  1. ListPublicByAuthor 只返回 published 且**非匿名**帖
//  2. 匿名帖**不出现**（匿名对外不展示作者，不能归到人头上）
//  3. 待审/已拒不出现
//  4. 统计只算公开帖

import (
	"context"
	"net/http"
	"testing"

	"nongyu-backend-plus/internal/content/post"
)

// 匿名帖不出现在公开列表里。
func TestListPublicByAuthor_HidesAnonymous(t *testing.T) {
	r, svc, _, _ := newEnv(t)
	createPost(t, r, "7", "公开帖")

	// 用户7 再发一条匿名帖
	if _, err := svc.Create(context.Background(), 7, post.CreateInput{
		Board: string(post.BoardCourtyard), Title: "匿名帖", Body: "不想被认出来",
		Anonymous: true,
	}); err != nil {
		t.Fatalf("发匿名帖失败：%v", err)
	}

	res, err := svc.ListPublicByAuthor(context.Background(), 7, "", post.PageCursor{}, 20)
	if err != nil {
		t.Fatalf("查询失败：%v", err)
	}
	if len(res.Items) != 1 {
		t.Fatalf("公开列表应只有 1 条（匿名帖被排除），实际 %d", len(res.Items))
	}
	for _, p := range res.Items {
		if p.Anonymous {
			t.Fatalf("匿名帖不该出现在公开列表：%+v", p)
		}
	}
}

// 待审帖不出现在公开列表里。
func TestListPublicByAuthor_HidesPending(t *testing.T) {
	_, svc, repo, _ := newEnv(t)

	p := createThroughSvc(t, svc, 7, "待审帖", "内容")
	if err := repo.SetStatus(context.Background(), p.ID, post.StatusPending, ""); err != nil {
		t.Fatalf("设为待审失败：%v", err)
	}

	res, err := svc.ListPublicByAuthor(context.Background(), 7, "", post.PageCursor{}, 20)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Items) != 0 {
		t.Fatalf("待审帖不该出现在公开列表，实际 %d 条", len(res.Items))
	}
}

// 空作者返回空，不报错。
func TestListPublicByAuthor_ZeroAuthor(t *testing.T) {
	_, svc, _, _ := newEnv(t)
	res, err := svc.ListPublicByAuthor(context.Background(), 0, "", post.PageCursor{}, 20)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Items) != 0 {
		t.Fatalf("authorID=0 应返回空，实际 %d 条", len(res.Items))
	}
}

// 公开帖列表：只给 published 且非匿名的。
func TestPublicPostsHTTP(t *testing.T) {
	r, _, _, _ := newEnv(t)
	createPost(t, r, "7", "公开帖")

	code, body := do(t, r, http.MethodGet, "/users/7/posts", "8", nil)
	if code != http.StatusOK {
		t.Fatalf("应 200，实际 %d %v", code, body)
	}
	items, _ := body["items"].([]any)
	if len(items) != 1 {
		t.Fatalf("用户7 应有 1 条公开帖，实际 %d", len(items))
	}
}

// 非法 id → 400。
func TestPublicPostsHTTP_BadID(t *testing.T) {
	r, _, _, _ := newEnv(t)
	code, _ := do(t, r, http.MethodGet, "/users/abc/posts", "8", nil)
	if code != http.StatusBadRequest {
		t.Fatalf("非法 id 应 400，实际 %d", code)
	}
}

// 公开帖统计只算 published 且非匿名。
func TestAuthorPublicStats_OnlyPublic(t *testing.T) {
	_, svc, _, _ := newEnv(t)

	// 发一条公开帖
	createThroughSvc(t, svc, 7, "公开帖", "内容")
	// 发一条匿名帖（不该计入）
	if _, err := svc.Create(context.Background(), 7, post.CreateInput{
		Board: string(post.BoardCourtyard), Title: "匿名帖", Body: "x", Anonymous: true,
	}); err != nil {
		t.Fatal(err)
	}

	st, err := svc.AuthorPublicStats(context.Background(), 7)
	if err != nil {
		t.Fatal(err)
	}
	if st.PostCount != 1 {
		t.Fatalf("统计应只算公开帖（1 条），实际 %d", st.PostCount)
	}
}
