package post_test

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"nongyu-backend-plus/internal/content/post"
	poststore "nongyu-backend-plus/internal/content/post/store"
	"nongyu-backend-plus/internal/platform"
)

type fakeActorProfiles struct {
	data map[int64]post.ActorProfile
}

func (f fakeActorProfiles) ActorProfiles(_ context.Context, userIDs []int64) (map[int64]post.ActorProfile, error) {
	out := make(map[int64]post.ActorProfile, len(userIDs))
	for _, id := range userIDs {
		if p, ok := f.data[id]; ok {
			out[id] = p
		}
	}
	return out, nil
}

type stepClock struct{ cur time.Time }

func (c *stepClock) Now() time.Time { return c.cur }

func TestReceivedSummaryAndInteractions_HTTPAndAnonymousRules(t *testing.T) {
	gin.SetMode(gin.TestMode)
	cst := time.FixedZone("CST", 8*3600)
	// 昨天 22:00 CST
	clk := &stepClock{cur: time.Date(2026, 12, 14, 22, 0, 0, 0, cst)}

	obj := platform.NewMemoryObjectStore()
	_, _ = obj.Put(context.Background(), "posts/cover1.jpg", bytes.NewReader([]byte("img")), 3, "image/jpeg")

	repo := poststore.NewPostMemoryRepo(clk.Now)
	svc := post.New(post.Options{
		Repo:        repo,
		Clock:       clk,
		ObjectStore: obj,
		ActorProfiles: fakeActorProfiles{
			data: map[int64]post.ActorProfile{
				200: {Nickname: "实名同学", AvatarURL: "https://cdn.example/u200.png"},
				300: {Nickname: "不想露名", AvatarURL: "https://cdn.example/u300.png"},
				400: {Nickname: "", AvatarURL: ""}, // 无头像无昵称：匿名仍分配服务端默认头像
			},
		},
	})

	// 路由共存验证（/posts/:id 与 /posts/me/... 不冲突）
	r := gin.New()
	var currentUID int64
	uidFn := func(*gin.Context) (int64, bool) {
		if currentUID <= 0 {
			return 0, false
		}
		return currentUID, true
	}
	post.RegisterPublic(r, svc, uidFn)
	post.RegisterSession(r, svc, uidFn)

	ctx := context.Background()
	// 作者 100 发 2 篇帖（第 1 篇带封面附件）
	p1 := &post.Post{
		Board:       post.BoardCourtyard,
		Title:       "帖子一",
		Body:        "内容一",
		Attachments: []string{"posts/cover1.jpg"},
		AuthorID:    100,
		PublishedAt: clk.Now(),
	}
	if err := repo.Create(ctx, p1); err != nil {
		t.Fatal(err)
	}
	p2 := &post.Post{
		Board:       post.BoardFeedback,
		Title:       "帖子二",
		Body:        "内容二",
		AuthorID:    100,
		PublishedAt: clk.Now(),
	}
	if err := repo.Create(ctx, p2); err != nil {
		t.Fatal(err)
	}

	// 昨天 22:00 CST：用户 200 实名点赞 p1；作者 100 自赞 p1（应排除）
	if err := svc.React(ctx, 200, string(post.TargetPost), p1.ID, string(post.ReactionLike), true); err != nil {
		t.Fatal(err)
	}
	if err := svc.React(ctx, 100, string(post.TargetPost), p1.ID, string(post.ReactionLike), true); err != nil {
		t.Fatal(err)
	}

	// 推进到今天 10:00 CST：
	// - 用户 200 实名收藏 p1
	// - 用户 300 匿名点赞 p1 + 匿名收藏 p2（通过 HTTP POST 带 {"anonymous":true}）
	// - 用户 400 匿名点赞 p2（无自设头像，应下发默认头像）
	clk.cur = time.Date(2026, 12, 15, 10, 0, 0, 0, cst)
	if err := svc.React(ctx, 200, string(post.TargetPost), p1.ID, string(post.ReactionFavorite), true); err != nil {
		t.Fatal(err)
	}
	clk.cur = clk.cur.Add(time.Minute)
	currentUID = 300
	doReq := func(method, path string, body string) *httptest.ResponseRecorder {
		var rd *bytes.Reader
		if body != "" {
			rd = bytes.NewReader([]byte(body))
		} else {
			rd = bytes.NewReader(nil)
		}
		req := httptest.NewRequest(method, path, rd)
		if body != "" {
			req.Header.Set("Content-Type", "application/json")
		}
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		return w
	}
	if w := doReq(http.MethodPost, "/posts/1/like", `{"anonymous":true}`); w.Code != http.StatusOK {
		t.Fatalf("匿名点赞失败: %d %s", w.Code, w.Body.String())
	}
	clk.cur = clk.cur.Add(time.Minute)
	if w := doReq(http.MethodPost, "/posts/2/favorite", `{"anonymous":true}`); w.Code != http.StatusOK {
		t.Fatalf("匿名收藏失败: %d %s", w.Code, w.Body.String())
	}
	clk.cur = clk.cur.Add(time.Minute)
	currentUID = 400
	if w := doReq(http.MethodPost, "/posts/2/like", `{"anonymous":true}`); w.Code != http.StatusOK {
		t.Fatalf("无头像匿名点赞失败: %d %s", w.Code, w.Body.String())
	}

	// 1. 未登录返回 401
	currentUID = 0
	if w := doReq(http.MethodGet, "/posts/me/received-summary", ""); w.Code != http.StatusUnauthorized {
		t.Fatalf("未登录期望 401，实际 %d", w.Code)
	}
	if w := doReq(http.MethodGet, "/posts/me/interactions", ""); w.Code != http.StatusUnauthorized {
		t.Fatalf("未登录期望 401，实际 %d", w.Code)
	}

	// 2. 作者 100 请求 GET /posts/me/received-summary
	currentUID = 100
	w := doReq(http.MethodGet, "/posts/me/received-summary", "")
	if w.Code != http.StatusOK {
		t.Fatalf("received-summary 期望 200，实际 %d: %s", w.Code, w.Body.String())
	}
	var sum struct {
		TodayLikes     int `json:"todayLikes"`
		TodayFavorites int `json:"todayFavorites"`
		TotalLikes     int `json:"totalLikes"`
		TotalFavorites int `json:"totalFavorites"`
		Watchers       []struct {
			Anonymous        bool   `json:"anonymous"`
			UserID           *int64 `json:"userId"`
			Nickname         string `json:"nickname"`
			AvatarURL        string `json:"avatarUrl"`
			InteractionCount int    `json:"interactionCount"`
		} `json:"watchers"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &sum); err != nil {
		t.Fatal(err)
	}
	// 今日：300赞 + 400赞 = 2；200藏 + 300藏 = 2
	// 累计：+昨天200赞 = 3赞；2藏（作者100自赞已排除）
	if sum.TodayLikes != 2 || sum.TodayFavorites != 2 || sum.TotalLikes != 3 || sum.TotalFavorites != 2 {
		t.Fatalf("汇总计数不符：%+v", sum)
	}
	if len(sum.Watchers) != 3 {
		t.Fatalf("期望 3 个 watcher，实际 %d: %+v", len(sum.Watchers), sum.Watchers)
	}
	// 校验匿名规则：anonymous=true 的条目 userId 必须为 nil、nickname="匿名用户"、avatarUrl 非空
	foundAnonWithCustomAvatar := false
	foundAnonWithDefaultAvatar := false
	foundReal := false
	for _, wa := range sum.Watchers {
		if wa.Anonymous {
			if wa.UserID != nil {
				t.Fatalf("匿名 watcher 不应返回 userId: %+v", wa)
			}
			if wa.Nickname != "匿名用户" {
				t.Fatalf("匿名 watcher 昵称应为 匿名用户，实际 %q", wa.Nickname)
			}
			if wa.AvatarURL == "https://cdn.example/u300.png" && wa.InteractionCount == 2 {
				foundAnonWithCustomAvatar = true
			}
			if strings.HasPrefix(wa.AvatarURL, "/identity/avatars/default/") && wa.InteractionCount == 1 {
				foundAnonWithDefaultAvatar = true
			}
		} else if wa.UserID != nil && *wa.UserID == 200 && wa.Nickname == "实名同学" && wa.InteractionCount == 2 {
			foundReal = true
		}
	}
	if !foundAnonWithCustomAvatar || !foundAnonWithDefaultAvatar || !foundReal {
		t.Fatalf("watcher 规则校验失败：%+v", sum.Watchers)
	}

	// 3. GET /posts/me/interactions?type=like&limit=2（验证筛选 + 游标翻页 + coverUrl + 匿名 JSON null）
	w1 := doReq(http.MethodGet, "/posts/me/interactions?type=like&limit=2", "")
	if w1.Code != http.StatusOK {
		t.Fatalf("interactions p1 失败: %d %s", w1.Code, w1.Body.String())
	}
	// 确认匿名条目 JSON 显式包含 "userId":null
	if !strings.Contains(w1.Body.String(), `"userId":null`) {
		t.Fatalf("匿名互动 JSON 应显式包含 \"userId\":null，实际 %s", w1.Body.String())
	}
	var p1Resp post.InteractionsListView
	if err := json.Unmarshal(w1.Body.Bytes(), &p1Resp); err != nil {
		t.Fatal(err)
	}
	if len(p1Resp.Items) != 2 || p1Resp.Next == "" {
		t.Fatalf("like 第 1 页期望 2 条且有 next，实际 len=%d next=%q", len(p1Resp.Items), p1Resp.Next)
	}
	if p1Resp.Items[1].Post.ID == p1.ID {
		want := "/posts/attachments/posts/cover1.jpg"
		if got := p1Resp.Items[1].Post.CoverURL; got != want {
			t.Fatalf("带附件帖子的 coverUrl 应为后端相对路径 %q，实际 %q", want, got)
		}
	}

	w2 := doReq(http.MethodGet, "/posts/me/interactions?type=like&limit=2&cursor="+p1Resp.Next, "")
	if w2.Code != http.StatusOK {
		t.Fatalf("interactions p2 失败: %d %s", w2.Code, w2.Body.String())
	}
	var p2Resp post.InteractionsListView
	if err := json.Unmarshal(w2.Body.Bytes(), &p2Resp); err != nil {
		t.Fatal(err)
	}
	if len(p2Resp.Items) != 1 || p2Resp.Next != "" {
		t.Fatalf("like 第 2 页期望 1 条且无 next，实际 len=%d next=%q", len(p2Resp.Items), p2Resp.Next)
	}
	if p2Resp.Items[0].Actor.UserID == nil || *p2Resp.Items[0].Actor.UserID != 200 {
		t.Fatalf("第 2 页最后一条应为昨天 200 的实名点赞: %+v", p2Resp.Items[0])
	}

	// 4. 非法 type 返回 400
	if wb := doReq(http.MethodGet, "/posts/me/interactions?type=invalid", ""); wb.Code != http.StatusBadRequest {
		t.Fatalf("非法 type 期望 400，实际 %d", wb.Code)
	}
}

// TestAnonymousModeUser_AutoAnonymousPostAndReactions 验证用户开启全局「完全匿名（隐身）」模式后：
// 1. 发帖即使不传 anonymous=true 也自动落成匿名帖；
// 2. 点赞/收藏即使不传 anonymous=true 也自动落成匿名互动（保留头像、userId=null）；
// 3. 其他用户按精准 ID 查该用户的公开作品列表返回空。
func TestAnonymousModeUser_AutoAnonymousPostAndReactions(t *testing.T) {
	now := time.Date(2026, 12, 15, 13, 0, 0, 0, time.FixedZone("CST", 8*3600))
	clk := &stepClock{cur: now}
	repo := poststore.NewPostMemoryRepo(clk.Now)
	svc := post.New(post.Options{
		Repo:  repo,
		Clock: clk,
		ActorProfiles: fakeActorProfiles{
			data: map[int64]post.ActorProfile{
				500: {Nickname: "隐身大佬", AvatarURL: "https://cdn.example/stealth500.png", AnonymousMode: true},
			},
		},
	})
	ctx := context.Background()

	// 1. 隐身用户 500 发帖（未显式传 Anonymous=true）→ 自动匿名
	pStealth, err := svc.Create(ctx, 500, post.CreateInput{
		Board: string(post.BoardCourtyard), Title: "隐身作品", Body: "正文",
	})
	if err != nil {
		t.Fatalf("Create 失败: %v", err)
	}
	if !pStealth.Anonymous {
		t.Fatal("开启匿名模式的用户发帖应自动标记为 Anonymous=true")
	}

	// 2. 精准 ID 查 500 的公开作品列表应返回空
	pubList, err := svc.ListPublicByAuthor(ctx, 500, "", post.PageCursor{}, 20)
	if err != nil || len(pubList.Items) != 0 {
		t.Fatalf("隐身用户的公开作品列表应为空，实际 %d err=%v", len(pubList.Items), err)
	}

	// 3. 隐身用户 500 点赞/收藏作者 100 的帖子（不传 anonymous 参数）→ 自动匿名且保留头像
	//    同时模拟历史有一条实名收藏 + 一条匿名点赞，开启隐身后应合并为 1 条 count=2 的匿名 watcher。
	pTarget := &post.Post{Board: post.BoardCourtyard, Title: "目标帖", Body: "正文", AuthorID: 100, PublishedAt: now}
	if err := repo.Create(ctx, pTarget); err != nil {
		t.Fatal(err)
	}
	// 直接插入一条历史实名收藏，再走 Service 点赞（自动匿名）
	if _, err := repo.AddReaction(ctx, &post.Reaction{TargetType: post.TargetPost, TargetID: pTarget.ID, Kind: post.ReactionFavorite, UserID: 500, Anonymous: false}); err != nil {
		t.Fatal(err)
	}
	if err := svc.React(ctx, 500, string(post.TargetPost), pTarget.ID, string(post.ReactionLike), true); err != nil {
		t.Fatal(err)
	}
	sum, err := svc.ReceivedSummary(ctx, 100)
	if err != nil || len(sum.Watchers) != 1 {
		t.Fatalf("隐身用户历史实名+匿名互动应合并为 1 个 watcher，实际 %+v err=%v", sum, err)
	}
	w := sum.Watchers[0]
	if !w.Anonymous || w.UserID != nil || w.Nickname != "匿名用户" || w.AvatarURL != "https://cdn.example/stealth500.png" || w.InteractionCount != 2 {
		t.Fatalf("隐身用户 watcher 合并结果不符，实际 %+v", w)
	}
}
