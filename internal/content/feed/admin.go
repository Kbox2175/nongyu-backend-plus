package feed

// 管理端内容管理（列表 / 下架 / 恢复）。
//
// ## 与 /admin/feed/review 的分工
//
// review 负责「核对抽样」：随机抽 + 冲突优先，让管理员看最值得看的几条。
// 本文件负责「全量管理」：看到所有内容（含已删、含已过期），
// 能按来源 / 核对状态 / 关键词筛，能下架一条误入流的，也能恢复误删的。
//
// 两者都必须在管理端鉴权下（adminGroup）——内容含联系方式明文，
// 且写操作能改全局可见内容，普通会话绝不能触达。

import (
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
)

// AdminItemView 是管理端列表里的一条内容。
//
// 比面向用户的 itemView 多出溯源 / 核对 / 删除状态字段——
// 这些是管理端判断「这条可不可信、该不该下架」的依据。
type AdminItemView struct {
	ID         int64  `json:"id"`
	SourceType string `json:"sourceType"`
	SourceID   int64  `json:"sourceId"`
	Title      string `json:"title"`
	Summary    string `json:"summary,omitempty"`
	CoverURL   string `json:"coverUrl,omitempty"`

	FeedAt            string `json:"feedAt"`
	Pinned            bool   `json:"pinned"`
	ExpiresAt         string `json:"expiresAt,omitempty"`
	SignupStartAt     string `json:"signupStartAt,omitempty"`
	SignupEndAt       string `json:"signupEndAt,omitempty"`
	Sponsored         bool   `json:"sponsored,omitempty"`
	FirstSubmittedBy  int64  `json:"firstSubmittedBy,omitempty"`
	FirstSubmittedVia string `json:"firstSubmittedVia,omitempty"`
	ConflictCount     int    `json:"conflictCount"`
	ReviewStatus      string `json:"reviewStatus,omitempty"`
	ReviewedBy        int64  `json:"reviewedBy,omitempty"`
	ReviewedAt        string `json:"reviewedAt,omitempty"`
	DeletedAt         string `json:"deletedAt,omitempty"`

	ClickCount    int `json:"clickCount"`
	LikeCount     int `json:"likeCount"`
	FavoriteCount int `json:"favoriteCount"`
	ReplyCount    int `json:"replyCount"`

	Payload any `json:"payload,omitempty"`
}

// AdminListResponse 是管理端列表的响应。
type AdminListResponse struct {
	Items   []AdminItemView `json:"items"`
	Next    int64           `json:"nextAfterId,omitempty"`
	HasMore bool            `json:"hasMore"`
}

// adminItemViewOf 把内部 Item 翻成管理端视图。
func adminItemViewOf(it *Item) AdminItemView {
	v := AdminItemView{
		ID:                it.ID,
		SourceType:        string(it.SourceType),
		SourceID:          it.SourceID,
		Title:             it.Title,
		Summary:           it.Summary,
		CoverURL:          it.CoverURL,
		FeedAt:            it.FeedAt.UTC().Format(time.RFC3339),
		Pinned:            it.Pinned,
		Sponsored:         it.Sponsored,
		FirstSubmittedBy:  it.FirstSubmittedBy,
		FirstSubmittedVia: it.FirstSubmittedVia,
		ConflictCount:     it.ConflictCount,
		ReviewStatus:      it.ReviewStatus,
		ReviewedBy:        it.ReviewedBy,
		ClickCount:        it.ClickCount,
		LikeCount:         it.LikeCount,
		FavoriteCount:     it.FavoriteCount,
		ReplyCount:        it.ReplyCount,
	}
	if it.ExpiresAt != nil {
		v.ExpiresAt = it.ExpiresAt.UTC().Format(time.RFC3339)
	}
	if it.SignupStartAt != nil {
		v.SignupStartAt = it.SignupStartAt.UTC().Format(time.RFC3339)
	}
	if it.SignupEndAt != nil {
		v.SignupEndAt = it.SignupEndAt.UTC().Format(time.RFC3339)
	}
	if it.ReviewedAt != nil {
		v.ReviewedAt = it.ReviewedAt.UTC().Format(time.RFC3339)
	}
	if !it.DeletedAt.IsZero() {
		v.DeletedAt = it.DeletedAt.UTC().Format(time.RFC3339)
	}
	if len(it.Payload) > 0 {
		var raw any
		if json.Unmarshal(it.Payload, &raw) == nil {
			v.Payload = raw
		}
	}
	return v
}

// RegisterAdmin 挂载管理端内容管理端点。
//
// 调用方负责把它挂到已套 ScopeAdmin 的 adminGroup 上。
func RegisterAdmin(r gin.IRouter, svc *Service) {
	r.GET("/admin/feed/items", adminListItemsHandler(svc))
	r.DELETE("/admin/feed/items/:id", adminDeleteItemHandler(svc))
	r.POST("/admin/feed/items/:id/restore", adminRestoreItemHandler(svc))
}

