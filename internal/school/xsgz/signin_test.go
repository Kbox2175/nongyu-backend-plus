package xsgz

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"nongyu-backend-plus/internal/school"
)

// ── 测试用的假 HTTPDoer ───────────────────────────────────────────────

type stubReq struct {
	method string
	url    string
	header http.Header
	body   []byte
}

type stubDoer struct {
	mu      sync.Mutex
	reqs    []stubReq
	respond func(req *http.Request, body []byte) (int, string)
}

func (d *stubDoer) Do(_ context.Context, req *http.Request) (*http.Response, error) {
	var body []byte
	if req.Body != nil {
		body, _ = io.ReadAll(req.Body)
	}
	d.mu.Lock()
	d.reqs = append(d.reqs, stubReq{
		method: req.Method,
		url:    req.URL.String(),
		header: req.Header.Clone(),
		body:   body,
	})
	d.mu.Unlock()
	status, respBody := d.respond(req, body)
	return &http.Response{
		StatusCode: status,
		Header:     make(http.Header),
		Body:       io.NopCloser(strings.NewReader(respBody)),
	}, nil
}

func (d *stubDoer) last() stubReq {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.reqs[len(d.reqs)-1]
}

func (d *stubDoer) count() int {
	d.mu.Lock()
	defer d.mu.Unlock()
	return len(d.reqs)
}

const testSignUUID = "9d9b4500658e4bea854ef221a75f06ef"

// ── 低层客户端测试 ───────────────────────────────────────────────────

func TestSignTaskList_SendsMobileSubAppHeaders(t *testing.T) {
	d := &stubDoer{respond: func(*http.Request, []byte) (int, string) {
		return 200, `{"code":"0","message":"操作成功","data":[{"uuid":"` + testSignUUID + `","taskName":"周点名","state":"NO"}]}`
	}}
	tasks, err := SignTaskList(context.Background(), d, "https://xsgz.sicau.edu.cn", "token-123")
	if err != nil {
		t.Fatalf("SignTaskList: %v", err)
	}
	if len(tasks) != 1 {
		t.Fatalf("应返回 1 个任务，实际 %d", len(tasks))
	}
	r := d.last()
	if r.method != http.MethodGet || !strings.HasSuffix(r.url, "/gateway/zovecenter-saip-xg-app-sign-in/mob/task-rule/my-task") {
		t.Fatalf("请求不是预期的移动端列表接口：%s %s", r.method, r.url)
	}
	want := map[string]string{
		"H-Zove-Token":      "token-123",
		"H-Zove-Source":     "30100",
		"H-Zove-ClientType": "1",
		"H-Zove-TenantId":   "XG",
		"H-Zove-AppKey":     "zovecenter-saip-xg-app-sign-in",
		"H-Zove-UserLevel":  "XS",
	}
	for k, v := range want {
		if got := r.header.Get(k); got != v {
			t.Errorf("请求头 %s = %q，期望 %q", k, got, v)
		}
	}
}

func TestSignTaskDetailAndLocations_UseExpectedPaths(t *testing.T) {
	d := &stubDoer{respond: func(req *http.Request, _ []byte) (int, string) {
		switch {
		case strings.Contains(req.URL.Path, "/task-rule/my-task"):
			return 200, `{"code":"0","data":[{"uuid":"` + testSignUUID + `","taskName":"周点名"}]}`
		case strings.Contains(req.URL.Path, "/task-location/list/"):
			return 200, `{"code":"0","data":[{"taskLocationUuid":"loc-1","locationName":"雅安校区"}]}`
		default:
			return 404, `{"code":"404","message":"not found"}`
		}
	}}
	task, err := SignTaskDetail(context.Background(), d, "https://xsgz.sicau.edu.cn", "tok", testSignUUID)
	if err != nil {
		t.Fatalf("SignTaskDetail: %v", err)
	}
	if !strings.Contains(string(task), testSignUUID) {
		t.Fatalf("详情返回不对：%s", task)
	}
	locReq := d.last()
	if !strings.Contains(locReq.url, "uuid="+testSignUUID) {
		t.Fatalf("详情查询串应带 uuid：%s", locReq.url)
	}
	locs, err := SignTaskLocations(context.Background(), d, "https://xsgz.sicau.edu.cn", "tok", testSignUUID)
	if err != nil {
		t.Fatalf("SignTaskLocations: %v", err)
	}
	if len(locs) != 1 {
		t.Fatalf("应返回 1 个地点，实际 %d", len(locs))
	}
	if !strings.HasSuffix(d.last().url, "/gateway/zovecenter-saip-xg-app-sign-in/mob/task-location/list/"+testSignUUID) {
		t.Fatalf("地点接口路径不对：%s", d.last().url)
	}
}

