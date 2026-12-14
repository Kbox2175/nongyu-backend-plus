package chat

// 群搜索（2026-12-14）。
//
// 端点：
//   - GET /chat/groups/search?q=<关键字>&limit=20   搜群
//   - PUT /chat/conversations/:id/searchable        设置群是否可被搜索
//
// ## 与用户搜索对齐
//
// 排序规则相同：q 是纯数字时**精确匹配群 id 的排第一**，其余按群名模糊。
// 用户搜的「id」是 userId，群搜的是 conversation id —— 两者可能撞号
// （用户 570 与群 570 同时存在），所以搜索结果必须带 type 区分。
//
// ## 已解散的群不出现
//
// 搜到一个解散的群没有意义（加不进去），且解散群是用户主动终结的东西。

import (
	"context"
	"net/http"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"

	"nongyu-backend-plus/internal/apperr"
)

const (
	defaultGroupSearchLimit = 20
	maxGroupSearchLimit     = 50
)

// GroupSearchItem 是群搜索结果的一行（对外形状）。
type GroupSearchItem struct {
	GroupID int64  `json:"groupId"`
	Title   string `json:"title"`
	// MemberCount 是当前成员数。
	MemberCount int `json:"memberCount"`
	// IsMember 表示调用者是否已是该群成员。
	IsMember bool `json:"isMember"`
}

// SearchGroups 搜索群。
func (s *Service) SearchGroups(ctx context.Context, q string, limit int) ([]GroupSearchHit, error) {
	q = strings.TrimSpace(q)
	if q == "" {
		return nil, apperr.Errorf(apperr.CodeValidationFailed, "请输入搜索关键字")
	}
	if limit <= 0 {
		limit = defaultGroupSearchLimit
	}
	if limit > maxGroupSearchLimit {
		limit = maxGroupSearchLimit
	}
	return s.repo.SearchGroups(ctx, q, limit)
}

// SetGroupSearchable 设置群是否可被搜索。
//
// 权限：只有群主/管理员能改（与改群名/公告同口径）。
func (s *Service) SetGroupSearchable(ctx context.Context, me, convID int64, searchable bool) error {
	conv, members, err := s.access(ctx, me, convID)
	if err != nil {
		return err
	}
	if conv.Type != TypeGroup {
		return apperr.Errorf(apperr.CodeValidationFailed, "只有群聊可以设置可搜索")
	}
	if !canManage(members, me) {
		return apperr.Errorf(apperr.CodeForbidden, "只有群主或管理员可以修改群搜索设置")
	}
	return s.repo.SetConversationSearchable(ctx, convID, searchable)
}

// ========== HTTP ==========

// GroupSearchResponse 是 GET /chat/groups/search 的响应。
type GroupSearchResponse struct {
	Items []GroupSearchItem `json:"items"`
}

// RegisterSearch 把群搜索与「可被搜索」开关挂到路由。
func RegisterSearch(r gin.IRouter, svc *Service, userIDOf UserIDFunc) {
	if userIDOf == nil {
		userIDOf = func(*gin.Context) (int64, bool) { return 0, false }
	}
	r.GET("/chat/groups/search", searchGroupsHandler(svc, userIDOf))
	r.PUT("/chat/conversations/:id/searchable", setGroupSearchableHandler(svc, userIDOf))
}

func searchGroupsHandler(svc *Service, userIDOf UserIDFunc) gin.HandlerFunc {
	return func(c *gin.Context) {
		me, ok := requireUser(c, userIDOf)
		if !ok {
			return
		}
		q := c.Query("q")
		limit, _ := strconv.Atoi(c.Query("limit"))

		hits, err := svc.SearchGroups(c.Request.Context(), q, limit)
		if err != nil {
			apperr.WriteGin(c, err)
			return
		}
		items := make([]GroupSearchItem, 0, len(hits))
		for _, h := range hits {
			items = append(items, GroupSearchItem{
				GroupID: h.ID, Title: h.Title, MemberCount: h.MemberCount,
				IsMember: svc.isMember(c.Request.Context(), h.ID, me),
			})
		}
		c.JSON(http.StatusOK, GroupSearchResponse{Items: items})
	}
}

type setGroupSearchableRequest struct {
	Searchable bool `json:"searchable"`
}

func setGroupSearchableHandler(svc *Service, userIDOf UserIDFunc) gin.HandlerFunc {
	return func(c *gin.Context) {
		me, ok := requireUser(c, userIDOf)
		if !ok {
			return
		}
		convID, err := parsePositiveID(c.Param("id"))
		if err != nil {
			apperr.WriteGin(c, err)
			return
		}
		var req setGroupSearchableRequest
		if err := c.ShouldBindJSON(&req); err != nil {
			apperr.WriteGin(c, apperr.Errorf(apperr.CodeValidationFailed, "请求体非法"))
			return
		}
		if err := svc.SetGroupSearchable(c.Request.Context(), me, convID, req.Searchable); err != nil {
			apperr.WriteGin(c, err)
			return
		}
		c.JSON(http.StatusOK, gin.H{"searchable": req.Searchable})
	}
}

// isMember 判断某用户是否在某会话里（读成员列表）。
//
// 失败时返回 false：成员判断出错不该让整个搜索失败。
func (s *Service) isMember(ctx context.Context, convID, userID int64) bool {
	members, err := s.repo.ListMembers(ctx, convID)
	if err != nil {
		return false
	}
	for _, m := range members {
		if m.UserID == userID {
			return true
		}
	}
	return false
}
