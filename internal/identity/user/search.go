package user

// 用户搜索（2026-12-14）。
//
// 端点：
//   - GET /users/search?q=<关键字>&limit=20   搜用户（返回 {userId, nickname, avatarUrl, isFriend}）
//   - PUT /identity/me/searchable            设置「自己是否可被搜索」
//
// ## 排序规则
//
//   - q 是纯数字：**精确匹配 userId 的排第一**；其余按昵称模糊匹配
//   - q 不是纯数字：只按昵称模糊匹配
//
// 为什么精确匹配 userId 要排第一：用户拿到一个 id（比如别人发的「加我 570」），
// 搜 570 时希望第一眼看到的就是那个人，而不是一堆昵称里带 570 的结果。
//
// ## 已知边界
//
//   - 只返回 searchable=true 的用户（可在设置里关掉）
//   - 不是好友也能搜到——这是「加好友」的入口，搜不到就没法加

import (
	"context"
	"net/http"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"

	"nongyu-backend-plus/internal/apperr"
	"nongyu-backend-plus/internal/platform"
)

// UserSearchLimit 是搜索返回的条数上限。
const (
	defaultUserSearchLimit = 20
	maxUserSearchLimit     = 50
)

// UserSearchItem 是搜索结果的一行（对外形状）。
type UserSearchItem struct {
	UserID int64 `json:"userId"`
	// Nickname 已兜底（为空则「用户<id>」）。
	Nickname string `json:"nickname"`
	// AvatarURL 无头像时为空串（不省略字段，客户端按空串判断）。
	AvatarURL string `json:"avatarUrl"`
	// IsFriend 表示当前调用者与该用户是否已是好友。
	// 不是好友也能搜到——这是加好友的入口。
	IsFriend bool `json:"isFriend"`
}

// SearchUsers 搜索用户。
//
// isFriend 由调用方（装配层）注入：identity 域不知道谁是好友
// （那是 friend 域的事），所以这里收一个判定函数。
func (s *Service) SearchUsers(ctx context.Context, q string, limit int) ([]platform.UserSearchHit, error) {
	q = strings.TrimSpace(q)
	if q == "" {
		return nil, apperr.Errorf(apperr.CodeValidationFailed, "请输入搜索关键字")
	}
	if limit <= 0 {
		limit = defaultUserSearchLimit
	}
	if limit > maxUserSearchLimit {
		limit = maxUserSearchLimit
	}
	return s.profiles.SearchUsers(ctx, q, limit)
}

// SetSearchable 设置自己是否可被搜索。
func (s *Service) SetSearchable(ctx context.Context, userID int64, searchable bool) error {
	return s.profiles.SetSearchable(ctx, userID, searchable)
}

// SetAnonymousMode 设置「完全匿名（隐身）」模式。
// 开启时同步将 searchable 置 false；关闭后保持原 searchable 状态。
func (s *Service) SetAnonymousMode(ctx context.Context, userID int64, enabled bool) error {
	return s.profiles.SetAnonymousMode(ctx, userID, enabled)
}

// ========== HTTP ==========

// UserSearchResponse 是 GET /users/search 的响应。
type UserSearchResponse struct {
	Items []UserSearchItem `json:"items"`
}

// FriendChecker 判断两人是否已是好友。
//
// 由装配层注入（identity 域不 import friend 域）。
type FriendChecker func(ctx context.Context, a, b int64) (bool, error)

// RegisterSearch 把用户搜索、公开资料与「可被搜索/可公开」开关挂到普通路由。
//
// 两个端点都只需要有效会话（全局中间件已保证）；身份从 context 取，
// 只能改自己的 searchable / public_fields。
//
// gin 路由注意：/users/search 与 /users/:id/nongyu 在同一段上，
// 静态段 search 优先于参数段 :id —— 不会互相吞。
func RegisterSearch(r gin.IRouter, svc *Service, ctxUserID CtxUserIDOf, isFriend FriendChecker) {
	r.GET("/users/search", searchUsersHandler(svc, ctxUserID, isFriend))
	r.GET("/users/:id/nongyu", publicProfileHandler(svc, ctxUserID, isFriend))
	r.PUT("/identity/me/searchable", setSearchableHandler(svc, ctxUserID))
	r.PUT("/identity/me/anonymous-mode", setAnonymousModeHandler(svc, ctxUserID))
	r.PUT("/identity/me/public-fields", setPublicFieldsHandler(svc, ctxUserID))
}