func TestSignTaskDetailAndLocations_RejectBadUUIDBeforeOutbound(t *testing.T) {
	d := &stubDoer{respond: func(*http.Request, []byte) (int, string) { return 200, `{"code":"0","data":[]}` }}
	if _, err := SignTaskDetail(context.Background(), d, "", "tok", "../../etc/passwd"); err == nil {
		t.Fatal("非法 uuid 必须被拒绝")
	}
	if _, err := SignTaskLocations(context.Background(), d, "", "tok", "a/b"); err == nil {
		t.Fatal("非法 uuid 必须被拒绝")
	}
	if d.count() != 0 {
		t.Fatalf("非法 uuid 不得出站，实际 %d 次", d.count())
	}
}

func TestSignInSubmit_PostsJSONBody(t *testing.T) {
	body := []byte(`{"taskUuid":"` + testSignUUID + `","signInType":"LOCATION","latitude":"29.9","longitude":"102.9","taskLocationUuid":"loc-1","signInOutRange":0,"signInAddress":"雅安"}`)
	d := &stubDoer{respond: func(*http.Request, []byte) (int, string) {
		return 200, `{"code":"0","message":"操作成功","data":null}`
	}}
	if _, err := SignInSubmit(context.Background(), d, "https://xsgz.sicau.edu.cn", "tok", body); err != nil {
		t.Fatalf("SignInSubmit: %v", err)
	}
	r := d.last()
	if r.method != http.MethodPost || !strings.HasSuffix(r.url, "/gateway/zovecenter-saip-xg-app-sign-in/mob/task-record/my-sign-in") {
		t.Fatalf("签到请求不对：%s %s", r.method, r.url)
	}
	if r.header.Get("Content-Type") != "application/json" {
		t.Fatalf("Content-Type 应为 application/json，实际 %q", r.header.Get("Content-Type"))
	}
	if string(r.body) != string(body) {
		t.Fatalf("请求体应原样转发，实际 %s", r.body)
	}
}

func TestUploadSignAttachment_UsesAggMobMultipart(t *testing.T) {
	d := &stubDoer{respond: func(*http.Request, []byte) (int, string) {
		return 200, `{"code":"0","message":"操作成功","data":{"fileId":"f1"}}`
	}}
	if _, err := UploadSignAttachment(context.Background(), d, "https://xsgz.sicau.edu.cn", "tok", "group-1", "photo.jpg", []byte("jpeg-bytes")); err != nil {
		t.Fatalf("UploadSignAttachment: %v", err)
	}
	r := d.last()
	if !strings.HasSuffix(r.url, "/gateway/xg-agg-mob/biz-common/protected-file-upload") {
		t.Fatalf("上传接口路径不对：%s", r.url)
	}
	if r.header.Get("H-Zove-AppKey") != "zovecenter-saip-xg-agg-mob" || r.header.Get("H-Zove-TenantId") != "xg" {
		t.Fatalf("上传网关的 AppKey/TenantId 不对：%v", r.header)
	}
	mediaType, params, err := mime.ParseMediaType(r.header.Get("Content-Type"))
	if err != nil || mediaType != "multipart/form-data" {
		t.Fatalf("上传 Content-Type 应是 multipart/form-data，实际 %q（%v）", r.header.Get("Content-Type"), err)
	}
	mr := multipart.NewReader(strings.NewReader(string(r.body)), params["boundary"])
	foundFile, foundGroup := false, false
	for {
		p, err := mr.NextPart()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			t.Fatalf("解析 multipart 失败：%v", err)
		}
		data, _ := io.ReadAll(p)
		switch p.FormName() {
		case "files":
			foundFile = true
			if string(data) != "jpeg-bytes" {
				t.Fatalf("文件内容不符：%q", data)
			}
		case "groupId":
			foundGroup = true
			if string(data) != "group-1" {
				t.Fatalf("groupId 不符：%q", data)
			}
		}
	}
	if !foundFile || !foundGroup {
		t.Fatalf("multipart 应包含 files 与 groupId，实际 file=%v group=%v", foundFile, foundGroup)
	}
}

