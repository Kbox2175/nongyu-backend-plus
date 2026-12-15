package post

import (
	"context"
	"fmt"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"nongyu-backend-plus/internal/apperr"
	"nongyu-backend-plus/internal/pagination"
)

const (
	// defaultMaxWatchers 是汇总接口返回关注者列表的上限。
	defaultMaxWatchers = 50
	// anonymousNickname 是匿名互动固定对外展示名。
	anonymousNickname = "匿名用户"
	// defaultAvatarCount 与 identity/user 的内置默认头像张数保持一致（1..4）。
	defaultAvatarCount = 4
)

var cstZone = time.FixedZone("CST", 8*3600)

// ActorProfile 是互动用户的最小展示资料（昵称 + 头像 + 隐身状态）。
// 由装配层注入，避免帖子域反向 import identity 域。
type ActorProfile struct {
	Nickname      string
	AvatarURL     string
	AnonymousMode bool
}

// ActorProfileReader 按 userID 批量读取昵称与头像（无 N+1）。
type ActorProfileReader interface {
	ActorProfiles(ctx context.Context, userIDs []int64) (map[int64]ActorProfile, error)
}

// ReceivedSummary 是仓储层返回的「我收到的点赞/收藏」聚合结果。
type ReceivedSummary struct {
	TodayLikes     int
	TodayFavorites int
	TotalLikes     int
	TotalFavorites int
	Watchers       []WatcherRow
}

// WatcherRow 是仓储层按 (UserID, Anonymous) 聚合的一条关注者记录。
type WatcherRow struct {
	UserID           int64
	Anonymous        bool
	InteractionCount int
	LastInteractedAt time.Time
}

// ReceivedInteractionRow 是仓储层返回的一条「他人对我帖子的点赞/收藏」明细行。
type ReceivedInteractionRow struct {
	ID              int64
	Kind            ReactionKind
	CreatedAt       time.Time
	Anonymous       bool
	ActorID         int64
	PostID          int64
	PostTitle       string
	PostBoard       Board
	PostAttachments []string
}

// InteractionCursor 是互动明细列表的游标，对应 (created_at DESC, id DESC)。
type InteractionCursor struct {
	CreatedAt time.Time
	ID        int64
}

// Zero 判断游标是否为零值（从最新开始）。
func (c InteractionCursor) Zero() bool { return c.ID == 0 && c.CreatedAt.IsZero() }

// ---------- 对外响应视图（camelCase，无 Result 信封） ----------

// ReceivedSummaryView 是 GET /posts/me/received-summary 的响应结构。
type ReceivedSummaryView struct {
	TodayLikes     int           `json:"todayLikes"`
	TodayFavorites int           `json:"todayFavorites"`
	TotalLikes     int           `json:"totalLikes"`
	TotalFavorites int           `json:"totalFavorites"`
	Watchers       []WatcherView `json:"watchers"`
}

// WatcherView 是关注者条目。
// 匿名时 Anonymous=true、UserID=nil（JSON 为 null）、Nickname="匿名用户"，但保留 AvatarURL。
type WatcherView struct {
	Anonymous        bool      `json:"anonymous"`
	UserID           *int64    `json:"userId"`
	Nickname         string    `json:"nickname"`
	AvatarURL        string    `json:"avatarUrl"`
	InteractionCount int       `json:"interactionCount"`
	LastInteractedAt time.Time `json:"lastInteractedAt"`
}

// InteractionsListView 是 GET /posts/me/interactions 的响应结构。
type InteractionsListView struct {
	Items []InteractionItemView `json:"items"`
	Next  string                `json:"next,omitempty"`
}

// InteractionItemView 是单条获赞/被收藏明细。
type InteractionItemView struct {
	ID        int64                `json:"id"`
	Type      string               `json:"type"`
	CreatedAt time.Time            `json:"createdAt"`
	Anonymous bool                 `json:"anonymous"`
	Actor     InteractionActorView `json:"actor"`
	Post      InteractionPostView  `json:"post"`
}

// InteractionActorView 是互动发起方视图。
// UserID 不带 omitempty：匿名时显式输出 null，前端据此禁止点击进入详情。
type InteractionActorView struct {
	UserID    *int64 `json:"userId"`
	Nickname  string `json:"nickname"`
	AvatarURL string `json:"avatarUrl"`
}

// InteractionPostView 是被互动作品摘要。
type InteractionPostView struct {
	ID       int64  `json:"id"`
	Title    string `json:"title"`
	Board    string `json:"board"`
	CoverURL string `json:"coverUrl"`
}

// ---------- Service 方法 ----------