// publicProfileHandler 是 GET /users/:id/nongyu：看别人的公开农屿资料。
//
// **需要登录**（走全局会话中间件）——因为 isFriend 要知道「当前调用者是谁」，
// 且本系统没有匿名访客的概念。
func publicProfileHandler(svc *Service, ctxUserID CtxUserIDOf, isFriend FriendChecker) gin.HandlerFunc {
	return func(c *gin.Context) {
		targetID, err := strconv.ParseInt(c.Param("id"), 10, 64)
		if err != nil || targetID <= 0 {
			apperr.WriteGin(c, apperr.Errorf(apperr.CodeValidationFailed, "用户 id 非法"))
			return
		}
		var meID int64
		var friend bool
		if id, ok := ctxUserID(c); ok {
			meID = id
			if isFriend != nil && meID != targetID {
				if f, ferr := isFriend(c.Request.Context(), meID, targetID); ferr == nil {
					friend = f
				}
			}
		}
		out, err := svc.PublicProfileForViewer(c.Request.Context(), targetID, meID, friend)
		if err != nil {
			apperr.WriteGin(c, err)
			return
		}
		c.JSON(http.StatusOK, out)
	}
}

type setPublicFieldsRequest struct {
	Fields []string `json:"fields"`
}

func setPublicFieldsHandler(svc *Service, ctxUserID CtxUserIDOf) gin.HandlerFunc {
	return func(c *gin.Context) {
		me, ok := ctxUserID(c)
		if !ok {
			apperr.WriteGin(c, apperr.Errorf(apperr.CodeUnauthorized, "请先登录"))
			return
		}
		var req setPublicFieldsRequest
		if err := c.ShouldBindJSON(&req); err != nil {
			apperr.WriteGin(c, apperr.Errorf(apperr.CodeValidationFailed, "请求体非法"))
			return
		}
		fields, err := svc.SetPublicFields(c.Request.Context(), me, req.Fields)
		if err != nil {
			apperr.WriteGin(c, err)
			return
		}
		c.JSON(http.StatusOK, gin.H{"fields": fields})
	}
}

func searchUsersHandler(svc *Service, ctxUserID CtxUserIDOf, isFriend FriendChecker) gin.HandlerFunc {
	return func(c *gin.Context) {
		me, ok := ctxUserID(c)
		if !ok {
			apperr.WriteGin(c, apperr.Errorf(apperr.CodeUnauthorized, "请先登录"))
			return
		}
		q := c.Query("q")
		limit, _ := strconv.Atoi(c.Query("limit"))

		hits, err := svc.SearchUsers(c.Request.Context(), q, limit)
		if err != nil {
			apperr.WriteGin(c, err)
			return
		}
		items := make([]UserSearchItem, 0, len(hits))
		for _, h := range hits {
			item := UserSearchItem{
				UserID:    h.UserID,
				Nickname:  h.Nickname,
				AvatarURL: h.AvatarURL,
			}
			if item.Nickname == "" {
				item.Nickname = DefaultNickname(h.UserID)
			}
			if isFriend != nil && h.UserID != me {
				if ok, err := isFriend(c.Request.Context(), me, h.UserID); err == nil {
					item.IsFriend = ok
				}
			}
			items = append(items, item)
		}
		c.JSON(http.StatusOK, UserSearchResponse{Items: items})
	}
}

type setSearchableRequest struct {
	Searchable bool `json:"searchable"`
}

func setSearchableHandler(svc *Service, ctxUserID CtxUserIDOf) gin.HandlerFunc {
	return func(c *gin.Context) {
		me, ok := ctxUserID(c)
		if !ok {
			apperr.WriteGin(c, apperr.Errorf(apperr.CodeUnauthorized, "请先登录"))
			return
		}
		var req setSearchableRequest
		if err := c.ShouldBindJSON(&req); err != nil {
			apperr.WriteGin(c, apperr.Errorf(apperr.CodeValidationFailed, "请求体非法"))
			return
		}
		if err := svc.SetSearchable(c.Request.Context(), me, req.Searchable); err != nil {
			apperr.WriteGin(c, err)
			return
		}
		c.JSON(http.StatusOK, gin.H{"searchable": req.Searchable})
	}
}

type setAnonymousModeRequest struct {
	Anonymous bool `json:"anonymous"`
}

func setAnonymousModeHandler(svc *Service, ctxUserID CtxUserIDOf) gin.HandlerFunc {
	return func(c *gin.Context) {
		me, ok := ctxUserID(c)
		if !ok {
			apperr.WriteGin(c, apperr.Errorf(apperr.CodeUnauthorized, "请先登录"))
			return
		}
		var req setAnonymousModeRequest
		if err := c.ShouldBindJSON(&req); err != nil {
			apperr.WriteGin(c, apperr.Errorf(apperr.CodeValidationFailed, "请求体非法"))
			return
		}
		if err := svc.SetAnonymousMode(c.Request.Context(), me, req.Anonymous); err != nil {
			apperr.WriteGin(c, err)
			return
		}
		searchable := false
		if !req.Anonymous {
			if p, err := svc.Profile(c.Request.Context(), me); err == nil {
				searchable = p.Searchable
			}
		}
		c.JSON(http.StatusOK, gin.H{
			"anonymous":  req.Anonymous,
			"searchable": searchable,
		})
	}
}
