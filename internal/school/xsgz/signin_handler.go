package xsgz

// 周点名（signTask）HTTP 传输层。
//
// 端点：
//
//	GET  /school/xsgz/sign-task/my-tasks          我的签到任务列表
//	GET  /school/xsgz/sign-task/detail?uuid=...   任务详情 + 签到地点
//	POST /school/xsgz/sign-task/sign-in           转发现场签到/签退
//	POST /school/xsgz/sign-task/attachment        转发现场照片上传（multipart）
//
// 身份只来自认证中间件写入的上下文（school.CtxUserID），请求体/query 里的
// userID 一律不生效。签到/签退的现场数据（坐标、照片、扫码结果）由客户端提供，
// 后端只做校验与转发，不生成、不伪造。

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"unicode/utf8"

	"github.com/gin-gonic/gin"

	"nongyu-backend-plus/internal/school"
)

const (
	signTaskMaxBodyBytes       = 64 << 10 // sign-in JSON 体上限 64 KiB
	signTaskMaxAttachmentBytes = 10 << 20 // 单张照片上限 10 MiB
	signTaskMultipartMemory    = 1 << 20  // multipart 内存缓冲 1 MiB
)

const (
	signTaskCodeInvalid       = "invalid_params"
	signTaskCodePayloadTooBig = "payload_too_large"
	signTaskCodeSchoolAuth    = "school_auth_required"
	signTaskCodeTaskNotFound  = "task_not_found"
	signTaskCodeSignRejected  = "sign_rejected"
	signTaskCodeUpstreamError = "upstream_error"
	signTaskCodeInternal      = "internal_error"
)

// RegisterSignTask 挂载周点名路由。由 app 装配层在依赖就绪后调用。
func RegisterSignTask(r gin.IRouter, svc *SignTaskService) {
	r.GET("/school/xsgz/sign-task/my-tasks", signTaskListHandler(svc))
	r.GET("/school/xsgz/sign-task/detail", signTaskDetailHandler(svc))
	r.POST("/school/xsgz/sign-task/sign-in", signTaskSignInHandler(svc))
	r.POST("/school/xsgz/sign-task/attachment", signTaskAttachmentHandler(svc))
}

type signTaskErrorResponse struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

func requireSignTaskUserID(c *gin.Context) (string, bool) {
	userID := c.GetString(school.CtxUserID)
	if userID == "" {
		c.JSON(http.StatusUnauthorized, signTaskErrorResponse{
			Code: "unauthorized", Message: "缺少已认证身份",
		})
		return "", false
	}
	return userID, true
}

func signTaskListHandler(svc *SignTaskService) gin.HandlerFunc {
	return func(c *gin.Context) {
		userID, ok := requireSignTaskUserID(c)
		if !ok {
			return
		}
		tasks, err := svc.MyTasks(c.Request.Context(), userID)
		if err != nil {
			writeSignTaskReadError(c, err)
			return
		}
		if tasks == nil {
			tasks = []json.RawMessage{}
		}
		c.JSON(http.StatusOK, gin.H{"tasks": tasks})
	}
}

func signTaskDetailHandler(svc *SignTaskService) gin.HandlerFunc {
	return func(c *gin.Context) {
		userID, ok := requireSignTaskUserID(c)
		if !ok {
			return
		}
		uuid := strings.TrimSpace(c.Query("uuid"))
		if uuid == "" {
			c.JSON(http.StatusBadRequest, signTaskErrorResponse{
				Code: signTaskCodeInvalid, Message: "缺少必填参数 uuid",
			})
			return
		}
		res, err := svc.Detail(c.Request.Context(), userID, uuid)
		if err != nil {
			writeSignTaskReadError(c, err)
			return
		}
		locations := res.Locations
		if locations == nil {
			locations = []json.RawMessage{}
		}
		c.JSON(http.StatusOK, gin.H{"task": res.Task, "locations": locations})
	}
}

