package chat

// 管理端群管理（2026-12-15）。
//
// 端点（挂在 adminGroup：ScopeAdmin 会话 + AdminOnly(RoleAdmin)）：
//   GET   /admin/groups                       群列表（可筛选 / 分页）
//   GET   /admin/groups/:id                  群详情
//   PATCH /admin/groups/:id/searchable      强制开关群搜索
//
// ## 与用户端群管理的边界
//
// 用户端的群管理（group_mgmt.go）要求调用者是群主/管理员，**在群里**；
// 这里的管理端操作不看群内身份，看的是管理台权限（装配层已保证）。
// 两套权限不能混：管理端接口不该因为「管理员恰好在群里」就放宽，
// 也不该因为「管理员不在群里」就拒绝。
//
// ## 只做「看 + 开关搜索」，不做解散/踢人
//
// 解散群、踢成员是群内治理的操作，已有用户端入口；管理端强行介入
// 属于「代群主治理」，影响面大且争议多（2026-12-15 明确不做）。

import (
	"context"
	"net/http"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"

	"nongyu-backend-plus/internal/apperr"
)

const (
	defaultAdminGroupLimit = 50
	maxAdminGroupLimit     = 200
)

// AdminGroupItem 是管理端群列表的一行。
type AdminGroupItem struct {
	GroupID     int64  `json:"groupId"`
	Title       string `json:"title"`
	OwnerID     int64  `json:"ownerId"`
	MemberCount int    `json:"memberCount"`
	// Searchable 是群是否可被用户搜索到。
	Searchable bool `json:"searchable"`
	// Dissolved 表示已解散（软删：数据仍保留，排障可见）。
	Dissolved bool `json:"dissolved"`
}

// AdminListGroups 返回管理端的群列表。
//
// q 为空表示看全部；非空按群名模糊或精确群 id 匹配。
// includeDissolved 默认 false（只看活跃群）；传 true 可看已解散的群。
func (s *Service) AdminListGroups(ctx context.Context, q string, limit int, includeDissolved bool) ([]AdminGroupItem, error) {
	q = strings.TrimSpace(q)
	if limit <= 0 {
		limit = defaultAdminGroupLimit
	}
	if limit > maxAdminGroupLimit {
		limit = maxAdminGroupLimit
	}
	hits, err := s.repo.AdminListGroups(ctx, q, limit, includeDissolved)
	if err != nil {
		return nil, err
	}
	out := make([]AdminGroupItem, 0, len(hits))
	for _, h := range hits {
		out = append(out, toAdminGroupItem(h))
	}
	return out, nil
}

// AdminGroupDetail 返回单个群的详情（管理端视角）。
func (s *Service) AdminGroupDetail(ctx context.Context, convID int64) (*AdminGroupItem, error) {
	if convID <= 0 {
		return nil, apperr.Errorf(apperr.CodeValidationFailed, "群 id 非法")
	}
	h, err := s.repo.AdminGroupDetail(ctx, convID)
	if err != nil {
		return nil, err
	}
	item := toAdminGroupItem(*h)
	return &item, nil
}

// AdminSetGroupSearchable 强制设置群是否可被搜索（管理端）。
//
// 与用户端的 SetGroupSearchable（要求群主/管理员）不同：这里的门槛
// 由装配层 adminGroup 保证，service 不再看群内身份。
//
// 目标不存在或不是群返回 CodeNotFound（不区分：管理端不该用 404/400
// 探测「这个 id 是单聊还是群」以外的东西——单聊设置搜索无意义，按不存在报）。
func (s *Service) AdminSetGroupSearchable(ctx context.Context, convID int64, searchable bool) error {
	if convID <= 0 {
		return apperr.Errorf(apperr.CodeValidationFailed, "群 id 非法")
	}
	// 先确认目标是群（单聊不参与群搜索，设置它没有意义，也不能误改）。
	conv, err := s.repo.GetConversation(ctx, convID)
	if err != nil {
		return err
	}
	if conv.Type != TypeGroup {
		return apperr.Errorf(apperr.CodeNotFound, "群不存在")
	}
	return s.repo.SetConversationSearchable(ctx, convID, searchable)
}

func toAdminGroupItem(h GroupSearchHit) AdminGroupItem {
	return AdminGroupItem{
		GroupID:     h.ID,
		Title:       h.Title,
		OwnerID:     h.OwnerID,
		MemberCount: h.MemberCount,
		Searchable:  h.Searchable,
		Dissolved:   h.Dissolved,
	}
}

// ========== HTTP ==========

// RegisterAdmin 把管理端群管理路由挂到 adminGroup。
func RegisterAdmin(r gin.IRouter, svc *Service) {
	r.GET("/admin/groups", adminListGroupsHandler(svc))
	r.GET("/admin/groups/:id", adminGetGroupHandler(svc))
	r.PATCH("/admin/groups/:id/searchable", adminSetGroupSearchableHandler(svc))
}

func adminListGroupsHandler(svc *Service) gin.HandlerFunc {
	return func(c *gin.Context) {
		limit := 0
		if raw := c.Query("limit"); raw != "" {
			v, err := strconv.Atoi(raw)
			if err != nil || v <= 0 {
				apperr.WriteGin(c, apperr.Errorf(apperr.CodeValidationFailed, "limit 不合法"))
				return
			}
			limit = v
		}
		includeDissolved := false
		if raw := c.Query("includeDissolved"); raw != "" {
			v, err := strconv.ParseBool(raw)
			if err != nil {
				apperr.WriteGin(c, apperr.Errorf(apperr.CodeValidationFailed, "includeDissolved 只支持 true/false"))
				return
			}
			includeDissolved = v
		}
		items, err := svc.AdminListGroups(c.Request.Context(), c.Query("q"), limit, includeDissolved)
		if err != nil {
			apperr.WriteGin(c, err)
			return
		}
		c.JSON(http.StatusOK, gin.H{"items": items})
	}
}

func adminGetGroupHandler(svc *Service) gin.HandlerFunc {
	return func(c *gin.Context) {
		id, err := parseAdminGroupID(c)
		if err != nil {
			apperr.WriteGin(c, err)
			return
		}
		item, err := svc.AdminGroupDetail(c.Request.Context(), id)
		if err != nil {
			apperr.WriteGin(c, err)
			return
		}
		c.JSON(http.StatusOK, item)
	}
}

type adminSetGroupSearchableRequest struct {
	Searchable *bool `json:"searchable"`
}

func adminSetGroupSearchableHandler(svc *Service) gin.HandlerFunc {
	return func(c *gin.Context) {
		id, err := parseAdminGroupID(c)
		if err != nil {
			apperr.WriteGin(c, err)
			return
		}
		var req adminSetGroupSearchableRequest
		if err := c.ShouldBindJSON(&req); err != nil || req.Searchable == nil {
			apperr.WriteGin(c, apperr.Errorf(apperr.CodeValidationFailed, "请求体需要 searchable（true/false）"))
			return
		}
		if err := svc.AdminSetGroupSearchable(c.Request.Context(), id, *req.Searchable); err != nil {
			apperr.WriteGin(c, err)
			return
		}
		c.JSON(http.StatusOK, gin.H{"searchable": *req.Searchable})
	}
}

func parseAdminGroupID(c *gin.Context) (int64, error) {
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil || id <= 0 {
		return 0, apperr.Errorf(apperr.CodeValidationFailed, "群 id 必须是正整数")
	}
	return id, nil
}
