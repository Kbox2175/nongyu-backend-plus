package tasks

// 本文件是任务板子域的 HTTP 传输层：只做「翻译请求 → 调 Service → 写响应」，
// 不含业务判断（判新、校验、幂等全在 service.go / model.go）。
//
// 端点（P0 范围）：
//
//	GET  /school/tasks/board   查任务板
//	POST /school/tasks/sync    回传解析结果（op=sync）/ 标记已读忽略（op=ack）
//
// 配方端点（GET /school/tasks/recipes）属 P1：它需要 webvpn 票库存取网关票，
// P0 刻意不接，保持「不依赖票库也能跑测试」。
//
// 与 presence / jiaowu 子域同构：Register(r gin.IRouter, svc *Service)，
// 由 app 装配层编排注册，本包不 import app / server / config。

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"nongyu-backend-plus/internal/school"
)

// 业务错误码。客户端按 code 分支，不要匹配 message 文案。
const (
	codeUnauthorized = "unauthorized"
	codeInvalidBody  = "invalid_body"
	codeInvalidData  = "invalid_task_data"
	codeTooMany      = "too_many_items"
	codeNotFound     = "task_not_found"
	codeInternal     = "internal_error"
)

// Register 挂载任务板路由。
func Register(r gin.IRouter, svc *Service) {
	r.GET("/school/tasks/board", boardHandler(svc))
	r.GET("/school/tasks/recipes", recipesHandler(svc))
	r.POST("/school/tasks/sync", syncHandler(svc))
	// P3：推送设备注册。客户端拿到 APNs/FCM token 后调它。
	r.POST("/school/devices/push", registerDeviceHandler(svc))
	// 登出时禁用本机令牌，避免「已登出仍被推送」。
	r.DELETE("/school/devices/push", unregisterDeviceHandler(svc))
}

// recipesHandler 下发「去抓哪些地址」的配方（P2）。
//
// 语义与 jiaowu 的 cache_miss 同构：客户端是纯执行器，
// 后端的职责是「告诉你抓哪儿、带什么票、用哪个解析器」，自己不出站。
func recipesHandler(svc *Service) gin.HandlerFunc {
	return func(c *gin.Context) {
		userID, ok := parseUserID(c)
		if !ok {
			return
		}
		semester := strings.TrimSpace(c.Query("semester"))

		resp, err := svc.Recipes(c.Request.Context(), userID, semester)
		if err != nil {
			c.JSON(http.StatusInternalServerError, errorResponse{
				Code: codeInternal, Message: "生成配方失败",
			})
			return
		}
		c.JSON(http.StatusOK, resp)
	}
}

// requireUserID 从认证上下文取身份。
//
// **绝不**读请求体里的 userID（ADR-0001）：否则任何人都能读写别人的任务板。
// 与 jiaowu/secondclass 的同名函数保持同一语义。
func requireUserID(c *gin.Context) (string, bool) {
	userID := c.GetString(school.CtxUserID)
	if userID == "" {
		c.JSON(http.StatusUnauthorized, errorResponse{
			Code: codeUnauthorized, Message: "缺少已认证身份",
		})
		return "", false
	}
	return userID, true
}

// parseUserID 把上下文里的字符串身份转成 int64。
//
// 任务板用 bigint 主键（与 identity 域一致）；非数字身份说明中间件行为异常，
// 属于服务端问题，回 500 而不是 401。
func parseUserID(c *gin.Context) (int64, bool) {
	raw, ok := requireUserID(c)
	if !ok {
		return 0, false
	}
	v, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || v <= 0 {
		c.JSON(http.StatusInternalServerError, errorResponse{
			Code: codeInternal, Message: "身份格式异常",
		})
		return 0, false
	}
	return v, true
}

// ---------- 响应体 / 请求体 / 视图转换已移 to view.go / request.go ----------

func boardHandler(svc *Service) gin.HandlerFunc {
	return func(c *gin.Context) {
		userID, ok := parseUserID(c)
		if !ok {
			return
		}
		// includeDismissed 默认 false：被忽略的任务不该默认出现在列表里。
		includeDismissed := c.Query("includeDismissed") == "true"

		b, err := svc.Board(c.Request.Context(), userID, includeDismissed)
		if err != nil {
			c.JSON(http.StatusInternalServerError, errorResponse{
				Code: codeInternal, Message: "读取任务板失败",
			})
			return
		}

		resp := boardResponse{
			Items: make([]boardItemView, 0, len(b.Items)),
			Summary: summaryView{
				Total:       b.Summary.Total,
				Unsubmitted: b.Summary.Unsubmitted,
				Unread:      b.Summary.Unread,
			},
		}
		for _, it := range b.Items {
			resp.Items = append(resp.Items, viewOf(it))
		}
		if b.Summary.NearestDeadline != nil {
			resp.Summary.NearestDeadline = b.Summary.NearestDeadline.Format(time.RFC3339)
		}
		resp.SyncState = syncStateView{
			LastSyncAt: formatTime(b.SyncState.LastSyncAt),
			// 从未同步过也算 stale：客户端应提示「还没同步过」。
			Stale: b.SyncState.LastSyncAt == nil,
		}
		c.JSON(http.StatusOK, resp)
	}
}