// adminListItemsHandler 管理端列表（含已删、含已过期）。
func adminListItemsHandler(svc *Service) gin.HandlerFunc {
	return func(c *gin.Context) {
		var q AdminQuery

		if raw := strings.TrimSpace(c.Query("source")); raw != "" {
			st := SourceType(raw)
			if _, ok := ParseSource(raw); !ok {
				c.JSON(http.StatusBadRequest, errorResponse{
					Code: codeInvalidSource, Message: "未知的来源类型",
				})
				return
			}
			q.Source = st
		}
		if raw := strings.TrimSpace(c.Query("reviewStatus")); raw != "" {
			switch raw {
			case ReviewPending, ReviewVerified, ReviewSuspicious:
				q.ReviewStatus = raw
			default:
				c.JSON(http.StatusBadRequest, errorResponse{
					Code:    codeInvalidParams,
					Message: "reviewStatus 只能是 pending/verified/suspicious",
				})
				return
			}
		}
		if raw := strings.TrimSpace(c.Query("keyword")); raw != "" {
			q.Keyword = raw
		}
		if raw := strings.TrimSpace(c.Query("includeDeleted")); raw != "" {
			b, err := strconv.ParseBool(raw)
			if err != nil {
				c.JSON(http.StatusBadRequest, errorResponse{
					Code: codeInvalidParams, Message: "includeDeleted 只能是 true 或 false",
				})
				return
			}
			q.IncludeDeleted = b
		}
		if raw := strings.TrimSpace(c.Query("onlyDeleted")); raw != "" {
			b, err := strconv.ParseBool(raw)
			if err != nil {
				c.JSON(http.StatusBadRequest, errorResponse{
					Code: codeInvalidParams, Message: "onlyDeleted 只能是 true 或 false",
				})
				return
			}
			q.OnlyDeleted = b
		}
		if raw := strings.TrimSpace(c.Query("from")); raw != "" {
			t, err := time.Parse(time.RFC3339, raw)
			if err != nil {
				c.JSON(http.StatusBadRequest, errorResponse{
					Code: codeInvalidParams, Message: "from 需 RFC3339",
				})
				return
			}
			q.From = t
		}
		if raw := strings.TrimSpace(c.Query("to")); raw != "" {
			t, err := time.Parse(time.RFC3339, raw)
			if err != nil {
				c.JSON(http.StatusBadRequest, errorResponse{
					Code: codeInvalidParams, Message: "to 需 RFC3339",
				})
				return
			}
			q.To = t
		}
		if !q.From.IsZero() && !q.To.IsZero() && q.From.After(q.To) {
			c.JSON(http.StatusBadRequest, errorResponse{
				Code: codeInvalidParams, Message: "from 不能晚于 to",
			})
			return
		}

		afterID := int64(0)
		if raw := strings.TrimSpace(c.Query("afterId")); raw != "" {
			n, err := strconv.ParseInt(raw, 10, 64)
			if err != nil || n < 0 {
				c.JSON(http.StatusBadRequest, errorResponse{
					Code: codeInvalidParams, Message: "afterId 需为非负整数",
				})
				return
			}
			afterID = n
		}

		limit := 50
		if raw := strings.TrimSpace(c.Query("limit")); raw != "" {
			n, err := strconv.Atoi(raw)
			if err != nil || n <= 0 {
				c.JSON(http.StatusBadRequest, errorResponse{
					Code: codeInvalidParams, Message: "limit 需为正整数",
				})
				return
			}
			if n > AdminMaxLimit {
				n = AdminMaxLimit
			}
			limit = n
		}

		items, hasMore, err := svc.AdminList(c.Request.Context(), q, afterID, limit)
		if err != nil {
			c.JSON(http.StatusInternalServerError, errorResponse{
				Code: codeInternal, Message: "查询内容列表失败",
			})
			return
		}

		out := make([]AdminItemView, 0, len(items))
		for _, it := range items {
			out = append(out, adminItemViewOf(it))
		}
		resp := AdminListResponse{Items: out, HasMore: hasMore}
		if hasMore && len(items) > 0 {
			resp.Next = items[len(items)-1].ID
		}
		c.JSON(http.StatusOK, resp)
	}
}

// adminDeleteItemHandler 管理端软删一条内容。
func adminDeleteItemHandler(svc *Service) gin.HandlerFunc {
	return func(c *gin.Context) {
		id, err := strconv.ParseInt(c.Param("id"), 10, 64)
		if err != nil || id <= 0 {
			c.JSON(http.StatusBadRequest, errorResponse{
				Code: codeInvalidParams, Message: "id 不是正整数",
			})
			return
		}
		if err := svc.AdminDelete(c.Request.Context(), id); err != nil {
			if errors.Is(err, ErrNotFound) {
				c.JSON(http.StatusNotFound, errorResponse{
					Code: codeNotFound, Message: "内容不存在",
				})
				return
			}
			c.JSON(http.StatusInternalServerError, errorResponse{
				Code: codeInternal, Message: "删除内容失败",
			})
			return
		}
		c.JSON(http.StatusOK, gin.H{"id": id, "status": "deleted"})
	}
}

// adminRestoreItemHandler 管理端撤销软删。
func adminRestoreItemHandler(svc *Service) gin.HandlerFunc {
	return func(c *gin.Context) {
		id, err := strconv.ParseInt(c.Param("id"), 10, 64)
		if err != nil || id <= 0 {
			c.JSON(http.StatusBadRequest, errorResponse{
				Code: codeInvalidParams, Message: "id 不是正整数",
			})
			return
		}
		if err := svc.AdminRestore(c.Request.Context(), id); err != nil {
			if errors.Is(err, ErrNotFound) {
				c.JSON(http.StatusNotFound, errorResponse{
					Code: codeNotFound, Message: "内容不存在",
				})
				return
			}
			c.JSON(http.StatusInternalServerError, errorResponse{
				Code: codeInternal, Message: "恢复内容失败",
			})
			return
		}
		c.JSON(http.StatusOK, gin.H{"id": id, "status": "restored"})
	}
}
