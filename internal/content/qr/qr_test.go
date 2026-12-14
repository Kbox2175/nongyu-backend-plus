package qr_test

// 二维码签发与解析的守护测试。
//
// 重点：
//  1. 码是随机的，不含目标 ID（不能让人从码里读出「谁是谁」）
//  2. 过期/吊销要能区分，给不同提示
//  3. 复用同一张码，不因反复打开而增殖
//  4. 刷新会吊销旧码

import (
	"context"
	"strings"
	"testing"
	"time"

	"nongyu-backend-plus/internal/content/qr"
	"nongyu-backend-plus/internal/content/qr/store"
)

// newSvc 造一个带可控时钟的服务。
func newSvc(t *testing.T) (*qr.Service, *time.Time) {
	t.Helper()
	now := time.Date(2026, 12, 14, 10, 0, 0, 0, time.UTC)
	clock := &now
	svc := qr.New(qr.Options{
		Repo:  store.NewQRMemoryRepo(),
		Clock: func() time.Time { return *clock },
	})
	return svc, clock
}

// 签发的码不含目标 ID。
func TestIssue_CodeDoesNotLeakTarget(t *testing.T) {
	svc, _ := newSvc(t)
	ctx := context.Background()

	tok, err := svc.Issue(ctx, qr.IssueInput{Kind: qr.KindUser, TargetID: 12345, IssuedBy: 12345})
	if err != nil {
		t.Fatalf("签发失败：%v", err)
	}
	if tok.Code == "" {
		t.Fatal("码不能为空")
	}
	// 码里不该出现目标 ID 的十进制形式。
	if strings.Contains(tok.Code, "12345") {
		t.Fatalf("码里泄露了目标 ID：%s", tok.Code)
	}
	// 也不该是可预测的短码（长度要有基本保证）。
	if len(tok.Code) < 12 {
		t.Fatalf("码太短，容易被枚举：%q（%d 字符）", tok.Code, len(tok.Code))
	}
}

// 每次签发都是不同的码。
func TestIssue_CodesAreUnique(t *testing.T) {
	svc, _ := newSvc(t)
	ctx := context.Background()

	seen := map[string]bool{}
	for i := 0; i < 20; i++ {
		tok, err := svc.Issue(ctx, qr.IssueInput{
			Kind: qr.KindUser, TargetID: int64(1000 + i), IssuedBy: int64(1000 + i),
		})
		if err != nil {
			t.Fatalf("第 %d 次签发失败：%v", i, err)
		}
		if seen[tok.Code] {
			t.Fatalf("出现重复码：%s", tok.Code)
		}
		seen[tok.Code] = true
	}
}

// 解析能拿回正确的目标。
func TestResolve_ReturnsTarget(t *testing.T) {
	svc, _ := newSvc(t)
	ctx := context.Background()

	tok, _ := svc.Issue(ctx, qr.IssueInput{Kind: qr.KindGroup, TargetID: 777, IssuedBy: 1})
	got, err := svc.Resolve(ctx, tok.Code)
	if err != nil {
		t.Fatalf("解析失败：%v", err)
	}
	if got.Kind != qr.KindGroup || got.TargetID != 777 {
		t.Fatalf("目标不对：kind=%s targetID=%d", got.Kind, got.TargetID)
	}
}

// 过期的码报「已过期」而不是「无效」——提示不同，用户行动也不同。
func TestResolve_ExpiredGivesSpecificError(t *testing.T) {
	svc, clock := newSvc(t)
	ctx := context.Background()

	tok, _ := svc.Issue(ctx, qr.IssueInput{Kind: qr.KindUser, TargetID: 1, IssuedBy: 1})

	// 把时钟拨到过期之后。
	*clock = tok.ExpiresAt.Add(time.Second)

	_, err := svc.Resolve(ctx, tok.Code)
	if err == nil {
		t.Fatal("过期码应报错")
	}
	if !strings.Contains(err.Error(), "过期") {
		t.Fatalf("应提示过期，实际：%v", err)
	}
}

