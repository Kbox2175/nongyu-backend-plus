package user_test

// 管理端查看用户隐私开关（2026-12-15）的守护测试。
//
// 守住：
//  1. 用户列表每行带 searchable / anonymousMode
//  2. 列表筛选 searchable / anonymousMode
//  3. 用户详情里有 searchable / anonymousMode / publicFields（基础档就有，不必超管）
//  4. publicFields 是拷贝：改返回值不影响仓储内数据

import (
	"context"
	"testing"

	"nongyu-backend-plus/internal/identity/user"
	"nongyu-backend-plus/internal/platform"
)

// fakeAdminRepo 实现 platform.UserAdminRepo。
type fakeAdminRepo struct {
	rows []platform.UserListItem
	// lastFilter 记录最近一次筛选条件，供断言。
	lastFilter platform.UserListFilter
}

func (f *fakeAdminRepo) ListUsers(_ context.Context, filter platform.UserListFilter) ([]platform.UserListItem, error) {
	f.lastFilter = filter
	return f.rows, nil
}

// fakePrivacyProfiles 实现 platform.ProfileRepo（只用到 ByUserID）。
type fakePrivacyProfiles struct {
	byID map[int64]platform.Profile
}

func (f *fakePrivacyProfiles) Upsert(context.Context, platform.Profile) error { return nil }
func (f *fakePrivacyProfiles) ByUserID(_ context.Context, id int64) (platform.Profile, error) {
	if p, ok := f.byID[id]; ok {
		return p, nil
	}
	return platform.Profile{}, platform.ErrNotFound
}
func (f *fakePrivacyProfiles) SearchUsers(context.Context, string, int) ([]platform.UserSearchHit, error) {
	return nil, nil
}
func (f *fakePrivacyProfiles) SetSearchable(context.Context, int64, bool) error       { return nil }
func (f *fakePrivacyProfiles) SetPublicFields(context.Context, int64, []string) error { return nil }
func (f *fakePrivacyProfiles) SetAnonymousMode(context.Context, int64, bool) error    { return nil }

// 列表每行带隐私字段。
func TestAdminList_ShowsPrivacyFlags(t *testing.T) {
	admin := &fakeAdminRepo{rows: []platform.UserListItem{
		{User: platform.User{ID: 1, StudentNo: "100000001", Role: platform.RoleUser, Status: platform.UserActive},
			Searchable: true, AnonymousMode: false},
		{User: platform.User{ID: 2, StudentNo: "100000002", Role: platform.RoleUser, Status: platform.UserActive},
			Searchable: false, AnonymousMode: true},
	}}
	svc := user.NewUserAdminService(&fakeUsers{}, admin, nil)

	res, err := svc.List(context.Background(), user.ListQuery{})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Items) != 2 {
		t.Fatalf("应返回 2 行，实际 %d", len(res.Items))
	}
	if !res.Items[0].Searchable || res.Items[0].AnonymousMode {
		t.Fatalf("第一行隐私字段不对：%+v", res.Items[0])
	}
	if res.Items[1].Searchable || !res.Items[1].AnonymousMode {
		t.Fatalf("第二行隐私字段不对：%+v", res.Items[1])
	}
}

// 列表筛选透传给仓储。
func TestAdminList_PrivacyFiltersPassThrough(t *testing.T) {
	admin := &fakeAdminRepo{}
	svc := user.NewUserAdminService(&fakeUsers{}, admin, nil)

	f := false
	tr := true
	if _, err := svc.List(context.Background(), user.ListQuery{
		Searchable: &f, AnonymousMode: &tr,
	}); err != nil {
		t.Fatal(err)
	}
	if admin.lastFilter.Searchable == nil || *admin.lastFilter.Searchable != false {
		t.Fatalf("searchable 筛选应透传 false，实际 %v", admin.lastFilter.Searchable)
	}
	if admin.lastFilter.AnonymousMode == nil || *admin.lastFilter.AnonymousMode != true {
		t.Fatalf("anonymousMode 筛选应透传 true，实际 %v", admin.lastFilter.AnonymousMode)
	}
}

// 列表不传筛选时，filter 的隐私字段应为 nil（不筛）。
func TestAdminList_PrivacyFiltersNilByDefault(t *testing.T) {
	admin := &fakeAdminRepo{}
	svc := user.NewUserAdminService(&fakeUsers{}, admin, nil)

	if _, err := svc.List(context.Background(), user.ListQuery{}); err != nil {
		t.Fatal(err)
	}
	if admin.lastFilter.Searchable != nil || admin.lastFilter.AnonymousMode != nil {
		t.Fatal("不传筛选时不该给仓储塞条件")
	}
}

// 新用户隐私字段：详情（基础档）里有 searchable / anonymousMode / publicFields。
func TestAdminProfile_ShowsPrivacyFields(t *testing.T) {
	profiles := &fakePrivacyProfiles{byID: map[int64]platform.Profile{
		3: {UserID: 3, Name: "张三", Searchable: false, AnonymousMode: true,
			PublicFields: []string{"college", "major"}},
	}}
	svc := user.NewUserAdminService(&fakeUsers{}, nil, profiles)

	u := platform.User{ID: 3, StudentNo: "100000003", Role: platform.RoleUser, Status: platform.UserActive}
	// role=1（普通管理员）就能看到隐私字段，不必超管。
	pv, err := svc.ProfileOf(context.Background(), 2, platform.RoleAdmin, u)
	if err != nil {
		t.Fatal(err)
	}
	if pv.Searchable {
		t.Fatal("searchable 应为 false")
	}
	if !pv.AnonymousMode {
		t.Fatal("anonymousMode 应为 true")
	}
	if len(pv.PublicFields) != 2 || pv.PublicFields[0] != "college" || pv.PublicFields[1] != "major" {
		t.Fatalf("publicFields 不对：%v", pv.PublicFields)
	}
}

// publicFields 是拷贝：调用方改返回值不影响仓储。
func TestAdminProfile_PublicFieldsCopied(t *testing.T) {
	original := []string{"college"}
	profiles := &fakePrivacyProfiles{byID: map[int64]platform.Profile{
		3: {UserID: 3, PublicFields: original},
	}}
	svc := user.NewUserAdminService(&fakeUsers{}, nil, profiles)

	u := platform.User{ID: 3, StudentNo: "100000003", Role: platform.RoleUser, Status: platform.UserActive}
	pv, err := svc.ProfileOf(context.Background(), 2, platform.RoleAdmin, u)
	if err != nil {
		t.Fatal(err)
	}
	pv.PublicFields[0] = "hacked"
	if original[0] != "college" {
		t.Fatal("修改返回的切片不该影响仓储内数据")
	}
}