func TestSignInEnvelope_ErrorClassification(t *testing.T) {
	// 401 → ErrUpstreamAuth（调用方换 token 重试）
	d := &stubDoer{respond: func(*http.Request, []byte) (int, string) {
		return 401, `{"code":"401","message":"用户身份验证失败"}`
	}}
	_, err := SignTaskList(context.Background(), d, "https://xsgz.sicau.edu.cn", "tok")
	if !errors.Is(err, ErrUpstreamAuth) {
		t.Fatalf("HTTP 401 应映射为 ErrUpstreamAuth，实际 %v", err)
	}
	// 业务非 0 → UpstreamError，保留可读 message
	d2 := &stubDoer{respond: func(*http.Request, []byte) (int, string) {
		return 200, `{"code":"10001","message":"不在签到范围内"}`
	}}
	_, err = SignInSubmit(context.Background(), d2, "https://xsgz.sicau.edu.cn", "tok", []byte(`{}`))
	var ue *UpstreamError
	if !errors.As(err, &ue) || ue.Message != "不在签到范围内" {
		t.Fatalf("业务码非 0 应映射为 UpstreamError，实际 %v", err)
	}
}

// ── Service：token 缓存与 401 重试 ──────────────────────────────────────

type stubTokenSource struct {
	mu    sync.Mutex
	calls int
	toks  []string
	err   error
}

func (s *stubTokenSource) Token(context.Context, string) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.calls++
	if s.err != nil {
		return "", s.err
	}
	if len(s.toks) == 0 {
		return "tok", nil
	}
	t := s.toks[0]
	if len(s.toks) > 1 {
		s.toks = s.toks[1:]
	}
	return t, nil
}

func (s *stubTokenSource) callCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.calls
}