// syncRequest 是 POST /school/tasks/sync 的请求体。
//
func syncHandler(svc *Service) gin.HandlerFunc {
	return func(c *gin.Context) {
		userID, ok := parseUserID(c)
		if !ok {
			return
		}

		var req syncRequest
		if err := c.ShouldBindJSON(&req); err != nil {
			c.JSON(http.StatusBadRequest, errorResponse{
				Code: codeInvalidBody, Message: "请求体不是合法 JSON",
			})
			return
		}

		ctx := c.Request.Context()

		// op 缺省为 sync：老客户端不带 op 也能用（向后兼容）。
		switch strings.TrimSpace(req.Op) {
		case "", "sync":
			handleSync(ctx, c, svc, userID, req)
		case "ack":
			handleAck(ctx, c, svc, userID, req)
		default:
			c.JSON(http.StatusBadRequest, errorResponse{
				Code: codeInvalidBody, Message: "op 只能是 sync 或 ack",
			})
		}
	}
}

func handleSync(ctx context.Context, c *gin.Context, svc *Service, userID int64, req syncRequest) {
	// fetchedAt 可选：不传就用服务端当前时刻。
	// 不信任远端时间做业务判断，只用于记录「这批判数据是什么时候抓的」。
	var fetchedAt time.Time
	if raw := strings.TrimSpace(req.FetchedAt); raw != "" {
		t, err := time.Parse(time.RFC3339, raw)
		if err != nil {
			c.JSON(http.StatusBadRequest, errorResponse{
				Code: codeInvalidBody, Message: "fetchedAt 需 RFC3339",
			})
			return
		}
		fetchedAt = t
	}

	res, err := svc.Sync(ctx, SyncInput{
		UserID:    userID,
		Semester:  req.Semester,
		FetchedAt: fetchedAt,
		Courses:   req.Courses,
	})
	if err != nil {
		writeSyncError(c, err)
		return
	}
	c.JSON(http.StatusOK, res)
}

func handleAck(ctx context.Context, c *gin.Context, svc *Service, userID int64, req syncRequest) {
	res, err := svc.Ack(ctx, AckInput{
		UserID:   userID,
		Action:   req.Action,
		TaskKeys: req.TaskKeys,
	})
	if err != nil {
		var er errorResponse
		switch {
		case errors.Is(err, ErrNotFound):
			er = errorResponse{Code: codeNotFound, Message: "任务不存在"}
		default:
			// action 非法、缺 taskKeys 等都是客户端问题。
			er = errorResponse{Code: codeInvalidBody, Message: err.Error()}
		}
		status := http.StatusBadRequest
		if er.Code == codeNotFound {
			status = http.StatusNotFound
		}
		c.JSON(status, er)
		return
	}
	c.JSON(http.StatusOK, res)
}

// writeSyncError 把 service 层错误翻译成 HTTP 响应。
//
// 区分「客户端数据非法」（400）与「服务端故障」（500）——
// 混成 500 会让客户端以为重试有用，从而把脏数据反复送进来。
func writeSyncError(c *gin.Context, err error) {
	switch {
	case errors.Is(err, ErrInvalidCourse), errors.Is(err, ErrInvalidTask):
		c.JSON(http.StatusBadRequest, errorResponse{
			Code: codeInvalidData, Message: err.Error(),
		})
	case errors.Is(err, ErrTooManyCourses):
		c.JSON(http.StatusBadRequest, errorResponse{
			Code: codeTooMany, Message: err.Error(),
		})
	default:
		c.JSON(http.StatusInternalServerError, errorResponse{
			Code: codeInternal, Message: "同步失败",
		})
	}
}

// ── 推送设备（P3）──────────────────────────────────────────

func registerDeviceHandler(svc *Service) gin.HandlerFunc {
	return func(c *gin.Context) {
		userID, ok := parseUserID(c)
		if !ok {
			return
		}

		var req registerDeviceRequest
		if err := c.ShouldBindJSON(&req); err != nil {
			c.JSON(http.StatusBadRequest, errorResponse{
				Code: codeInvalidBody, Message: "请求体不是合法 JSON",
			})
			return
		}

		d, err := svc.RegisterDevice(c.Request.Context(), Device{
			UserID:   userID,
			Platform: req.Platform,
			Token:    req.Token,
			APNSEnv:  req.APNSEnv,
			DeviceID: req.DeviceID,
		})
		if err != nil {
			if errors.Is(err, ErrInvalidDevice) {
				c.JSON(http.StatusBadRequest, errorResponse{
					Code: codeInvalidData, Message: err.Error(),
				})
				return
			}
			c.JSON(http.StatusInternalServerError, errorResponse{
				Code: codeInternal, Message: "注册设备失败",
			})
			return
		}
		c.JSON(http.StatusOK, registerDeviceResponse{OK: true, Platform: d.Platform})
	}
}

// unregisterDeviceHandler 在登出时禁用本机令牌。
//
// deviceId 走 query：DELETE 带 body 在部分客户端/代理上会被丢弃。
func unregisterDeviceHandler(svc *Service) gin.HandlerFunc {
	return func(c *gin.Context) {
		userID, ok := parseUserID(c)
		if !ok {
			return
		}
		deviceID := strings.TrimSpace(c.Query("deviceId"))
		if deviceID == "" {
			c.JSON(http.StatusBadRequest, errorResponse{
				Code: codeInvalidBody, Message: "缺少 deviceId",
			})
			return
		}
		n, err := svc.UnregisterDevice(c.Request.Context(), userID, deviceID)
		if err != nil {
			c.JSON(http.StatusInternalServerError, errorResponse{
				Code: codeInternal, Message: "注销设备失败",
			})
			return
		}
		c.JSON(http.StatusOK, unregisterDeviceResponse{Disabled: n})
	}
}