func signTaskSignInHandler(svc *SignTaskService) gin.HandlerFunc {
	return func(c *gin.Context) {
		userID, ok := requireSignTaskUserID(c)
		if !ok {
			return
		}
		raw, err := io.ReadAll(io.LimitReader(c.Request.Body, signTaskMaxBodyBytes+1))
		if err != nil {
			c.JSON(http.StatusBadRequest, signTaskErrorResponse{
				Code: signTaskCodeInvalid, Message: "读取请求体失败",
			})
			return
		}
		if len(raw) > signTaskMaxBodyBytes {
			c.JSON(http.StatusRequestEntityTooLarge, signTaskErrorResponse{
				Code: signTaskCodePayloadTooBig, Message: "请求体过大",
			})
			return
		}
		if msg := validateSignInBody(raw); msg != "" {
			c.JSON(http.StatusBadRequest, signTaskErrorResponse{
				Code: signTaskCodeInvalid, Message: msg,
			})
			return
		}
		if _, err := svc.SignIn(c.Request.Context(), userID, raw); err != nil {
			writeSignTaskWriteError(c, err)
			return
		}
		c.JSON(http.StatusOK, gin.H{"ok": true, "message": "操作成功"})
	}
}

// validateSignInBody 只做最低限度的形状校验（JSON 对象 + taskUuid + 签到/签退方式），
// 其余语义（范围、时间窗口、重复签到）以学工返回为准。
func validateSignInBody(raw []byte) string {
	if !json.Valid(raw) {
		return "请求体不是合法 JSON"
	}
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(raw, &obj); err != nil || obj == nil {
		return "请求体必须是 JSON 对象"
	}
	taskUUID := rawJSONString(obj["taskUuid"])
	if taskUUID == "" {
		return "缺少必填字段 taskUuid"
	}
	if !validSignUUID(taskUUID) {
		return "taskUuid 不合法"
	}
	inType := rawJSONString(obj["signInType"])
	backType := rawJSONString(obj["signInBackType"])
	if inType == "" && backType == "" {
		return "缺少签到方式（signInType 或 signInBackType）"
	}
	for _, t := range []string{inType, backType} {
		if t == "" {
			continue
		}
		if !validSignType(t) {
			return "签到方式不合法（可选 PHOTO / LOCATION / PHOTO_LOCATION / SCAN）"
		}
	}
	return ""
}

func validSignType(t string) bool {
	switch t {
	case "PHOTO", "LOCATION", "PHOTO_LOCATION", "SCAN":
		return true
	default:
		return false
	}
}

// rawJSONString 把 JSON 字符串字面量解成 string；非字符串/空/null 返回空串。
func rawJSONString(raw json.RawMessage) string {
	if len(raw) == 0 || string(raw) == "null" {
		return ""
	}
	var s string
	if err := json.Unmarshal(raw, &s); err != nil {
		return ""
	}
	return strings.TrimSpace(s)
}

func signTaskAttachmentHandler(svc *SignTaskService) gin.HandlerFunc {
	return func(c *gin.Context) {
		userID, ok := requireSignTaskUserID(c)
		if !ok {
			return
		}
		c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, signTaskMaxAttachmentBytes+signTaskMultipartMemory)
		if err := c.Request.ParseMultipartForm(signTaskMultipartMemory); err != nil {
			var mbe *http.MaxBytesError
			if errors.As(err, &mbe) {
				c.JSON(http.StatusRequestEntityTooLarge, signTaskErrorResponse{
					Code: signTaskCodePayloadTooBig, Message: "照片过大（上限 10 MiB）",
				})
				return
			}
			c.JSON(http.StatusBadRequest, signTaskErrorResponse{
				Code: signTaskCodeInvalid, Message: "请使用 multipart/form-data 上传文件",
			})
			return
		}
		header, err := c.FormFile("file")
		if err != nil {
			// 兼容学工前端的字段名 files。
			header, err = c.FormFile("files")
		}
		if err != nil || header == nil {
			c.JSON(http.StatusBadRequest, signTaskErrorResponse{
				Code: signTaskCodeInvalid, Message: "缺少上传文件字段 file",
			})
			return
		}
		if header.Size > signTaskMaxAttachmentBytes {
			c.JSON(http.StatusRequestEntityTooLarge, signTaskErrorResponse{
				Code: signTaskCodePayloadTooBig, Message: "照片过大（上限 10 MiB）",
			})
			return
		}
		groupID := strings.TrimSpace(c.PostForm("groupId"))
		if groupID == "" {
			groupID = newGroupID()
			if groupID == "" {
				c.JSON(http.StatusInternalServerError, signTaskErrorResponse{
					Code: signTaskCodeInternal, Message: "内部错误",
				})
				return
			}
		} else if !validGroupID(groupID) {
			c.JSON(http.StatusBadRequest, signTaskErrorResponse{
				Code: signTaskCodeInvalid, Message: "groupId 不合法",
			})
			return
		}
		f, err := header.Open()
		if err != nil {
			c.JSON(http.StatusBadRequest, signTaskErrorResponse{
				Code: signTaskCodeInvalid, Message: "读取上传文件失败",
			})
			return
		}
		defer func() { _ = f.Close() }()
		content, err := io.ReadAll(io.LimitReader(f, signTaskMaxAttachmentBytes+1))
		if err != nil {
			c.JSON(http.StatusBadRequest, signTaskErrorResponse{
				Code: signTaskCodeInvalid, Message: "读取上传文件失败",
			})
			return
		}
		if len(content) > signTaskMaxAttachmentBytes {
			c.JSON(http.StatusRequestEntityTooLarge, signTaskErrorResponse{
				Code: signTaskCodePayloadTooBig, Message: "照片过大（上限 10 MiB）",
			})
			return
		}
		if _, err := svc.UploadAttachment(c.Request.Context(), userID, groupID, header.Filename, content); err != nil {
			writeSignTaskWriteError(c, err)
			return
		}
		c.JSON(http.StatusOK, gin.H{"ok": true, "groupId": groupID})
	}
}

