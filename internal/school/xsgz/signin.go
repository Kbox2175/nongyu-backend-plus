package xsgz

// 周点名（学工系统「考勤签到管理」/signTask）移动端子应用客户端。
//
// 2026-12-22 实测：用现有 FetchToken 换出的 token（走 /gateway/xg-agg-pc/cas/login）
// 可以直接调移动端 sign-in 子应用，不需要先 EnterHall。请求头是移动端那一套：
// Source 30100、ClientType 1、TenantId XG、AppKey zovecenter-saip-xg-app-sign-in、
// UserLevel XS（学生）。
//
// 上游接口（来自移动端 SPA 的 static/*.js）：
//
//	GET  /gateway/zovecenter-saip-xg-app-sign-in/mob/task-rule/my-task
//	GET  /gateway/zovecenter-saip-xg-app-sign-in/mob/task-rule/my-task?uuid=<uuid>
//	GET  /gateway/zovecenter-saip-xg-app-sign-in/mob/task-location/list/<uuid>
//	POST /gateway/zovecenter-saip-xg-app-sign-in/mob/task-record/my-sign-in
//	POST /gateway/xg-agg-mob/biz-common/protected-file-upload  （multipart；files + groupId）
//
// 所有上游响应都是 {code, message, data} 信封；code == "0" 才是成功。

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/textproto"
	"net/url"
	"strings"

	"nongyu-backend-plus/internal/platform"
)

const (
	signInGateway      = "/gateway/zovecenter-saip-xg-app-sign-in/mob"
	signInAppKey       = "zovecenter-saip-xg-app-sign-in"
	signInSource       = "30100"
	signInClientType   = "1"
	signInTenant       = "XG"
	signInUserLevel    = "XS"
	aggMobGateway      = "/gateway/xg-agg-mob"
	aggMobAppKey       = "zovecenter-saip-xg-agg-mob"
	aggMobSource       = "30100"
	aggMobClientType   = "1"
	aggMobTenant       = "xg"
	signInMaxBodyBytes = 2 << 20
	signInUploadPath   = aggMobGateway + "/biz-common/protected-file-upload"
)

// ErrSchoolAuth 表示缺少或已失效的学校登录态，客户端需要重新完成学校统一身份认证登录。
var ErrSchoolAuth = errors.New("xsgz: 需要重新完成学校统一身份认证")

// ErrUpstreamAuth 表示学工侧拒绝了当前 access token（HTTP 401 或业务码 401）。
// 调用方应换一枚新 token 重试；重试仍失败则按 ErrSchoolAuth 处理。
var ErrUpstreamAuth = errors.New("xsgz: 学工 token 无效或已过期")

// UpstreamError 是学工返回的非 0 业务码（或非 200 响应）。
//
// Message 是上游原话（例如「不在签到范围内」「任务已结束」），可以透给用户；
// 但绝不能把上游堆栈原样透出去（statistics 端点实测会带 Java NPE 堆栈）。
type UpstreamError struct {
	Status  int
	Code    string
	Message string
}

func (e *UpstreamError) Error() string {
	return fmt.Sprintf("xsgz: 上游返回 %d（code=%s）：%s", e.Status, e.Code, e.Message)
}

// SignTaskList 取「我的签到任务列表」。
func SignTaskList(ctx context.Context, doer platform.HTTPDoer, baseURL, token string) ([]json.RawMessage, error) {
	data, err := signInRequest(ctx, doer, baseURL, token, http.MethodGet, signInGateway+"/task-rule/my-task", nil)
	if err != nil {
		return nil, err
	}
	return decodeRawArray(data)
}

// SignTaskDetail 取某个任务的「我的签到任务」详情（带 listBatch / 个人状态）。
func SignTaskDetail(ctx context.Context, doer platform.HTTPDoer, baseURL, token, taskUUID string) (json.RawMessage, error) {
	if !validSignUUID(taskUUID) {
		return nil, fmt.Errorf("xsgz: 任务 uuid 不合法")
	}
	data, err := signInRequest(ctx, doer, baseURL, token, http.MethodGet,
		signInGateway+"/task-rule/my-task?uuid="+url.QueryEscape(taskUUID), nil)
	if err != nil {
		return nil, err
	}
	items, err := decodeRawArray(data)
	if err != nil {
		return nil, err
	}
	if len(items) == 0 {
		return nil, &UpstreamError{Status: http.StatusNotFound, Code: "NOT_FOUND", Message: "任务不存在"}
	}
	return items[0], nil
}

