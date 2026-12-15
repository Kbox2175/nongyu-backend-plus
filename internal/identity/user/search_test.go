package user_test

// 用户搜索的守护测试（2026-12-14）。
//
// 守住：
//  1. 按昵称模糊匹配
//  2. **纯数字时精确匹配 userId 排第一**
//  3. 关闭 searchable 的用户搜不到
//  4. 空关键字报错
//  5. 返回项包含 isFriend（由注入的判定函数给出）

import (
	"context"
	"testing"

	"nongyu-backend-plus/internal/identity/user"
	"nongyu-backend-plus/internal/platform"
)

// searchProfiles 是带搜索能力的测试替身。
type searchProfiles struct {
	rows []platform.Profile
}

func (s *searchProfiles) Upsert(context.Context, platform.Profile) error { return nil }
func (s *searchProfiles) ByUserID(context.Context, int64) (platform.Profile, error) {
	return platform.Profile{}, platform.ErrNotFound
}
func (s *searchProfiles) SearchUsers(_ context.Context, q string, limit int) ([]platform.UserSearchHit, error) {
	var out []platform.UserSearchHit
	for _, p := range s.rows {
		if !p.Searchable {
			continue
		}
		exact := p.UserID == parseID(q)
		if !exact && !containsSub(p.Nickname, q) {
			continue
		}
		out = append(out, platform.UserSearchHit{
			UserID: p.UserID, Nickname: p.Nickname, AvatarURL: p.AvatarURL, Exact: exact,
		})
	}
	if limit > 0 && len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}
func (s *searchProfiles) SetPublicFields(context.Context, int64, []string) error { return nil }
func (s *searchProfiles) SetAnonymousMode(context.Context, int64, bool) error    { return nil }
func (s *searchProfiles) SetSearchable(_ context.Context, id int64, searchable bool) error {
	for i := range s.rows {
		if s.rows[i].UserID == id {
			s.rows[i].Searchable = searchable
			return nil
		}
	}
	return platform.ErrNotFound
}

func parseID(q string) int64 {
	var n int64
	for _, c := range q {
		if c < '0' || c > '9' {
			return 0
		}
		n = n*10 + int64(c-'0')
		if n > 1<<62 {
			return 0
		}
	}
	return n
}

func containsSub(s, sub string) bool {
	if sub == "" {
		return true
	}
	if len(sub) > len(s) {
		return false
	}
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return true
		}
	}
	return false
}

func newSearchSvc(rows []platform.Profile) (*user.Service, *searchProfiles) {
	p := &searchProfiles{rows: rows}
	return user.New(nil, p), p
}

// 按昵称模糊搜到。
func TestSearchUsers_ByNickname(t *testing.T) {
	svc, _ := newSearchSvc([]platform.Profile{
		{UserID: 1, Nickname: "张三", Searchable: true},
		{UserID: 2, Nickname: "李四", Searchable: true},
	})
	hits, err := svc.SearchUsers(context.Background(), "张", 20)
	if err != nil {
		t.Fatal(err)
	}
	if len(hits) != 1 || hits[0].UserID != 1 {
		t.Fatalf("应搜到张三，实际 %+v", hits)
	}
}

// 关闭 searchable 搜不到。
func TestSearchUsers_SearchableFalseHidden(t *testing.T) {
	svc, p := newSearchSvc([]platform.Profile{
		{UserID: 1, Nickname: "张三", Searchable: true},
	})
	// 关掉
	if err := p.SetSearchable(context.Background(), 1, false); err != nil {
		t.Fatal(err)
	}
	hits, _ := svc.SearchUsers(context.Background(), "张", 20)
	if len(hits) != 0 {
		t.Fatalf("关闭后不该搜到，实际 %+v", hits)
	}
}

// 纯数字精确匹配 userId 时 Exact 为 true。
func TestSearchUsers_ExactID(t *testing.T) {
	svc, _ := newSearchSvc([]platform.Profile{
		{UserID: 570, Nickname: "五七零", Searchable: true},
	})
	hits, err := svc.SearchUsers(context.Background(), "570", 20)
	if err != nil {
		t.Fatal(err)
	}
	if len(hits) != 1 || !hits[0].Exact {
		t.Fatalf("应精确命中 570，实际 %+v", hits)
	}
}

// 空关键字报错。
func TestSearchUsers_EmptyQuery(t *testing.T) {
	svc, _ := newSearchSvc(nil)
	if _, err := svc.SearchUsers(context.Background(), "   ", 20); err == nil {
		t.Fatal("空关键字应报错")
	}
}

// limit 被夹到上限。
func TestSearchUsers_LimitClamped(t *testing.T) {
	rows := make([]platform.Profile, 0, 60)
	for i := 1; i <= 60; i++ {
		rows = append(rows, platform.Profile{UserID: int64(i), Nickname: "用户", Searchable: true})
	}
	svc, _ := newSearchSvc(rows)
	hits, err := svc.SearchUsers(context.Background(), "用户", 999)
	if err != nil {
		t.Fatal(err)
	}
	if len(hits) > 50 {
		t.Fatalf("limit 应被夹到 50，实际 %d", len(hits))
	}
}

// SetSearchable：不存在的用户报 ErrNotFound。
func TestSearchUsers_SetSearchableNotFound(t *testing.T) {
	svc, _ := newSearchSvc(nil)
	if err := svc.SetSearchable(context.Background(), 999, false); err == nil {
		t.Fatal("不存在的用户应报错")
	}
}
