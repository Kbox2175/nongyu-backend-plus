package feed

// 管理端内容管理端点测试：列表 / 下架 / 恢复。
//
// 重点覆盖：
//   - 管理端列表能看到已删（用户端看不到）
//   - DELETE 后 /feed/:id 变 404、列表里消失，但管理端 includeDeleted 仍可见
//   - restore 后恢复可见
//   - 404 / 400 等边界
//   - secondclass 的公共缓存管理端端点单独测

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
)

func newAdminRouter(svc *Service) *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	RegisterAdmin(r, svc)
	return r
}

func TestAdminListShowsDeleted(t *testing.T) {
	svc, repo := newSubmitService()
	base := svc.Now()
	build := func(sid int64, title string) *Item {
		it, err := BuildItem(SourceInput{
			SourceType:  SourcePost,
			SourceID:    sid,
			Title:       title,
			PublishedAt: base.Add(-time.Hour),
		})
		if err != nil {
			t.Fatalf("构造失败：%v", err)
		}
		if err := repo.Upsert(t.Context(), it); err != nil {
			t.Fatalf("写入失败：%v", err)
		}
		return it
	}
	a := build(1, "帖子A")
	b := build(2, "帖子B")
	_ = b

	if err := svc.AdminDelete(t.Context(), a.ID); err != nil {
		t.Fatalf("删除失败：%v", err)
	}

	// 默认列表（不含已删）
	items, _, err := svc.AdminList(t.Context(), AdminQuery{}, 0, 50)
	if err != nil {
		t.Fatalf("AdminList 失败：%v", err)
	}
	if len(items) != 1 || items[0].ID != b.ID {
		t.Fatalf("默认列表应只剩 1 条未删的，实际 %d 条", len(items))
	}

	// includeDeleted → 两条都在
	items, _, err = svc.AdminList(t.Context(), AdminQuery{IncludeDeleted: true}, 0, 50)
	if err != nil {
		t.Fatalf("AdminList(includeDeleted) 失败：%v", err)
	}
	if len(items) != 2 {
		t.Fatalf("includeDeleted 应有 2 条，实际 %d", len(items))
	}
	for _, it := range items {
		if it.ID == a.ID && it.DeletedAt.IsZero() {
			t.Fatal("已删条目应带 DeletedAt")
		}
	}

	// onlyDeleted → 只有已删的那条
	items, _, _ = svc.AdminList(t.Context(), AdminQuery{OnlyDeleted: true}, 0, 50)
	if len(items) != 1 || items[0].ID != a.ID {
		t.Fatalf("onlyDeleted 应只有 1 条已删的，实际 %d", len(items))
	}
}

func TestAdminDeleteThenUserInvisible(t *testing.T) {
	svc, repo := newSubmitService()
	base := svc.Now()
	it, err := BuildItem(SourceInput{SourceType: SourcePost, SourceID: 9, Title: "T", PublishedAt: base.Add(-time.Hour)})
	if err != nil {
		t.Fatalf("构造失败：%v", err)
	}
	if err := repo.Upsert(t.Context(), it); err != nil {
		t.Fatalf("写入失败：%v", err)
	}

	// 管理端删
	if err := svc.AdminDelete(t.Context(), it.ID); err != nil {
		t.Fatalf("删除失败：%v", err)
	}
	// 用户端 Get 应 404
	if _, err := svc.Get(t.Context(), it.ID); err == nil {
		t.Fatal("软删后用户端 Get 应返回 ErrNotFound")
	}
	// 用户端列表看不到
	page, err := svc.List(t.Context(), Query{}, "", 10)
	if err != nil {
		t.Fatalf("List 失败：%v", err)
	}
	if len(page.Items) != 0 {
		t.Fatalf("软删后用户端列表应为空，实际 %d", len(page.Items))
	}
	// 管理端 includeDeleted 看得到
	items, _, _ := svc.AdminList(t.Context(), AdminQuery{IncludeDeleted: true}, 0, 10)
	if len(items) != 1 {
		t.Fatalf("管理端 includeDeleted 应有 1 条，实际 %d", len(items))
	}
}

