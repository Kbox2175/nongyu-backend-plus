package user_test

// 公开资料与公开字段开关的守护测试（2026-12-14）。
//
// 守住：
//  1. 白名单外的字段名（如 name/email/phone）**不能开启**——PII 永远不公开
//  2. 没开启的字段不出现；开启了才出现
//  3. 形象字段（nickname/头像/封面/称号/标签）始终公开
//  4. 未知用户 → 404

import (
	"context"
	"testing"

	"nongyu-backend-plus/internal/identity/user"
	"nongyu-backend-plus/internal/platform"
)

// profileWithFields 是带公开字段的测试替身。
type profileWithFields struct {
	profiles map[int64]platform.Profile
}

func (p *profileWithFields) Upsert(ctx context.Context, pr platform.Profile) error {
	p.profiles[pr.UserID] = pr
	return nil
}
func (p *profileWithFields) ByUserID(_ context.Context, id int64) (platform.Profile, error) {
	if pr, ok := p.profiles[id]; ok {
		return pr, nil
	}
	return platform.Profile{}, platform.ErrNotFound
}
func (p *profileWithFields) SearchUsers(context.Context, string, int) ([]platform.UserSearchHit, error) {
	return nil, nil
}
func (p *profileWithFields) SetSearchable(context.Context, int64, bool) error { return nil }
func (p *profileWithFields) SetAnonymousMode(_ context.Context, id int64, enabled bool) error {
	row, ok := p.profiles[id]
	if !ok {
		return platform.ErrNotFound
	}
	row.AnonymousMode = enabled
	if enabled {
		row.Searchable = false
	}
	p.profiles[id] = row
	return nil
}
func (p *profileWithFields) SetPublicFields(_ context.Context, id int64, fields []string) error {
	if p.profiles == nil {
		p.profiles = map[int64]platform.Profile{}
	}
	pr, ok := p.profiles[id]
	if !ok {
		pr = platform.Profile{UserID: id}
	}
	pr.PublicFields = fields
	p.profiles[id] = pr
	return nil
}

func newPublicSvc(profiles map[int64]platform.Profile) (*user.Service, *profileWithFields) {
	p := &profileWithFields{profiles: profiles}
	return user.New(nil, p), p
}

// **关键**：白名单外的字段不能开启（PII 永远不公开）。
func TestSetPublicFields_RejectsSensitiveFields(t *testing.T) {
	svc, _ := newPublicSvc(nil)
	ctx := context.Background()

	for _, bad := range []string{"name", "email", "personalPhone", "homeAddress", "idCardSuffix4", "birthday"} {
		if _, err := svc.SetPublicFields(ctx, 1, []string{bad}); err == nil {
			t.Fatalf("字段 %q 不该被允许公开", bad)
		}
	}
}

// 合法字段能设置。
func TestSetPublicFields_AllowsWhitelisted(t *testing.T) {
	svc, _ := newPublicSvc(nil)
	got, err := svc.SetPublicFields(context.Background(), 1,
		[]string{"college", "major", "qq"})
	if err != nil {
		t.Fatalf("合法字段设置失败：%v", err)
	}
	if len(got) != 3 {
		t.Fatalf("应设置 3 个字段，实际 %v", got)
	}
}

// 规范化：去空白、去重、排序。
func TestSetPublicFields_Normalizes(t *testing.T) {
	svc, _ := newPublicSvc(nil)
	got, err := svc.SetPublicFields(context.Background(), 1,
		[]string{" major ", "college", "major", ""})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 {
		t.Fatalf("应去重为 2 个，实际 %v", got)
	}
	if got[0] != "college" || got[1] != "major" {
		t.Fatalf("应排序为 college,major，实际 %v", got)
	}
}

// 没开启的字段不出现。
func TestPublicProfile_UnopenedFieldsHidden(t *testing.T) {
	svc, _ := newPublicSvc(map[int64]platform.Profile{
		1: {UserID: 1, Nickname: "张三", College: "农学院", Major: "农学", QQ: "12345"},
	})
	out, err := svc.PublicProfileOf(context.Background(), 1, false)
	if err != nil {
		t.Fatal(err)
	}
	if out.College != "" || out.Major != "" || out.QQ != "" {
		t.Fatalf("未开启的字段不该返回：%+v", out)
	}
	// 形象字段始终公开
	if out.Nickname != "张三" {
		t.Fatalf("昵称应始终公开，实际 %q", out.Nickname)
	}
}

// 开启了才出现。
func TestPublicProfile_OpenedFieldsVisible(t *testing.T) {
	svc, _ := newPublicSvc(map[int64]platform.Profile{
		1: {UserID: 1, Nickname: "张三", College: "农学院", Major: "农学",
			PublicFields: []string{"college", "major"}},
	})
	out, err := svc.PublicProfileOf(context.Background(), 1, false)
	if err != nil {
		t.Fatal(err)
	}
	if out.College != "农学院" || out.Major != "农学" {
		t.Fatalf("已开启的字段应出现：%+v", out)
	}
}

// 未知用户 → not_found。
func TestPublicProfile_NotFound(t *testing.T) {
	svc, _ := newPublicSvc(nil)
	if _, err := svc.PublicProfileOf(context.Background(), 999, false); err == nil {
		t.Fatal("未知用户应报错")
	}
}

// isFriend 由调用方传入。
func TestPublicProfile_IsFriendPassedThrough(t *testing.T) {
	svc, _ := newPublicSvc(map[int64]platform.Profile{
		1: {UserID: 1, Nickname: "张三"},
	})
	out, err := svc.PublicProfileOf(context.Background(), 1, true)
	if err != nil {
		t.Fatal(err)
	}
	if !out.IsFriend {
		t.Fatal("isFriend 应透传为 true")
	}
}

// 统计由注入的 provider 提供。
func TestPublicProfile_StatsInjected(t *testing.T) {
	svc, _ := newPublicSvc(map[int64]platform.Profile{
		1: {UserID: 1, Nickname: "张三"},
	})
	svc.BindStatsProvider(func(_ context.Context, id int64) (*user.PublicStats, error) {
		return &user.PublicStats{PostCount: 5, LikeCount: 42}, nil
	})
	out, err := svc.PublicProfileOf(context.Background(), 1, false)
	if err != nil {
		t.Fatal(err)
	}
	if out.Stats == nil || out.Stats.PostCount != 5 || out.Stats.LikeCount != 42 {
		t.Fatalf("统计应注入：%+v", out.Stats)
	}
}
