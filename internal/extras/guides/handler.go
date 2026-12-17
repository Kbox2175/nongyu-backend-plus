package guides

import (
	"errors"
	"net/http"

	"github.com/gin-gonic/gin"

	"nongyu-backend-plus/internal/apperr"
)

// UserIDFunc 从请求上下文取当前会话用户（由装配层注入，域不 import server）。
type UserIDFunc func(c *gin.Context) (int64, bool)

// RegisterSession 挂载 App 侧路由。
//
// 与其它域同一口径：**用户会话必需**（不进 publicReadablePaths），
// 请求签名由装配层的全局中间件要求；handler 内仍 fail-closed 一次。
//
// userIDOf 为 nil 时一律 401（fail-closed），不放开匿名访问。
func RegisterSession(r gin.IRouter, svc *Service, userIDOf UserIDFunc) {
	if userIDOf == nil {
		userIDOf = func(*gin.Context) (int64, bool) { return 0, false }
	}
	r.GET(BasePath+"/:key", getGuideHandler(svc, userIDOf))
	r.POST(BasePath+"/:key/seen", markSeenHandler(svc, userIDOf))
}

// RegisterAdmin 挂载管理端写入路由。
//
// 调用方负责把它挂到已套 ScopeAdmin 的路由组上——本包不重复做鉴权。
func RegisterAdmin(r gin.IRouter, svc *Service) {
	r.PUT(BasePath+"/:key", adminUpsertHandler(svc))
}

// getGuideHandler 取一份引导配置。
func getGuideHandler(svc *Service, userIDOf UserIDFunc) gin.HandlerFunc {
	return func(c *gin.Context) {
		// 双保险：路由组已挂鉴权，但拿不到身份也必须拒绝。
		if _, ok := userIDOf(c); !ok {
			apperr.WriteGin(c, apperr.Errorf(apperr.CodeUnauthorized, "缺少已认证身份"))
			return
		}

		g, err := svc.Get(c.Request.Context(), c.Param("key"))
		if err != nil {
			writeErr(c, err)
			return
		}
		c.JSON(http.StatusOK, g)
	}
}

// markSeenHandler 上报已看 / 已跳过。
func markSeenHandler(svc *Service, userIDOf UserIDFunc) gin.HandlerFunc {
	return func(c *gin.Context) {
		uid, ok := userIDOf(c)
		if !ok {
			apperr.WriteGin(c, apperr.Errorf(apperr.CodeUnauthorized, "缺少已认证身份"))
			return
		}

		var in SeenRequest
		if err := c.ShouldBindJSON(&in); err != nil {
			apperr.WriteGin(c, apperr.Errorf(apperr.CodeValidationFailed, "请求体不是合法 JSON"))
			return
		}
		if err := svc.MarkSeen(c.Request.Context(), uid, c.Param("key"), in); err != nil {
			writeErr(c, err)
			return
		}
		c.JSON(http.StatusOK, gin.H{"status": "ok"})
	}
}

// adminUpsertHandler 写入/更新一份配置。
func adminUpsertHandler(svc *Service) gin.HandlerFunc {
	return func(c *gin.Context) {
		var g Guide
		if err := c.ShouldBindJSON(&g); err != nil {
			apperr.WriteGin(c, apperr.Errorf(apperr.CodeValidationFailed, "请求体不是合法 JSON"))
			return
		}
		// 路径 key 是权威（契约里 guideKey 字段是配置的一部分，
		// 但路径才是客户端寻址的方式；不一致直接拒绝）。
		pathKey := c.Param("key")
		if g.GuideKey != "" && g.GuideKey != pathKey {
			apperr.WriteGin(c, apperr.Errorf(apperr.CodeValidationFailed,
				"路径 key 与请求体 guideKey 不一致"))
			return
		}
		g.GuideKey = pathKey
		if err := svc.Upsert(c.Request.Context(), &g); err != nil {
			writeErr(c, err)
			return
		}
		c.JSON(http.StatusOK, g)
	}
}

// writeErr 把域错误映射成统一错误响应。
func writeErr(c *gin.Context, err error) {
	switch {
	case errors.Is(err, ErrNotFound):
		apperr.WriteGin(c, ErrNotFound)
	default:
		apperr.WriteGin(c, err)
	}
}
