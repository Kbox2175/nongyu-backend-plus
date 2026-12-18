package post_test

// 类型规则标签 need_review 的守护测试（2026-12-18 维护者规则）。
//
// 规则：post_rule 表给某类型打了 need_review 标签 → 该类型发帖后**必定待审**
// （与机器审核是否命中无关），因此不会进公开列表与 feed；须管理员放行。
// 改标题/正文后重新进入待审（放行后再改也不能绕过审核）。

import (
	"context"
	"errors"
	"testing"
	"time"

	"nongyu-backend-plus/internal/content/post"
	"nongyu-backend-plus/internal/content/post/store"
)

// countingFeedHook 记录 feed 钩子被调用的次数（验证待审帖不进流）。
type countingFeedHook struct {
	created int
	deleted int
}

func (h *countingFeedHook) PostCreated(context.Context, post.FeedEvent) { h.created++ }
func (h *countingFeedHook) PostDeleted(context.Context, int64)          { h.deleted++ }

// 内置种子：feedback 带 need_review，courtyard 不带。
func TestSeedPostRules_FeedbackHasNeedReview(t *testing.T) {
	r := store.NewSeedPostRules()
	tags, err := r.TagsFor(context.Background(), post.BoardFeedback)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, tag := range tags {
		if tag == post.RuleTagNeedReview {
			found = true
		}
	}
	if !found {
		t.Fatalf("feedback 种子应带 need_review 标签，实际 %v", tags)
	}
	other, err := r.TagsFor(context.Background(), post.BoardCourtyard)
	if err != nil {
		t.Fatal(err)
	}
	if len(other) != 0 {
		t.Fatalf("courtyard 不该带规则标签，实际 %v", other)
	}
}

// 反馈贴发帖必定待审：即便是干净内容、审核器也不命中；且不进 feed、不进公开列表。
func TestCreate_NeedReviewTagForcesPendingAndSkipsFeed(t *testing.T) {
	repo := store.NewPostMemoryRepo(func() time.Time { return t0 })
	svc := post.New(post.Options{
		Repo: repo, Clock: fixedClock{now: t0},
		DetailRules: store.NewSeedDetailRules(),
		RuleTags:    store.NewSeedPostRules(),
	})
	hook := &countingFeedHook{}
	svc.SetFeedHook(hook)
	ctx := context.Background()

	p, err := svc.Create(ctx, 1001, post.CreateInput{
		Board: string(post.BoardFeedback), Title: "问题反馈", Body: "干净的正常内容",
	})
	if err != nil {
		t.Fatalf("发帖失败：%v", err)
	}
	if p.Status != post.StatusPending {
		t.Fatalf("带 need_review 的类型应必定待审，实际 %s", p.Status)
	}
	if p.ModerationReason == "" {
		t.Fatal("待审时应写入原因说明")
	}
	if hook.created != 0 {
		t.Fatalf("待审帖不该进 feed，实际 PostCreated 调用 %d 次", hook.created)
	}
	list, err := svc.List(ctx, post.BoardFeedback, 0, post.PageCursor{}, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(list.Items) != 0 {
		t.Fatalf("待审帖不该出现在公开列表，实际 %d 条", len(list.Items))
	}
}

// 没有规则标签的类型照常发布并入流。
func TestCreate_NoRuleTagStillPublishes(t *testing.T) {
	repo := store.NewPostMemoryRepo(func() time.Time { return t0 })
	svc := post.New(post.Options{
		Repo: repo, Clock: fixedClock{now: t0},
		DetailRules: store.NewSeedDetailRules(),
		RuleTags:    store.NewSeedPostRules(),
	})
	hook := &countingFeedHook{}
	svc.SetFeedHook(hook)
	ctx := context.Background()

	p, err := svc.Create(ctx, 1001, post.CreateInput{
		Board: string(post.BoardCourtyard), Title: "标题", Body: "正文",
	})
	if err != nil {
		t.Fatalf("发帖失败：%v", err)
	}
	if p.Status != post.StatusPublished {
		t.Fatalf("未带标签的类型应正常发布，实际 %s", p.Status)
	}
	if hook.created != 1 {
		t.Fatalf("已发布帖应进 feed 一次，实际 %d", hook.created)
	}
}

// 管理员放行后再改标题/正文 → 重新进入待审并下架 feed。
func TestUpdate_NeedReviewTagRePendsAfterApproval(t *testing.T) {
	repo := store.NewPostMemoryRepo(func() time.Time { return t0 })
	svc := post.New(post.Options{
		Repo: repo, Clock: fixedClock{now: t0},
		DetailRules: store.NewSeedDetailRules(),
		RuleTags:    store.NewSeedPostRules(),
	})
	hook := &countingFeedHook{}
	svc.SetFeedHook(hook)
	ctx := context.Background()

	p, err := svc.Create(ctx, 1001, post.CreateInput{
		Board: string(post.BoardFeedback), Title: "标题", Body: "正文",
	})
	if err != nil {
		t.Fatalf("发帖失败：%v", err)
	}
	if _, err := svc.Moderate(ctx, p.ID, true, ""); err != nil {
		t.Fatalf("放行失败：%v", err)
	}
	body := "改过的正文"
	got, err := svc.Update(ctx, 1001, p.ID, post.UpdateInput{Body: &body})
	if err != nil {
		t.Fatalf("编辑失败：%v", err)
	}
	if got.Status != post.StatusPending {
		t.Fatalf("带 need_review 的帖子改动内容后应重新待审，实际 %s", got.Status)
	}
	list, err := svc.List(ctx, post.BoardFeedback, 0, post.PageCursor{}, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(list.Items) != 0 {
		t.Fatalf("重新待审后不该在公开列表，实际 %d 条", len(list.Items))
	}
}

// ruleErrorRepo 是永远返回读取错误的规则仓库。
type ruleErrorRepo struct{}

func (ruleErrorRepo) TagsFor(context.Context, post.Board) ([]string, error) {
	return nil, errors.New("规则表读取失败（测试）")
}

// 规则读取失败时 fail-closed：按待审处理，不让内容绕过审核进 feed。
func TestCreate_RuleReadErrorFailsClosedToPending(t *testing.T) {
	repo := store.NewPostMemoryRepo(func() time.Time { return t0 })
	svc := post.New(post.Options{
		Repo: repo, Clock: fixedClock{now: t0},
		DetailRules: store.NewSeedDetailRules(),
		RuleTags:    ruleErrorRepo{},
	})
	hook := &countingFeedHook{}
	svc.SetFeedHook(hook)
	ctx := context.Background()

	p, err := svc.Create(ctx, 1001, post.CreateInput{
		Board: string(post.BoardFeedback), Title: "标题", Body: "正文",
	})
	if err != nil {
		t.Fatalf("发帖失败：%v", err)
	}
	if p.Status != post.StatusPending {
		t.Fatalf("规则读取失败应按待审处理，实际 %s", p.Status)
	}
	if hook.created != 0 {
		t.Fatalf("待审帖不该进 feed，实际 %d", hook.created)
	}
}