// 吊销的码报「已失效」。
func TestResolve_RevokedGivesSpecificError(t *testing.T) {
	svc, _ := newSvc(t)
	ctx := context.Background()

	tok, _ := svc.Issue(ctx, qr.IssueInput{Kind: qr.KindUser, TargetID: 1, IssuedBy: 1})
	if err := svc.Revoke(ctx, tok.Code); err != nil {
		t.Fatalf("吊销失败：%v", err)
	}

	_, err := svc.Resolve(ctx, tok.Code)
	if err == nil {
		t.Fatal("吊销码应报错")
	}
	if !strings.Contains(err.Error(), "失效") {
		t.Fatalf("应提示失效，实际：%v", err)
	}
}

// 不存在的码报「无效」。
func TestResolve_UnknownCode(t *testing.T) {
	svc, _ := newSvc(t)
	_, err := svc.Resolve(context.Background(), "NOTAREALCODE")
	if err == nil {
		t.Fatal("不存在的码应报错")
	}
	if !strings.Contains(err.Error(), "无效") {
		t.Fatalf("应提示无效，实际：%v", err)
	}
}

// **关键**：反复取「我的码」返回同一张，不会增殖。
func TestIssueOrReuse_SameCode(t *testing.T) {
	svc, _ := newSvc(t)
	ctx := context.Background()

	first, err := svc.IssueOrReuse(ctx, qr.KindUser, 42, 42)
	if err != nil {
		t.Fatalf("首次失败：%v", err)
	}
	for i := 0; i < 5; i++ {
		again, err := svc.IssueOrReuse(ctx, qr.KindUser, 42, 42)
		if err != nil {
			t.Fatalf("第 %d 次失败：%v", i+2, err)
		}
		if again.Code != first.Code {
			t.Fatalf("应复用同一张码，实际换了：%s -> %s", first.Code, again.Code)
		}
	}
}

// 过期的码不复用，会重新签发。
func TestIssueOrReuse_ReissuesAfterExpiry(t *testing.T) {
	svc, clock := newSvc(t)
	ctx := context.Background()

	first, _ := svc.IssueOrReuse(ctx, qr.KindUser, 42, 42)
	*clock = first.ExpiresAt.Add(time.Second)

	second, err := svc.IssueOrReuse(ctx, qr.KindUser, 42, 42)
	if err != nil {
		t.Fatalf("失败：%v", err)
	}
	if second.Code == first.Code {
		t.Fatal("过期后应签发新码")
	}
}

// 刷新会吊销旧码：否则「刷新」只是多发一张。
func TestIssue_RefreshRevokesOld(t *testing.T) {
	svc, _ := newSvc(t)
	ctx := context.Background()

	first, _ := svc.Issue(ctx, qr.IssueInput{Kind: qr.KindGroup, TargetID: 9, IssuedBy: 1})

	second, err := svc.Issue(ctx, qr.IssueInput{
		Kind: qr.KindGroup, TargetID: 9, IssuedBy: 1, Refresh: true,
	})
	if err != nil {
		t.Fatalf("刷新失败：%v", err)
	}
	if second.Code == first.Code {
		t.Fatal("刷新应得到新码")
	}

	// 旧码必须失效。
	if _, err := svc.Resolve(ctx, first.Code); err == nil {
		t.Fatal("刷新后旧码应失效")
	}
	// 新码可用。
	if _, err := svc.Resolve(ctx, second.Code); err != nil {
		t.Fatalf("新码应可用：%v", err)
	}
}

// 空 code 报参数错误。
func TestResolve_EmptyCode(t *testing.T) {
	svc, _ := newSvc(t)
	if _, err := svc.Resolve(context.Background(), "  "); err == nil {
		t.Fatal("空 code 应报错")
	}
}

// 非法 kind 被拒。
func TestIssue_InvalidKind(t *testing.T) {
	svc, _ := newSvc(t)
	_, err := svc.Issue(context.Background(), qr.IssueInput{
		Kind: qr.Kind("bogus"), TargetID: 1, IssuedBy: 1,
	})
	if err == nil {
		t.Fatal("非法 kind 应报错")
	}
}
