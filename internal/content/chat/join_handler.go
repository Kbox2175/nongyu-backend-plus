package chat

// 扫码加群与入群申请的 HTTP 端点。

import (
	"net/http"

	"github.com/gin-gonic/gin"

	"nongyu-backend-plus/internal/apperr"
)

// RegisterJoin 挂载加群与入群申请端点。
//
// 全部挂在会话路由上：加群必须知道「谁要加」，审批必须知道「谁在批」。
func RegisterJoin(r gin.IRouter, svc *Service, userIDOf UserIDFunc) {
	if userIDOf == nil {
		userIDOf = func(*gin.Context) (int64, bool) { return 0, false }
	}
	r.POST("/chat/conversations/:id/join", joinByIDHandler(svc, userIDOf))
	// 群二维码签发：群主可刷新，普通成员只能看当前码。
	r.GET("/chat/conversations/:id/qr", issueGroupQRHandler(svc, userIDOf))
	// 修改加入策略（仅群主）。建群时选 approval，后来想改 open 是正常演进。
	r.PATCH("/chat/conversations/:id/join-policy", setJoinPolicyHandler(svc, userIDOf))
	r.GET("/chat/join-requests", listJoinRequestsHandler(svc, userIDOf))
	r.POST("/chat/join-requests/:id/accept", handleJoinRequestHandler(svc, userIDOf, true))
	r.POST("/chat/join-requests/:id/reject", handleJoinRequestHandler(svc, userIDOf, false))
	r.DELETE("/chat/join-requests/:id", cancelJoinRequestHandler(svc, userIDOf))
}

type joinByIDRequest struct {
	// Message 是申请理由（可选）。open 策略的群会忽略它。
	Message string `json:"message"`
}

// joinByIDHandler 凭群 ID 申请/加入。
//
// 客户端流程是：扫码 → POST /social/qr/resolve 拿到 convID 与
// alreadyJoined → 用户确认 → 调本端点。
//
// 也可以直接把 code 传进来由服务端解析，但那会让 chat 域依赖 qr 域；
// 分两步走让两个域保持独立。
func joinByIDHandler(svc *Service, userIDOf UserIDFunc) gin.HandlerFunc {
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
		var req joinByIDRequest
		// 允许空 body：加群不需要理由。
		if c.Request.ContentLength > 0 {
			if err := c.ShouldBindJSON(&req); err != nil {
				apperr.WriteGin(c, apperr.Errorf(apperr.CodeValidationFailed, "请求体非法"))
				return
			}
		}

		res, err := svc.JoinByID(c.Request.Context(), me, convID, req.Message)
		if err != nil {
			apperr.WriteGin(c, err)
			return
		}
		c.JSON(http.StatusOK, res)
	}
}

// issueGroupQRHandler 签发群二维码。
//
//	?refresh=true  吊销旧码并签新的（仅群主）
//
// 不带 refresh 时返回当前有效的码（没有就新建）——普通成员也能看，
// 因为他们本来就该能把同学拉进来。
func issueGroupQRHandler(svc *Service, userIDOf UserIDFunc) gin.HandlerFunc {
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
		refresh := c.Query("refresh") == "true" || c.Query("refresh") == "1"

		code, expiresAt, err := svc.IssueGroupQR(c.Request.Context(), me, convID, refresh)
		if err != nil {
			apperr.WriteGin(c, err)
			return
		}
		c.JSON(http.StatusOK, gin.H{
			"code":      code,
			"expiresAt": expiresAt.Format("2006-01-02T15:04:05Z07:00"),
		})
	}
}

type setJoinPolicyRequest struct {
	JoinPolicy string `json:"joinPolicy"`
}

// setJoinPolicyHandler 修改群的加入策略（仅群主）。
func setJoinPolicyHandler(svc *Service, userIDOf UserIDFunc) gin.HandlerFunc {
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
		var req setJoinPolicyRequest
		if err := c.ShouldBindJSON(&req); err != nil {
			apperr.WriteGin(c, apperr.Errorf(apperr.CodeValidationFailed, "请求体非法"))
			return
		}
		if err := svc.SetJoinPolicy(c.Request.Context(), me, convID, JoinPolicy(req.JoinPolicy)); err != nil {
			apperr.WriteGin(c, err)
			return
		}
		c.JSON(http.StatusOK, gin.H{"joinPolicy": req.JoinPolicy})
	}
}

// listJoinRequestsHandler 返回入群申请。
//
//	?conversationId=N  群主看本群待处理（必须是群主）
//	?status=pending    只看待处理（可选）
//	不带 conversationId 则是「我看自己发出的」
func listJoinRequestsHandler(svc *Service, userIDOf UserIDFunc) gin.HandlerFunc {
	return func(c *gin.Context) {
		me, ok := requireUser(c, userIDOf)
		if !ok {
			return
		}
		var convID int64
		if raw := c.Query("conversationId"); raw != "" {
			id, err := parsePositiveID(raw)
			if err != nil {
				apperr.WriteGin(c, err)
				return
			}
			convID = id
		}
		status := JoinRequestStatus(c.Query("status"))

		items, err := svc.ListJoinRequests(c.Request.Context(), me, convID, status, 50)
		if err != nil {
			apperr.WriteGin(c, err)
			return
		}
		c.JSON(http.StatusOK, gin.H{"items": items})
	}
}

// handleJoinRequestHandler 审批（accept / reject）。
func handleJoinRequestHandler(svc *Service, userIDOf UserIDFunc, accept bool) gin.HandlerFunc {
	return func(c *gin.Context) {
		me, ok := requireUser(c, userIDOf)
		if !ok {
			return
		}
		reqID, err := parsePositiveID(c.Param("id"))
		if err != nil {
			apperr.WriteGin(c, err)
			return
		}
		view, err := svc.HandleJoinRequest(c.Request.Context(), me, reqID, accept)
		if err != nil {
			apperr.WriteGin(c, err)
			return
		}
		c.JSON(http.StatusOK, view)
	}
}

// cancelJoinRequestHandler 申请人撤回自己的申请。
func cancelJoinRequestHandler(svc *Service, userIDOf UserIDFunc) gin.HandlerFunc {
	return func(c *gin.Context) {
		me, ok := requireUser(c, userIDOf)
		if !ok {
			return
		}
		reqID, err := parsePositiveID(c.Param("id"))
		if err != nil {
			apperr.WriteGin(c, err)
			return
		}
		if err := svc.CancelJoinRequest(c.Request.Context(), me, reqID); err != nil {
			apperr.WriteGin(c, err)
			return
		}
		c.JSON(http.StatusOK, gin.H{"ok": true})
	}
}