// SignTaskLocations 取某个任务的签到地点与范围（经纬度 / 半径）。
func SignTaskLocations(ctx context.Context, doer platform.HTTPDoer, baseURL, token, taskUUID string) ([]json.RawMessage, error) {
	if !validSignUUID(taskUUID) {
		return nil, fmt.Errorf("xsgz: 任务 uuid 不合法")
	}
	data, err := signInRequest(ctx, doer, baseURL, token, http.MethodGet,
		signInGateway+"/task-location/list/"+url.PathEscape(taskUUID), nil)
	if err != nil {
		return nil, err
	}
	return decodeRawArray(data)
}

// SignInSubmit 转发客户端现场签到/签退的请求体（task-record/my-sign-in）。
//
// body 是客户端按学工前端形状提交的对象：signInType / signInBackType、
// taskUuid、taskBatchUuid、latitude / longitude（签退 latitudeBack / longitudeBack）、
// taskLocationUuid、signInOutRange、signInAddress、attachmentUuid 等。
// 本函数只做 JSON 合法性检查，字段语义交给上游校验。
func SignInSubmit(ctx context.Context, doer platform.HTTPDoer, baseURL, token string, body []byte) (json.RawMessage, error) {
	if !json.Valid(body) {
		return nil, fmt.Errorf("xsgz: 请求体不是合法 JSON")
	}
	return signInRequest(ctx, doer, baseURL, token, http.MethodPost,
		signInGateway+"/task-record/my-sign-in", body)
}