func TestAdminRestore(t *testing.T) {
	svc, repo := newSubmitService()
	base := svc.Now()
	it, _ := BuildItem(SourceInput{SourceType: SourcePost, SourceID: 5, Title: "T", PublishedAt: base.Add(-time.Hour)})
	_ = repo.Upsert(t.Context(), it)

	_ = svc.AdminDelete(t.Context(), it.ID)
	if err := svc.AdminRestore(t.Context(), it.ID); err != nil {
		t.Fatalf("恢复失败：%v", err)
	}
	// 恢复后用户端能看见
	got, err := svc.Get(t.Context(), it.ID)
	if err != nil {
		t.Fatalf("恢复后 Get 应成功：%v", err)
	}
	if !got.DeletedAt.IsZero() {
		t.Fatal("恢复后 DeletedAt 应为零值")
	}
}

func TestAdminRestoreNotFound(t *testing.T) {
	svc, _ := newSubmitService()
	if err := svc.AdminRestore(t.Context(), 999999); err == nil {
		t.Fatal("不存在的 id 应报错")
	}
}

func TestAdminDeleteNotFound(t *testing.T) {
	svc, _ := newSubmitService()
	if err := svc.AdminDelete(t.Context(), 999999); err == nil {
		t.Fatal("不存在的 id 应报错")
	}
}

// TestAdminListFilterByReviewStatus 验证按 reviewStatus 筛选。
func TestAdminListFilterByReviewStatus(t *testing.T) {
	svc, repo := newSubmitService()
	base := svc.Now()
	mk := func(sid int64, rs string) *Item {
		it, _ := BuildItem(SourceInput{SourceType: SourcePost, SourceID: sid, Title: "x", PublishedAt: base.Add(-time.Hour)})
		it.ReviewStatus = rs
		_ = repo.Upsert(t.Context(), it)
		return it
	}
	pending := mk(1, ReviewPending)
	verified := mk(2, ReviewVerified)

	items, _, err := svc.AdminList(t.Context(), AdminQuery{ReviewStatus: ReviewVerified}, 0, 50)
	if err != nil {
		t.Fatalf("AdminList 失败：%v", err)
	}
	if len(items) != 1 || items[0].ID != verified.ID {
		t.Fatalf("按 verified 筛选应只有 1 条，实际 %d", len(items))
	}
	_ = pending
}

// TestAdminListPaging 验证 id DESC 游标翻页。
func TestAdminListPaging(t *testing.T) {
	svc, repo := newSubmitService()
	base := svc.Now()
	var ids []int64
	for i := int64(1); i <= 5; i++ {
		it, _ := BuildItem(SourceInput{SourceType: SourcePost, SourceID: i, Title: "x", PublishedAt: base.Add(-time.Hour)})
		_ = repo.Upsert(t.Context(), it)
		ids = append(ids, it.ID)
	}
	// 第一页 limit=2
	page1, hasMore, err := svc.AdminList(t.Context(), AdminQuery{}, 0, 2)
	if err != nil {
		t.Fatalf("AdminList 失败：%v", err)
	}
	if !hasMore || len(page1) != 2 {
		t.Fatalf("第一页应 2 条 hasMore=true，实际 %d/%v", len(page1), hasMore)
	}
	// 第二页 afterId = 最后一页最后一条
	page2, _, err := svc.AdminList(t.Context(), AdminQuery{}, page1[len(page1)-1].ID, 2)
	if err != nil {
		t.Fatalf("AdminList 第二页失败：%v", err)
	}
	if len(page2) != 2 {
		t.Fatalf("第二页应 2 条，实际 %d", len(page2))
	}
	// 确保翻页不重复
	seen := map[int64]bool{}
	for _, it := range append(page1, page2...) {
		if seen[it.ID] {
			t.Fatalf("翻页出现重复 id=%d", it.ID)
		}
		seen[it.ID] = true
	}
	_ = ids
}

