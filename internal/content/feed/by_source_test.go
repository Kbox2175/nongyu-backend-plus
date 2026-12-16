package feed

// 按上游活动 id 取单条（GET /feed/secondclass/activities/:sourceId）的测试
// （2026-12-15）。
//
// 守住：
//  1. 按 sourceId 取得到单条，响应形状与 /feed/:id 一致（含 payload）
//  2. 未进流 → 404 feed_not_found
//  3. 已软删 → 404（与 Get 同口径，删了就是不存在）
//  4. **已过期 / 已截止超 24h 也能取到**（不套列表的推荐可见性）
//  5. sourceId 非正整数 → 400 invalid_params

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"testing"
	"time"
)

// seedExpiredActivity 造一条「列表里已被过期过滤掉」的活动。
func seedExpiredActivity(t *testing.T, svc *Service, ctx context.Context, sid int64) {
	t.Helper()
	now := svc.Now()
	expired := now.Add(-48 * time.Hour)
	signupEnd := now.Add(-30 * time.Hour) // 已截止超 24h → 列表中不展示
	it, err := BuildItem(SourceInput{
		SourceType:    SourceSecondclassPost,
		SourceID:      sid,
		Title:         "已截止很久的活动",
		CoverURL:      "https://file.sicau.edu.cn/y.jpg",
		PublishedAt:   expired,
		StartAt:       expired,
		ExpiresAt:     &expired,
		SignupStartAt: &signupEnd,
		Extra: map[string]any{
			"groupNos": []string{"123456789"},
			"qqs":      []string{"987654321"},
		},
	})
	if err != nil {
		t.Fatalf("构造失败：%v", err)
	}
	if err := svc.Upsert(ctx, it); err != nil {
		t.Fatalf("写入失败：%v", err)
	}
}

// 按 sourceId 能取到单条，含 payload。
func TestGetBySource_OK(t *testing.T) {
	svc, repo := newSubmitService()
	ctx := context.Background()
	seedListActivity(t, svc, ctx, 100381522)

	// 加一点 payload 字段（群号）
	it, err := repo.FindBySource(ctx, SourceSecondclassPost, 100381522)
	if err != nil {
		t.Fatal(err)
	}
	var p map[string]any
	if err := json.Unmarshal(it.Payload, &p); err != nil {
		t.Fatal(err)
	}
	p["groupNos"] = []string{"123456789"}
	merged, _ := json.Marshal(p)
	it.Payload = merged
	if err := svc.Upsert(ctx, it); err != nil {
		t.Fatal(err)
	}

	got, err := svc.GetBySource(ctx, SourceSecondclassPost, 100381522)
	if err != nil {
		t.Fatalf("应取到：%v", err)
	}
	if got.Title != "【资】职业规划大赛活动" {
		t.Fatalf("标题不对：%s", got.Title)
	}
	var payload map[string]any
	if err := json.Unmarshal(got.Payload, &payload); err != nil {
		t.Fatal(err)
	}
	if _, ok := payload["groupNos"]; !ok {
		t.Fatal("payload 应含 groupNos")
	}
}

// 未进流 → ErrNotFound。
func TestGetBySource_NotFound(t *testing.T) {
	svc, _ := newSubmitService()
	_, err := svc.GetBySource(context.Background(), SourceSecondclassPost, 999999)
	if !errors.Is(err, ErrNotFound) {
		t.Fatalf("应 ErrNotFound，实际 %v", err)
	}
}

// 已软删 → ErrNotFound（与 Get 同口径）。
func TestGetBySource_DeletedIsNotFound(t *testing.T) {
	svc, repo := newSubmitService()
	ctx := context.Background()
	seedListActivity(t, svc, ctx, 100381522)

	if err := repo.DeleteBySource(ctx, SourceSecondclassPost, 100381522, svc.Now()); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.GetBySource(ctx, SourceSecondclassPost, 100381522); !errors.Is(err, ErrNotFound) {
		t.Fatalf("已删应 ErrNotFound，实际 %v", err)
	}
}

// **已过期也能取到**：不套列表的过期/分层可见性。
func TestGetBySource_ExpiredStillVisible(t *testing.T) {
	svc, _ := newSubmitService()
	ctx := context.Background()
	seedExpiredActivity(t, svc, ctx, 100381999)

	// 列表里已不可见（无搜索时筛掉过期与已截止超 24h）
	page, err := svc.List(ctx, Query{Source: SourceSecondclassPost}, "", 20)
	if err != nil {
		t.Fatal(err)
	}
	for _, it := range page.Items {
		if it.SourceID == 100381999 {
			t.Fatal("列表里不该展示已过期条目（前提校验失败）")
		}
	}

	// 详情仍可访问
	got, err := svc.GetBySource(ctx, SourceSecondclassPost, 100381999)
	if err != nil {
		t.Fatalf("详情应仍可访问：%v", err)
	}
	if got.SourceID != 100381999 {
		t.Fatalf("取到的不是目标条目：%d", got.SourceID)
	}
}

// HTTP：200 + 正确形状。
func TestHTTPGetBySource(t *testing.T) {
	svc, _ := newSubmitService()
	ctx := context.Background()
	seedListActivity(t, svc, ctx, 100381522)
	r := newTestRouter(svc)

	code, body := getJSON(t, r, "/feed/secondclass/activities/100381522")
	if code != http.StatusOK {
		t.Fatalf("应 200，实际 %d（%s）", code, body)
	}
	var v itemView
	if err := json.Unmarshal(body, &v); err != nil {
		t.Fatalf("响应非法：%v", err)
	}
	if v.SourceID != 100381522 || v.SourceType != string(SourceSecondclassPost) {
		t.Fatalf("来源字段不对：%+v", v)
	}
	if v.Payload == nil {
		t.Fatal("payload 应为非空")
	}
}

// HTTP：不存在 → 404 + code=feed_not_found。
func TestHTTPGetBySource_NotFound(t *testing.T) {
	svc, _ := newSubmitService()
	r := newTestRouter(svc)

	code, body := getJSON(t, r, "/feed/secondclass/activities/999999")
	if code != http.StatusNotFound {
		t.Fatalf("应 404，实际 %d（%s）", code, body)
	}
	var e errorResponse
	if err := json.Unmarshal(body, &e); err != nil {
		t.Fatal(err)
	}
	if e.Code != codeNotFound {
		t.Fatalf("错误码应 %s，实际 %s", codeNotFound, e.Code)
	}
}

// HTTP：非法 sourceId → 400。
func TestHTTPGetBySource_BadID(t *testing.T) {
	svc, _ := newSubmitService()
	r := newTestRouter(svc)

	for _, bad := range []string{"abc", "0", "-1"} {
		code, _ := getJSON(t, r, "/feed/secondclass/activities/"+bad)
		if code != http.StatusBadRequest {
			t.Fatalf("sourceId=%s 应 400，实际 %d", bad, code)
		}
	}
}