// UploadSignAttachment 把客户端现场拍的照片转发给学工文件接口。
//
// 上游是 xg-agg-mob 网关的 protected-file-upload（multipart，字段 files + groupId），
// 返回 code=0 即成功；groupId 就是签到提交时 attachmentUuid 的值。
func UploadSignAttachment(ctx context.Context, doer platform.HTTPDoer, baseURL, token, groupID, fileName string, content []byte) (json.RawMessage, error) {
	if doer == nil {
		return nil, fmt.Errorf("xsgz: 上传附件需要 HTTPDoer")
	}
	if strings.TrimSpace(token) == "" {
		return nil, fmt.Errorf("xsgz: 上传附件缺少 token")
	}
	if baseURL == "" {
		baseURL = "https://" + host
	}
	if strings.TrimSpace(fileName) == "" {
		fileName = "photo.jpg"
	}
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	if err := mw.WriteField("groupId", groupID); err != nil {
		return nil, fmt.Errorf("xsgz: 构造上传表单失败：%w", err)
	}
	h := make(textproto.MIMEHeader)
	h.Set("Content-Disposition", fmt.Sprintf(`form-data; name="files"; filename="%s"`, escapeQuotes(fileName)))
	h.Set("Content-Type", "application/octet-stream")
	part, err := mw.CreatePart(h)
	if err != nil {
		return nil, fmt.Errorf("xsgz: 构造上传文件字段失败：%w", err)
	}
	if _, err := part.Write(content); err != nil {
		return nil, fmt.Errorf("xsgz: 写上传文件失败：%w", err)
	}
	if err := mw.Close(); err != nil {
		return nil, fmt.Errorf("xsgz: 关闭上传表单失败：%w", err)
	}

	u := strings.TrimRight(baseURL, "/") + signInUploadPath
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, u, &buf)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/json, text/plain, */*")
	req.Header.Set("Content-Type", mw.FormDataContentType())
	req.Header.Set("User-Agent", mobileUserAgent)
	applyMobileHeaders(req, token, aggMobSource, aggMobClientType, aggMobTenant, aggMobAppKey)

	resp, err := doer.Do(ctx, req)
	if err != nil {
		return nil, fmt.Errorf("xsgz: 上传附件请求失败：%w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, signInMaxBodyBytes))
	if err != nil {
		return nil, err
	}
	return parseSignInEnvelope(resp.StatusCode, raw)
}

// signInRequest 执行一次 sign-in 子应用的 JSON 请求，返回信封里的 data。
func signInRequest(ctx context.Context, doer platform.HTTPDoer, baseURL, token, method, path string, body []byte) (json.RawMessage, error) {
	if doer == nil {
		return nil, fmt.Errorf("xsgz: 请求需要 HTTPDoer")
	}
	if strings.TrimSpace(token) == "" {
		return nil, fmt.Errorf("xsgz: 缺少 access token")
	}
	if baseURL == "" {
		baseURL = "https://" + host
	}
	var reader io.Reader
	if body != nil {
		reader = bytes.NewReader(body)
	}
	u := strings.TrimRight(baseURL, "/") + path
	req, err := http.NewRequestWithContext(ctx, method, u, reader)
	if err != nil {
		return nil, err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	req.Header.Set("Accept", "application/json, text/plain, */*")
	req.Header.Set("User-Agent", mobileUserAgent)
	applyMobileHeaders(req, token, signInSource, signInClientType, signInTenant, signInAppKey)

	resp, err := doer.Do(ctx, req)
	if err != nil {
		return nil, fmt.Errorf("xsgz: sign-in 请求失败：%w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, signInMaxBodyBytes))
	if err != nil {
		return nil, err
	}
	return parseSignInEnvelope(resp.StatusCode, raw)
}

const mobileUserAgent = "Mozilla/5.0 (Linux; Android 13) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/120.0.0.0 Mobile Safari/537.36"

func applyMobileHeaders(req *http.Request, token, source, clientType, tenant, appKey string) {
	req.Header.Set("H-Zove-Token", strings.TrimSpace(token))
	req.Header.Set("H-Zove-Source", source)
	req.Header.Set("H-Zove-ClientType", clientType)
	req.Header.Set("H-Zove-TenantId", tenant)
	req.Header.Set("H-Zove-AppKey", appKey)
	req.Header.Set("H-Zove-UserLevel", signInUserLevel)
}

// parseSignInEnvelope 解学工信封：所有上游接口都返回 {code, message, data}。
func parseSignInEnvelope(status int, raw []byte) (json.RawMessage, error) {
	var env struct {
		Code    string          `json:"code"`
		Message string          `json:"message"`
		Data    json.RawMessage `json:"data"`
	}
	parseErr := json.Unmarshal(raw, &env)
	if status == http.StatusUnauthorized || (parseErr == nil && env.Code == "401") {
		return nil, fmt.Errorf("%w：HTTP %d %s", ErrUpstreamAuth, status, strings.TrimSpace(env.Message))
	}
	if parseErr != nil {
		if status != http.StatusOK {
			return nil, &UpstreamError{Status: status, Code: fmt.Sprintf("HTTP_%d", status), Message: "上游返回非 JSON 响应"}
		}
		return nil, fmt.Errorf("xsgz: sign-in 响应解析失败：%w", parseErr)
	}
	if status != http.StatusOK {
		return nil, &UpstreamError{Status: status, Code: env.Code, Message: env.Message}
	}
	if env.Code != "0" {
		return nil, &UpstreamError{Status: status, Code: env.Code, Message: env.Message}
	}
	return env.Data, nil
}

func decodeRawArray(data json.RawMessage) ([]json.RawMessage, error) {
	if len(data) == 0 || string(data) == "null" {
		return []json.RawMessage{}, nil
	}
	var arr []json.RawMessage
	if err := json.Unmarshal(data, &arr); err != nil {
		return nil, fmt.Errorf("xsgz: 期望数组响应，实际解析失败：%w", err)
	}
	if arr == nil {
		arr = []json.RawMessage{}
	}
	return arr, nil
}

// validSignUUID 校验任务 uuid（会拼进 URL 路径/查询串，只允许安全字符）。
func validSignUUID(s string) bool {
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

// escapeQuotes 处理 multipart 文件名里的引号/反斜杠，防止破坏头部语法。
func escapeQuotes(s string) string {
	s = strings.ReplaceAll(s, `\`, `\\`)
	s = strings.ReplaceAll(s, `"`, `\"`)
	return s
}
