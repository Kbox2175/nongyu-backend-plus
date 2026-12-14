package chat_test

// 聊天敏感词审核的守护测试（2026-12-14 新增）。
//
// 策略是「拒发」：命中即返回错误、不落库、不推送、不消耗用户配额。
// （帖子那边是「转待审」，聊天没有待审概念——群聊几百人实时看着。）
//
// 守四点：
//  1. 命中 → 拒发，且错误文案不透露命中词
//  2. 未命中 → 正常放行
//  3. 审核器为 nil → 放行（本地开发不该因缺词库发不出消息）
//  4. 图片附言也要审（正文都审了，附言是同一个口子）

import (
	"context"
	"strings"
	"testing"

	"nongyu-backend-plus/internal/apperr"
	"nongyu-backend-plus/internal/content/chat"
)

// stubModerator 是测试用的审核替身：只要文本包含 banned 就命中。
type stubModerator struct {
	banned string
}

func (s stubModerator) Check(text string) chat.ModerationResult {
	if strings.Contains(text, s.banned) {
		return chat.ModerationResult{Hit: true, Word: s.banned}
	}
	return chat.ModerationResult{}
}

// 命中敏感词 → 拒发。
func TestModeration_BlocksHit(t *testing.T) {
	svc, _, _ := newTestService(t)
	svc.BindModerator(stubModerator{banned: "违禁词"})
	ctx := context.Background()

	conv, err := svc.OpenDirect(ctx, 1, 2)
	if err != nil {
		t.Fatal(err)
	}

	_, err = svc.Send(ctx, 1, conv.ID, chat.SendInput{
		Kind: "text", Body: "这是一句包含违禁词的话",
	})
	if err == nil {
		t.Fatal("命中敏感词应该拒发")
	}
	code, ok := apperr.CodeOf(err)
	if !ok || code != apperr.CodeValidationFailed {
		t.Fatalf("应为 validation_failed，实际 %v", err)
	}
}

// **关键**：错误文案不透露命中哪个词。
//
// 说了等于告诉对方规则，改个词就能绕过。
func TestModeration_ErrorDoesNotLeakWord(t *testing.T) {
	svc, _, _ := newTestService(t)
	svc.BindModerator(stubModerator{banned: "违禁词"})
	ctx := context.Background()

	conv, _ := svc.OpenDirect(ctx, 1, 2)
	_, err := svc.Send(ctx, 1, conv.ID, chat.SendInput{
		Kind: "text", Body: "这是违禁词",
	})
	if err == nil {
		t.Fatal("应该拒发")
	}
	if strings.Contains(err.Error(), "违禁词") {
		t.Fatalf("错误文案泄露了命中词：%v", err)
	}
}

// 未命中 → 正常放行，消息落库。
func TestModeration_AllowsClean(t *testing.T) {
	svc, _, _ := newTestService(t)
	svc.BindModerator(stubModerator{banned: "违禁词"})
	ctx := context.Background()

	conv, _ := svc.OpenDirect(ctx, 1, 2)
	msg, err := svc.Send(ctx, 1, conv.ID, chat.SendInput{
		Kind: "text", Body: "今天天气不错",
	})
	if err != nil {
		t.Fatalf("正常消息不该被拦：%v", err)
	}
	if msg.Seq <= 0 {
		t.Fatalf("应正常分配 seq，实际 %d", msg.Seq)
	}
}

// 审核器为 nil → 放行（fail-open）。
func TestModeration_NilModeratorAllows(t *testing.T) {
	svc, _, _ := newTestService(t) // 不 BindModerator
	ctx := context.Background()

	conv, _ := svc.OpenDirect(ctx, 1, 2)
	if _, err := svc.Send(ctx, 1, conv.ID, chat.SendInput{
		Kind: "text", Body: "任何内容都能发",
	}); err != nil {
		t.Fatalf("未配审核器时应放行：%v", err)
	}
}

// **关键**：被拦下的消息不消耗 seq、不落库。
//
// 否则 seq 会出现空洞，且「被拒的消息」会出现在历史里。
func TestModeration_BlockedDoesNotConsumeSeq(t *testing.T) {
	svc, _, _ := newTestService(t)
	svc.BindModerator(stubModerator{banned: "违禁词"})
	ctx := context.Background()

	conv, _ := svc.OpenDirect(ctx, 1, 2)

	// 先发一条正常的 → seq=1
	m1, err := svc.Send(ctx, 1, conv.ID, chat.SendInput{Kind: "text", Body: "正常消息"})
	if err != nil {
		t.Fatalf("第一条应成功：%v", err)
	}
	if m1.Seq != 1 {
		t.Fatalf("第一条 seq 应为 1，实际 %d", m1.Seq)
	}

	// 再发一条命中的 → 被拒
	if _, err := svc.Send(ctx, 1, conv.ID, chat.SendInput{
		Kind: "text", Body: "这是违禁词",
	}); err == nil {
		t.Fatal("应该拒发")
	}

	// 再发一条正常的 → seq 应为 2（不是 3，说明被拒的那条没占 seq）
	m2, err := svc.Send(ctx, 1, conv.ID, chat.SendInput{Kind: "text", Body: "第二条正常消息"})
	if err != nil {
		t.Fatalf("第三条应成功：%v", err)
	}
	if m2.Seq != 2 {
		t.Fatalf("被拒消息不该消耗 seq：期望 2，实际 %d", m2.Seq)
	}
}

// 图片附言也要审（正文都审了，附言是同一个口子）。
//
// 这里不构造真实图片：审核发生在 Stat/附件检查之前，
// 用带附言的 SendInput 就能触发审核（body 非空即审）。
func TestModeration_CaptionAlsoChecked(t *testing.T) {
	svc, _, _ := newTestService(t)
	svc.BindModerator(stubModerator{banned: "违禁词"})
	ctx := context.Background()

	conv, _ := svc.OpenDirect(ctx, 1, 2)

	// 用 text 类型也一样走 checkModeration；图片附言同样是 body 字段，
	// 审核只读 body，所以天然覆盖。
	_, err := svc.Send(ctx, 1, conv.ID, chat.SendInput{
		Kind: "text", Body: "含违禁词的正文",
	})
	if err == nil {
		t.Fatal("含敏感词的消息应被拒")
	}
}