// TestHTTPAdminFeedItems 走 HTTP 验证参数解析与错误码。
func TestHTTPAdminFeedItems(t *testing.T) {
	svc, repo := newSubmitService()
	base := svc.Now()
	it, _ := BuildItem(SourceInput{SourceType: SourcePost, SourceID: 1, Title: "T", PublishedAt: base.Add(-time.Hour)})
	_ = repo.Upsert(t.Context(), it)
	r := newTestRouter(svc)
	RegisterAdmin(r, svc)

	// 正常列表
	code, body := getJSON(t, r, "/admin/feed/items")
	if code != http.StatusOK {
		t.Fatalf("应 200，实际 %d: %s", code, body)
	}
	var resp AdminListResponse
	if err := json.Unmarshal(body, &resp); err != nil {
		t.Fatalf("响应非法：%v", err)
	}
	if len(resp.Items) != 1 || resp.Items[0].ID != it.ID {
		t.Fatalf("应 1 条，实际 %+v", resp)
	}

	// 非法 source
	code, _ = getJSON(t, r, "/admin/feed/items?source=bogus")
	if code != http.StatusBadRequest {
		t.Fatalf("非法 source 应 400，实际 %d", code)
	}
	// 非法 reviewStatus
	code, _ = getJSON(t, r, "/admin/feed/items?reviewStatus=bogus")
	if code != http.StatusBadRequest {
		t.Fatalf("非法 reviewStatus 应 400，实际 %d", code)
	}
	// 非法 afterId
	code, _ = getJSON(t, r, "/admin/feed/items?afterId=abc")
	if code != http.StatusBadRequest {
		t.Fatalf("非法 afterId 应 400，实际 %d", code)
	}
	// 非法 limit
	code, _ = getJSON(t, r, "/admin/feed/items?limit=0")
	if code != http.StatusBadRequest {
		t.Fatalf("limit=0 应 400，实际 %d", code)
	}
	// 正常 includeDeleted=true
	code, body = getJSON(t, r, "/admin/feed/items?includeDeleted=true")
	if code != http.StatusOK {
		t.Fatalf("includeDeleted 应 200，实际 %d: %s", code, body)
	}
}

// TestHTTPAdminDeleteAndRestore 走 HTTP 验证下架/恢复。
func TestHTTPAdminDeleteAndRestore(t *testing.T) {
	svc, repo := newSubmitService()
	base := svc.Now()
	it, _ := BuildItem(SourceInput{SourceType: SourcePost, SourceID: 1, Title: "T", PublishedAt: base.Add(-time.Hour)})
	_ = repo.Upsert(t.Context(), it)
	r := newTestRouter(svc)
	RegisterAdmin(r, svc)

	// DELETE
	req := httptest.NewRequest(http.MethodDelete, "/admin/feed/items/"+itoa(it.ID), nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("DELETE 应 200，实际 %d: %s", w.Code, w.Body.String())
	}

	// DELETE 不存在的 → 404
	req = httptest.NewRequest(http.MethodDelete, "/admin/feed/items/999999", nil)
	w = httptest.NewRecorder()
	r.ServeHTTP(w, req)
	if w.Code != http.StatusNotFound {
		t.Fatalf("DELETE 不存在应 404，实际 %d", w.Code)
	}

	// DELETE 非法 id → 400
	req = httptest.NewRequest(http.MethodDelete, "/admin/feed/items/abc", nil)
	w = httptest.NewRecorder()
	r.ServeHTTP(w, req)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("DELETE 非法 id 应 400，实际 %d", w.Code)
	}

	// POST restore
	req = httptest.NewRequest(http.MethodPost, "/admin/feed/items/"+itoa(it.ID)+"/restore", nil)
	w = httptest.NewRecorder()
	r.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("restore 应 200，实际 %d: %s", w.Code, w.Body.String())
	}
}
