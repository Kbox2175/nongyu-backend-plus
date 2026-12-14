package chat

// 群管理端点。

import (
	"net/http"
	"time"

	"github.com/gin-gonic/gin"

	"nongyu-backend-plus/internal/apperr"
)

// RegisterGroupMgmt 挂载群管理端点。
//
// 权限分级（成员/管理员/群主）全部由 Service 判定，
// handler 只做参数解析与错误转换。
func RegisterGroupMgmt(r gin.IRouter, svc *Service, userIDOf UserIDFunc) {
	if userIDOf == nil {
		userIDOf = func(*gin.Context) (int64, bool) { return 0, false }
	}

	// 管理员增删（仅群主）
	r.PUT("/chat/conversations/:id/members/:userId/role", setMemberRoleHandler(svc, userIDOf))
	// 转让群主（仅群主）
	r.POST("/chat/conversations/:id/transfer-owner", transferOwnerHandler(svc, userIDOf))
	// 全群禁言（群主/管理员）
	r.PUT("/chat/conversations/:id/mute", muteGroupHandler(svc, userIDOf))
	// 单人禁言（群主/管理员）
	r.PUT("/chat/conversations/:id/members/:userId/mute", muteMemberHandler(svc, userIDOf))
	// 解散群（仅群主）
	r.DELETE("/chat/conversations/:id", dissolveGroupHandler(svc, userIDOf))
	// 改群名与公告
	r.PATCH("/chat/conversations/:id", updateGroupInfoHandler(svc, userIDOf))
}

type setRoleRequest struct {
	Role string `json:"role"`
}

func setMemberRoleHandler(svc *Service, userIDOf UserIDFunc) gin.HandlerFunc {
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
		targetID, err := parsePositiveID(c.Param("userId"))
		if err != nil {
			apperr.WriteGin(c, err)
			return
		}
		var req setRoleRequest
		if err := c.ShouldBindJSON(&req); err != nil {
			apperr.WriteGin(c, apperr.Errorf(apperr.CodeValidationFailed, "请求体非法"))
			return
		}
		if err := svc.SetMemberRole(c.Request.Context(), me, convID, targetID, Role(req.Role)); err != nil {
			apperr.WriteGin(c, err)
			return
		}
		c.JSON(http.StatusOK, gin.H{"ok": true, "role": req.Role})
	}
}

type transferOwnerRequest struct {
	TargetID int64 `json:"targetId"`
}

func transferOwnerHandler(svc *Service, userIDOf UserIDFunc) gin.HandlerFunc {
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
		var req transferOwnerRequest
		if err := c.ShouldBindJSON(&req); err != nil || req.TargetID <= 0 {
			apperr.WriteGin(c, apperr.Errorf(apperr.CodeValidationFailed, "targetId 非法"))
			return
		}
		if err := svc.TransferOwner(c.Request.Context(), me, convID, req.TargetID); err != nil {
			apperr.WriteGin(c, err)
			return
		}
		c.JSON(http.StatusOK, gin.H{"ok": true, "ownerId": req.TargetID})
	}
}

// muteRequest 用「时长分钟」而不是绝对时间。
//
// 客户端不该算绝对时间：设备时钟可能不准，而且「禁言 1 小时」
// 是用户真正想表达的东西。传 0 表示解除。
type muteRequest struct {
	// Minutes 是禁言时长（分钟）；0 表示解除禁言。
	Minutes int `json:"minutes"`
}

func muteGroupHandler(svc *Service, userIDOf UserIDFunc) gin.HandlerFunc {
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
		var req muteRequest
		if err := c.ShouldBindJSON(&req); err != nil {
			apperr.WriteGin(c, apperr.Errorf(apperr.CodeValidationFailed, "请求体非法"))
			return
		}
		until := time.Time{}
		if req.Minutes > 0 {
			until = time.Now().Add(time.Duration(req.Minutes) * time.Minute)
		}
		if err := svc.MuteGroup(c.Request.Context(), me, convID, until); err != nil {
			apperr.WriteGin(c, err)
			return
		}
		c.JSON(http.StatusOK, gin.H{"ok": true, "mutedUntil": formatOptional(until)})
	}
}

func muteMemberHandler(svc *Service, userIDOf UserIDFunc) gin.HandlerFunc {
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
		targetID, err := parsePositiveID(c.Param("userId"))
		if err != nil {
			apperr.WriteGin(c, err)
			return
		}
		var req muteRequest
		if err := c.ShouldBindJSON(&req); err != nil {
			apperr.WriteGin(c, apperr.Errorf(apperr.CodeValidationFailed, "请求体非法"))
			return
		}
		until := time.Time{}
		if req.Minutes > 0 {
			until = time.Now().Add(time.Duration(req.Minutes) * time.Minute)
		}
		if err := svc.MuteMember(c.Request.Context(), me, convID, targetID, until); err != nil {
			apperr.WriteGin(c, err)
			return
		}
		c.JSON(http.StatusOK, gin.H{"ok": true, "mutedUntil": formatOptional(until)})
	}
}

func dissolveGroupHandler(svc *Service, userIDOf UserIDFunc) gin.HandlerFunc {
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
		if err := svc.DissolveGroup(c.Request.Context(), me, convID); err != nil {
			apperr.WriteGin(c, err)
			return
		}
		c.JSON(http.StatusOK, gin.H{"ok": true})
	}
}

type updateGroupInfoRequest struct {
	Title  string `json:"title"`
	Notice string `json:"notice"`
}

func updateGroupInfoHandler(svc *Service, userIDOf UserIDFunc) gin.HandlerFunc {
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
		var req updateGroupInfoRequest
		if err := c.ShouldBindJSON(&req); err != nil {
			apperr.WriteGin(c, apperr.Errorf(apperr.CodeValidationFailed, "请求体非法"))
			return
		}
		if err := svc.UpdateGroupInfo(c.Request.Context(), me, convID, req.Title, req.Notice); err != nil {
			apperr.WriteGin(c, err)
			return
		}
		c.JSON(http.StatusOK, gin.H{"ok": true})
	}
}

// formatOptional 把时间格式化成字符串；零值返回空串。
func formatOptional(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.Format("2006-01-02T15:04:05Z07:00")
}