// ReceivedSummary 查询当前用户今日/累计获赞与被收藏汇总及关注者列表。
func (s *Service) ReceivedSummary(ctx context.Context, authorID int64) (*ReceivedSummaryView, error) {
	if authorID <= 0 {
		return nil, apperr.Errorf(apperr.CodeUnauthorized, "缺少已认证身份")
	}
	nowCST := s.clock.Now().In(cstZone)
	todayStart := time.Date(nowCST.Year(), nowCST.Month(), nowCST.Day(), 0, 0, 0, 0, cstZone)

	sum, err := s.repo.ReceivedSummary(ctx, authorID, todayStart, defaultMaxWatchers)
	if err != nil {
		return nil, err
	}

	userIDs := make([]int64, 0, len(sum.Watchers))
	for _, w := range sum.Watchers {
		userIDs = append(userIDs, w.UserID)
	}
	profiles := s.lookupActorProfiles(ctx, userIDs)

	// 按 (UserID, effectiveAnon) 合并：当某用户历史上既有实名又有匿名互动，
	// 随后开启全局 AnonymousMode 后，两条都会转为匿名，合并避免列表出现重复「匿名用户」。
	type mergedKey struct {
		uid  int64
		anon bool
	}
	mergedMap := make(map[mergedKey]*WatcherView, len(sum.Watchers))
	for _, w := range sum.Watchers {
		prof := profiles[w.UserID]
		anon := w.Anonymous || prof.AnonymousMode
		mk := mergedKey{uid: w.UserID, anon: anon}
		if existing, ok := mergedMap[mk]; ok {
			existing.InteractionCount += w.InteractionCount
			if w.LastInteractedAt.UTC().After(existing.LastInteractedAt) {
				existing.LastInteractedAt = w.LastInteractedAt.UTC()
			}
			continue
		}
		actor := buildActorView(w.UserID, anon, prof)
		mergedMap[mk] = &WatcherView{
			Anonymous:        anon,
			UserID:           actor.UserID,
			Nickname:         actor.Nickname,
			AvatarURL:        actor.AvatarURL,
			InteractionCount: w.InteractionCount,
			LastInteractedAt: w.LastInteractedAt.UTC(),
		}
	}
	watchers := make([]WatcherView, 0, len(mergedMap))
	for _, v := range mergedMap {
		watchers = append(watchers, *v)
	}
	sort.Slice(watchers, func(i, j int) bool {
		if watchers[i].InteractionCount != watchers[j].InteractionCount {
			return watchers[i].InteractionCount > watchers[j].InteractionCount
		}
		return watchers[i].LastInteractedAt.After(watchers[j].LastInteractedAt)
	})
	return &ReceivedSummaryView{
		TodayLikes:     sum.TodayLikes,
		TodayFavorites: sum.TodayFavorites,
		TotalLikes:     sum.TotalLikes,
		TotalFavorites: sum.TotalFavorites,
		Watchers:       watchers,
	}, nil
}

// ListReceivedInteractions 分页查询当前用户作品收到的点赞/收藏明细。
func (s *Service) ListReceivedInteractions(ctx context.Context, authorID int64, filterType string, after InteractionCursor, limit int) (*InteractionsListView, error) {
	if authorID <= 0 {
		return nil, apperr.Errorf(apperr.CodeUnauthorized, "缺少已认证身份")
	}
	var kind ReactionKind
	switch strings.TrimSpace(filterType) {
	case "", "all":
		kind = ""
	case string(ReactionLike):
		kind = ReactionLike
	case string(ReactionFavorite):
		kind = ReactionFavorite
	default:
		return nil, apperr.Errorf(apperr.CodeValidationFailed, "type 参数非法，仅支持 like / favorite / all")
	}
	if limit <= 0 {
		limit = DefaultPageSize
	}
	if limit > MaxPageSize {
		limit = MaxPageSize
	}

	rows, err := s.repo.ListReceivedInteractions(ctx, authorID, kind, after, limit+1)
	if err != nil {
		return nil, err
	}
	var next string
	if len(rows) > limit {
		rows = rows[:limit]
		last := rows[len(rows)-1]
		next = pagination.Encode(pagination.Cursor{Time: last.CreatedAt, ID: last.ID})
	}

	userIDs := make([]int64, 0, len(rows))
	for _, r := range rows {
		userIDs = append(userIDs, r.ActorID)
	}
	profiles := s.lookupActorProfiles(ctx, userIDs)

	// 同帖在多条明细里复用预签名 URL，减少对象存储签发开销。
	coverCache := make(map[int64]string, len(rows))
	items := make([]InteractionItemView, 0, len(rows))
	for _, r := range rows {
		cover, cached := coverCache[r.PostID]
		if !cached {
			if len(r.PostAttachments) > 0 && s.store != nil {
				if u, perr := s.store.PresignGet(ctx, r.PostAttachments[0], s.presignTTL); perr == nil {
					cover = u
				}
			}
			coverCache[r.PostID] = cover
		}
		prof := profiles[r.ActorID]
		anon := r.Anonymous || prof.AnonymousMode
		items = append(items, InteractionItemView{
			ID:        r.ID,
			Type:      string(r.Kind),
			CreatedAt: r.CreatedAt.UTC(),
			Anonymous: anon,
			Actor:     buildActorView(r.ActorID, anon, prof),
			Post: InteractionPostView{
				ID:       r.PostID,
				Title:    r.PostTitle,
				Board:    string(r.PostBoard),
				CoverURL: cover,
			},
		})
	}
	return &InteractionsListView{
		Items: items,
		Next:  next,
	}, nil
}

