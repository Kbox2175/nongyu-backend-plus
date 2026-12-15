package post_test

// 审核原因的守护测试（2026-12-15）。
//
// 守住：
//  1. 管理员驳回时给的原因**写到作者可见的 moderationReason**
//  2. 驳回不给原因时，不覆盖原有的机器命中原因
//  3. 放行时**不覆盖**历史命中原因（放行不需要解释，且原原因是追溯依据）
//  4. 状态没变但给了新原因时，仍能更新原因（「改驳回理由」这个操作要有效）
//  5. 编辑内容命中审核降级时，原因跟着落库

import (
	"context"
	"net/http"
	"testing"

	"nongyu-backend-plus/internal/content/post"
)

// 驳回时带原因 → moderationReason 出现在作者视角的响应里。
func TestModerate_RejectWithReason(t *testing.T) {
	r, svc, _, _ := newEnv(t)
	p := createThroughSvc(t, svc, 7, "要驳回的帖", "内容")

	code, body := do(t, r, http.MethodPost, "/admin/posts/"+itoa(p.ID)+"/reject", "999",
		map[string]any{"reason": "含不适宜内容"})
	if code != http.StatusOK {
		t.Fatalf("驳回应 200，实际 %d %v", code, body)
	}
	if body["moderationReason"] != "含不适宜内容" {
		t.Fatalf("应写入驳回原因，实际 %v", body["moderationReason"])
	}
	if body["status"] != post.StatusRejected {
		t.Fatalf("状态应为 rejected，实际 %v", body["status"])
	}
}

// 驳回不带原因 → 不报错，且不覆盖已有原因。
func TestModerate_RejectWithoutReason(t *testing.T) {
	r, svc, repo, _ := newEnv(t)
	p := createThroughSvc(t, svc, 7, "有命中原因的帖", "内容")

	// 先模拟机器命中：状态待审 + 原因
	if err := repo.SetStatus(context.Background(), p.ID, post.StatusPending, "包含敏感词"); err != nil {
		t.Fatal(err)
	}

	// 管理员驳回，不带 reason
	code, body := do(t, r, http.MethodPost, "/admin/posts/"+itoa(p.ID)+"/reject", "999", nil)
	if code != http.StatusOK {
		t.Fatalf("不带 reason 也应成功，实际 %d %v", code, body)
	}
	if body["moderationReason"] != "包含敏感词" {
		t.Fatalf("不该覆盖原有原因，实际 %v", body["moderationReason"])
	}
}

// 放行不覆盖历史命中原因。
func TestModerate_ApproveKeepsReason(t *testing.T) {
	_, svc, repo, _ := newEnv(t)
	p := createThroughSvc(t, svc, 7, "待放行的帖", "内容")

	if err := repo.SetStatus(context.Background(), p.ID, post.StatusPending, "包含敏感词"); err != nil {
		t.Fatal(err)
	}
	got, err := svc.Moderate(context.Background(), p.ID, true, "放行说明应被忽略")
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != post.StatusPublished {
		t.Fatalf("应放行为 published，实际 %q", got.Status)
	}
	if got.ModerationReason != "包含敏感词" {
		t.Fatalf("放行不该覆盖历史原因，实际 %q", got.ModerationReason)
	}
}

// 状态没变但给了新原因 → 仍能更新（管理员改驳回理由）。
func TestModerate_SameStatusUpdatesReason(t *testing.T) {
	_, svc, _, _ := newEnv(t)
	p := createThroughSvc(t, svc, 7, "已驳回的帖", "内容")

	if _, err := svc.Moderate(context.Background(), p.ID, false, "第一版理由"); err != nil {
		t.Fatal(err)
	}
	got, err := svc.Moderate(context.Background(), p.ID, false, "改过的理由")
	if err != nil {
		t.Fatalf("重复驳回不该报错：%v", err)
	}
	if got.ModerationReason != "改过的理由" {
		t.Fatalf("状态没变时也应更新原因，实际 %q", got.ModerationReason)
	}
}

// 重复驳回且原因相同 → 幂等，不报错。
func TestModerate_SameReasonIdempotent(t *testing.T) {
	_, svc, _, _ := newEnv(t)
	p := createThroughSvc(t, svc, 7, "重复驳回", "内容")

	if _, err := svc.Moderate(context.Background(), p.ID, false, "理由"); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Moderate(context.Background(), p.ID, false, "理由"); err != nil {
		t.Fatalf("同原因重复驳回应幂等成功：%v", err)
	}
}

// 作者在「我的帖子」里能看到驳回原因。
func TestMine_ShowsModerationReason(t *testing.T) {
	r, svc, _, _ := newEnv(t)
	p := createThroughSvc(t, svc, 7, "被驳回的帖", "内容")
	do(t, r, http.MethodPost, "/admin/posts/"+itoa(p.ID)+"/reject", "999",
		map[string]any{"reason": "重复发帖"})

	code, body := do(t, r, http.MethodGet, "/posts?mine=true", "7", nil)
	if code != http.StatusOK {
		t.Fatalf("我的帖子应 200，实际 %d", code)
	}
	items, _ := body["items"].([]any)
	if len(items) != 1 {
		t.Fatalf("应有 1 条，实际 %d", len(items))
	}
	m := items[0].(map[string]any)
	if m["status"] != post.StatusRejected {
		t.Fatalf("作者应看到 rejected 状态，实际 %v", m["status"])
	}
	if m["moderationReason"] != "重复发帖" {
		t.Fatalf("作者应看到驳回原因，实际 %v", m["moderationReason"])
	}
}

// 管理员驳回接口不带 body 也能工作（老客户端兼容）。
func TestModerate_NoBodyCompat(t *testing.T) {
	r, svc, _, _ := newEnv(t)
	p := createThroughSvc(t, svc, 7, "无 body 驳回", "内容")

	code, body := do(t, r, http.MethodPost, "/admin/posts/"+itoa(p.ID)+"/reject", "999", nil)
	if code != http.StatusOK {
		t.Fatalf("不带 body 应成功，实际 %d %v", code, body)
	}
}