func validGroupID(s string) bool {
	if len(s) < 8 || len(s) > 64 {
		return false
	}
	for _, r := range s {
		switch {
		case r >= '0' && r <= '9', r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r == '-', r == '_':
		default:
			return false
		}
	}
	return true
}

func newGroupID() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		// 极端情况：退化为时间无关的固定形态会撞键，这里仍返回空让上层报错更安全。
		return ""
	}
	return hex.EncodeToString(b[:])
}

// writeSignTaskReadError 读接口的错误映射：
// 学校登录态问题 401；任务不存在 404；上游故障 502。
func writeSignTaskReadError(c *gin.Context, err error) {
	if errors.Is(err, ErrInvalidUUID) {
		c.JSON(http.StatusBadRequest, signTaskErrorResponse{
			Code: signTaskCodeInvalid, Message: "任务 uuid 不合法",
		})
		return
	}
	if errors.Is(err, ErrSchoolAuth) || errors.Is(err, ErrUpstreamAuth) {
		c.JSON(http.StatusUnauthorized, signTaskErrorResponse{
			Code:    signTaskCodeSchoolAuth,
			Message: "学校登录态已失效，请重新完成学校统一身份认证登录",
		})
		return
	}
	var ue *UpstreamError
	if errors.As(err, &ue) {
		if ue.Status == http.StatusNotFound || ue.Code == "NOT_FOUND" {
			c.JSON(http.StatusNotFound, signTaskErrorResponse{
				Code: signTaskCodeTaskNotFound, Message: "任务不存在",
			})
			return
		}
		c.JSON(http.StatusBadGateway, signTaskErrorResponse{
			Code: signTaskCodeUpstreamError, Message: "学工系统暂时不可用",
		})
		return
	}
	c.JSON(http.StatusBadGateway, signTaskErrorResponse{
		Code: signTaskCodeUpstreamError, Message: "学工系统暂时不可用",
	})
}

// writeSignTaskWriteError 写接口的错误映射：
// 学校登录态问题 401；上游业务拒绝 400（透传可读 message）；其余 502。
func writeSignTaskWriteError(c *gin.Context, err error) {
	if errors.Is(err, ErrSchoolAuth) || errors.Is(err, ErrUpstreamAuth) {
		c.JSON(http.StatusUnauthorized, signTaskErrorResponse{
			Code:    signTaskCodeSchoolAuth,
			Message: "学校登录态已失效，请重新完成学校统一身份认证登录",
		})
		return
	}
	var ue *UpstreamError
	if errors.As(err, &ue) {
		c.JSON(http.StatusBadRequest, signTaskErrorResponse{
			Code: signTaskCodeSignRejected, Message: truncateMessage(ue.Message),
		})
		return
	}
	c.JSON(http.StatusBadGateway, signTaskErrorResponse{
		Code: signTaskCodeUpstreamError, Message: "学工系统暂时不可用",
	})
}

// truncateMessage 把上游错误原文压成一行、最多 200 个字符，避免堆栈原样透出。
func truncateMessage(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	if s == "" {
		return "学工拒绝了本次请求"
	}
	if utf8.RuneCountInString(s) <= 200 {
		return s
	}
	rs := []rune(s)
	return string(rs[:200]) + "…"
}