func TestSignTaskService_CachesTokenAndRetriesOnceOn401(t *testing.T) {
	toks := &stubTokenSource{toks: []string{"tok-1", "tok-2"}}
	now := time.Date(2026, 12, 22, 10, 0, 0, 0, time.Local)
	var calls int
	d := &stubDoer{respond: func(req *http.Request, _ []byte) (int, string) {
		calls++
		if req.Header.Get("H-Zove-Token") == "tok-1" {
			return 401, `{"code":"401","message":"用户身份验证失败"}`
		}
		return 200, `{"code":"0","data":[]}`
	}}
	svc, err := NewSignTaskService(SignTaskServiceOptions{
		Doer:     d,
		Tokens:   toks,
		BaseURL:  "https://xsgz.sicau.edu.cn",
		TokenTTL: 10 * time.Minute,
		Now:      func() time.Time { return now },
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.MyTasks(context.Background(), "u-1"); err != nil {
		t.Fatalf("首次调用应在换 token 重试后成功：%v", err)
	}
	if calls != 2 {
		t.Fatalf("应 401 后重试一次，实际发出 %d 次请求", calls)
	}
	if toks.callCount() != 2 {
		t.Fatalf("应换两次 token（初始 + 401 后），实际 %d 次", toks.callCount())
	}
	// 之后同一时间窗内再调：命中缓存，不再换 token。
	if _, err := svc.MyTasks(context.Background(), "u-1"); err != nil {
		t.Fatal(err)
	}
	if toks.callCount() != 2 {
		t.Fatalf("token 命中缓存不应再换，实际 %d 次", toks.callCount())
	}
}

func TestSignTaskService_TokenSourceErrorReturnsSchoolAuth(t *testing.T) {
	d := &stubDoer{respond: func(*http.Request, []byte) (int, string) { return 200, `{"code":"0","data":[]}` }}
	svc, _ := NewSignTaskService(SignTaskServiceOptions{
		Doer:   d,
		Tokens: &stubTokenSource{err: ErrSchoolAuth},
	})
	if _, err := svc.MyTasks(context.Background(), "u-1"); !errors.Is(err, ErrSchoolAuth) {
		t.Fatalf("应透传 ErrSchoolAuth，实际 %v", err)
	}
}

// ── Handler 测试 ──────────────────────────────────────────────────────

func newSignTaskTestEngine(t *testing.T, svc *SignTaskService) *gin.Engine {
	t.Helper()
	gin.SetMode(gin.TestMode)
	gin.DefaultWriter = io.Discard
	gin.DefaultErrorWriter = io.Discard
	engine := gin.New()
	engine.Use(func(c *gin.Context) {
		if u := c.GetHeader("X-Test-User"); u != "" {
			c.Set(school.CtxUserID, u)
		}
		c.Next()
	})
	RegisterSignTask(engine, svc)
	return engine
}

func newServiceForHandler(t *testing.T, d platformDoer) *SignTaskService {
	t.Helper()
	svc, err := NewSignTaskService(SignTaskServiceOptions{
		Doer:   d,
		Tokens: &stubTokenSource{toks: []string{"tok"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	return svc
}

// platformDoer 是 platform.HTTPDoer 的测试别名（避免在本文件重复 import 一堆东西）。
type platformDoer = interface {
	Do(ctx context.Context, req *http.Request) (*http.Response, error)
}

func TestSignTaskHandler_RequiresAuthAndValidatesParams(t *testing.T) {
	d := &stubDoer{respond: func(*http.Request, []byte) (int, string) { return 200, `{"code":"0","data":[]}` }}
	h := newSignTaskTestEngine(t, newServiceForHandler(t, d))

	// 无身份 → 401 unauthorized
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/school/xsgz/sign-task/my-tasks", nil))
	if w.Code != http.StatusUnauthorized || !strings.Contains(w.Body.String(), `"unauthorized"`) {
		t.Fatalf("无身份应 401 unauthorized，实际 %d %s", w.Code, w.Body.String())
	}

	// detail 缺 uuid → 400 invalid_params
	req := httptest.NewRequest(http.MethodGet, "/school/xsgz/sign-task/detail", nil)
	req.Header.Set("X-Test-User", "u-1")
	w = httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), `"invalid_params"`) {
		t.Fatalf("缺 uuid 应 400 invalid_params，实际 %d %s", w.Code, w.Body.String())
	}

	// sign-in 缺 taskUuid → 400 invalid_params
	req = httptest.NewRequest(http.MethodPost, "/school/xsgz/sign-task/sign-in", strings.NewReader(`{"signInType":"LOCATION"}`))
	req.Header.Set("X-Test-User", "u-1")
	req.Header.Set("Content-Type", "application/json")
	w = httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), `"invalid_params"`) {
		t.Fatalf("缺 taskUuid 应 400 invalid_params，实际 %d %s", w.Code, w.Body.String())
	}
	if d.count() != 0 {
		t.Fatalf("参数校验失败不得出站，实际 %d 次", d.count())
	}
}

func TestSignTaskHandler_MyTasksAndDetail(t *testing.T) {
	d := &stubDoer{respond: func(req *http.Request, _ []byte) (int, string) {
		if strings.Contains(req.URL.Path, "/task-location/list/") {
			return 200, `{"code":"0","data":[{"taskLocationUuid":"loc-1","locationName":"雅安校区","longitude":"102.99","latitude":"29.97","rangeDistance":1000}]}`
		}
		return 200, `{"code":"0","data":[{"uuid":"` + testSignUUID + `","taskName":"2026年秋季学期开学周点名","state":"NO","stateName":"已签到未签退"}]}`
	}}
	h := newSignTaskTestEngine(t, newServiceForHandler(t, d))

	req := httptest.NewRequest(http.MethodGet, "/school/xsgz/sign-task/my-tasks", nil)
	req.Header.Set("X-Test-User", "u-1")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"tasks"`) || !strings.Contains(w.Body.String(), testSignUUID) {
		t.Fatalf("my-tasks 响应不对：%d %s", w.Code, w.Body.String())
	}

	req = httptest.NewRequest(http.MethodGet, "/school/xsgz/sign-task/detail?uuid="+testSignUUID, nil)
	req.Header.Set("X-Test-User", "u-1")
	w = httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("detail 应 200，实际 %d %s", w.Code, w.Body.String())
	}
	var out struct {
		Task      json.RawMessage   `json:"task"`
		Locations []json.RawMessage `json:"locations"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatalf("detail 响应不是合法 JSON：%v", err)
	}
	if len(out.Locations) != 1 || !strings.Contains(string(out.Task), testSignUUID) {
		t.Fatalf("detail 应含 task 与 locations，实际 %s", w.Body.String())
	}
}

func TestSignTaskHandler_SignInSuccessAndUpstreamRejected(t *testing.T) {
	// 成功
	d := &stubDoer{respond: func(*http.Request, []byte) (int, string) {
		return 200, `{"code":"0","message":"操作成功","data":null}`
	}}
	h := newSignTaskTestEngine(t, newServiceForHandler(t, d))
	body := `{"taskUuid":"` + testSignUUID + `","signInType":"LOCATION","latitude":"29.9","longitude":"102.9","taskLocationUuid":"loc-1","signInOutRange":0,"signInAddress":"雅安校区"}`
	req := httptest.NewRequest(http.MethodPost, "/school/xsgz/sign-task/sign-in", strings.NewReader(body))
	req.Header.Set("X-Test-User", "u-1")
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"ok":true`) {
		t.Fatalf("签到成功应 200 ok:true，实际 %d %s", w.Code, w.Body.String())
	}

	// 上游业务拒绝 → 400 sign_rejected，透传可读 message
	d2 := &stubDoer{respond: func(*http.Request, []byte) (int, string) {
		return 200, `{"code":"10001","message":"不在签到范围内"}`
	}}
	h2 := newSignTaskTestEngine(t, newServiceForHandler(t, d2))
	req = httptest.NewRequest(http.MethodPost, "/school/xsgz/sign-task/sign-in", strings.NewReader(body))
	req.Header.Set("X-Test-User", "u-1")
	req.Header.Set("Content-Type", "application/json")
	w = httptest.NewRecorder()
	h2.ServeHTTP(w, req)
	if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), `"sign_rejected"`) || !strings.Contains(w.Body.String(), "不在签到范围内") {
		t.Fatalf("上游拒绝应 400 sign_rejected，实际 %d %s", w.Code, w.Body.String())
	}
}

func TestSignTaskHandler_Upstream401BecomesSchoolAuth(t *testing.T) {
	d := &stubDoer{respond: func(*http.Request, []byte) (int, string) {
		return 401, `{"code":"401","message":"用户身份验证失败"}`
	}}
	// token source 只给固定 token，会连续 2 次 401 → 服务层转成 ErrSchoolAuth。
	h := newSignTaskTestEngine(t, newServiceForHandler(t, d))
	req := httptest.NewRequest(http.MethodGet, "/school/xsgz/sign-task/my-tasks", nil)
	req.Header.Set("X-Test-User", "u-1")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != http.StatusUnauthorized || !strings.Contains(w.Body.String(), `"school_auth_required"`) {
		t.Fatalf("连续 401 应 401 school_auth_required，实际 %d %s", w.Code, w.Body.String())
	}
}

func TestSignTaskHandler_AttachmentUpload(t *testing.T) {
	d := &stubDoer{respond: func(*http.Request, []byte) (int, string) {
		return 200, `{"code":"0","message":"操作成功","data":null}`
	}}
	h := newSignTaskTestEngine(t, newServiceForHandler(t, d))

	var buf strings.Builder
	mw := multipart.NewWriter(&buf)
	_ = mw.WriteField("groupId", "group-123")
	fw, _ := mw.CreateFormFile("file", "photo.jpg")
	_, _ = fw.Write([]byte("jpeg-bytes"))
	_ = mw.Close()

	req := httptest.NewRequest(http.MethodPost, "/school/xsgz/sign-task/attachment", strings.NewReader(buf.String()))
	req.Header.Set("X-Test-User", "u-1")
	req.Header.Set("Content-Type", mw.FormDataContentType())
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"groupId":"group-123"`) {
		t.Fatalf("附件上传应 200 且回 groupId，实际 %d %s", w.Code, w.Body.String())
	}
	if !strings.HasSuffix(d.last().url, "/gateway/xg-agg-mob/biz-common/protected-file-upload") {
		t.Fatalf("应转发到学工上传接口，实际 %s", d.last().url)
	}
}