// isAnonymousUser 判断某用户当前是否开启了全局「完全匿名（隐身）」模式。
func (s *Service) isAnonymousUser(ctx context.Context, userID int64) bool {
	if userID <= 0 || s.actorProfiles == nil {
		return false
	}
	m := s.lookupActorProfiles(ctx, []int64{userID})
	return m[userID].AnonymousMode
}

// lookupActorProfiles 批量解析用户展示信息（旁路降级：查询失败不阻塞主流程）。
func (s *Service) lookupActorProfiles(ctx context.Context, userIDs []int64) map[int64]ActorProfile {
	if s.actorProfiles == nil || len(userIDs) == 0 {
		return nil
	}
	seen := make(map[int64]struct{}, len(userIDs))
	uniq := make([]int64, 0, len(userIDs))
	for _, id := range userIDs {
		if id <= 0 {
			continue
		}
		if _, ok := seen[id]; ok {
			continue
		}
		seen[id] = struct{}{}
		uniq = append(uniq, id)
	}
	if len(uniq) == 0 {
		return nil
	}
	m, err := s.actorProfiles.ActorProfiles(ctx, uniq)
	if err != nil {
		if s.logger != nil {
			s.logger.Warn("批量查询互动用户资料失败（降级为占位信息）", "err", err)
		}
		return nil
	}
	return m
}

func buildActorView(userID int64, anonymous bool, prof ActorProfile) InteractionActorView {
	avatar := strings.TrimSpace(prof.AvatarURL)
	if avatar == "" {
		avatar = defaultAvatarURL(userID)
	}
	if anonymous {
		return InteractionActorView{
			UserID:    nil,
			Nickname:  anonymousNickname,
			AvatarURL: avatar,
		}
	}
	uid := userID
	nick := strings.TrimSpace(prof.Nickname)
	if nick == "" {
		nick = fmt.Sprintf("用户%d", userID)
	}
	return InteractionActorView{
		UserID:    &uid,
		Nickname:  nick,
		AvatarURL: avatar,
	}
}

func defaultAvatarURL(userID int64) string {
	idx := int(userID%defaultAvatarCount) + 1
	if idx < 1 || idx > defaultAvatarCount {
		idx = 1
	}
	return fmt.Sprintf("/identity/avatars/default/%d.png", idx)
}

// ---------- HTTP handlers ----------

func receivedSummaryHandler(svc *Service, userIDOf UserIDFunc) gin.HandlerFunc {
	return func(c *gin.Context) {
		apperr.WithUser(c, userIDOf, func(uid int64) {
			res, err := svc.ReceivedSummary(c.Request.Context(), uid)
			if err != nil {
				apperr.WriteGin(c, err)
				return
			}
			c.JSON(http.StatusOK, res)
		})
	}
}

func receivedInteractionsHandler(svc *Service, userIDOf UserIDFunc) gin.HandlerFunc {
	return func(c *gin.Context) {
		apperr.WithUser(c, userIDOf, func(uid int64) {
			var after InteractionCursor
			if raw := c.Query("cursor"); raw != "" {
				cur, ok := pagination.Decode(raw)
				if !ok {
					apperr.WriteGin(c, apperr.Errorf(apperr.CodeInvalidCursor, "游标无法解析"))
					return
				}
				after = InteractionCursor{CreatedAt: cur.Time, ID: cur.ID}
			}
			limit, err := parseLimit(c.Query("limit"))
			if err != nil {
				apperr.WriteGin(c, err)
				return
			}
			res, err := svc.ListReceivedInteractions(c.Request.Context(), uid, c.Query("type"), after, limit)
			if err != nil {
				apperr.WriteGin(c, err)
				return
			}
			c.JSON(http.StatusOK, res)
		})
	}
}
