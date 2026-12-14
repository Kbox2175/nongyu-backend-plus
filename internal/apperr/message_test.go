package apperr_test

// 「响应里的 message 干净、不带错误码前缀」的守护测试（2026-12-14）。
//
// 背景：err.Error() 的格式是「code: message」，那是给日志排查用的。
// 早先 WriteGin 与 WS 的 sendFrameError 都直接拿 err.Error() 当响应 message，
// 于是客户端收到
//
//	{"code":"self_send_forbidden","message":"self_send_forbidden: 不能添加自己为好友"}
//
// —— code 与 message 里重复了一遍机器码，且 message 本应是能直接展示给用户的话。

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"nongyu-backend-plus/internal/apperr"
)

func init() { gin.SetMode(gin.TestMode) }

// MessageOf 取出的提示语不带错误码前缀。
func TestMessageOf_StripsCodePrefix(t *testing.T) {
	e := apperr.Errorf(apperr.CodeSelfSendForbidden, "不能添加自己为好友")

	msg, ok := apperr.MessageOf(e)
	if !ok {
		t.Fatal("领域错误应能取出 message")
	}
	if msg != "不能添加自己为好友" {
		t.Fatalf("message 应干净，实际 %q", msg)
	}
	// err.Error() 仍保留前缀（日志要用），不受影响。
	if !strings.HasPrefix(e.Error(), "self_send_forbidden: ") {
		t.Fatalf("err.Error() 应保留日志前缀，实际 %q", e.Error())
	}
}

// 包装后的错误也能取出 message。
func TestMessageOf_Wrapped(t *testing.T) {
	base := apperr.Errorf(apperr.CodeNotFound, "对象不存在")
	wrapped := errors.Join(errors.New("上下文"), base)

	msg, ok := apperr.MessageOf(wrapped)
	if !ok || msg != "对象不存在" {
		t.Fatalf("包装后的领域错误应能取出 message，得到 %q %v", msg, ok)
	}
}

// 非领域错误不给 message（否则会把内部细节回显给客户端）。
func TestMessageOf_NonDomain(t *testing.T) {
	if _, ok := apperr.MessageOf(errors.New("connection refused")); ok {
		t.Fatal("非领域错误不该给出 message")
	}
}

// **关键**：WriteGin 的响应 message 不带错误码前缀。
func TestWriteGin_MessageHasNoCodePrefix(t *testing.T) {
	r := gin.New()
	r.GET("/x", func(c *gin.Context) {
		apperr.WriteGin(c, apperr.Errorf(apperr.CodeSelfSendForbidden, "不能添加自己为好友"))
	})
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/x", nil))

	if w.Code != http.StatusBadRequest {
		t.Fatalf("状态码应为 400，实际 %d", w.Code)
	}
	var resp apperr.ErrorResponse
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("解析响应失败：%v", err)
	}
	if resp.Code != string(apperr.CodeSelfSendForbidden) {
		t.Fatalf("code 应为 self_send_forbidden，实际 %q", resp.Code)
	}
	if resp.Message != "不能添加自己为好友" {
		t.Fatalf("message 应干净，实际 %q", resp.Message)
	}
	// 明确断言不含前缀（防止有人改回 err.Error()）。
	if strings.Contains(resp.Message, string(apperr.CodeSelfSendForbidden)) {
		t.Fatalf("message 不该含错误码前缀：%q", resp.Message)
	}
}

// 未归类的内部错误仍返回通用文案、不回显内部细节。
func TestWriteGin_InternalErrorHidesDetail(t *testing.T) {
	r := gin.New()
	r.GET("/x", func(c *gin.Context) {
		apperr.WriteGin(c, errors.New("pq: relation chat_messages does not exist"))
	})
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/x", nil))

	if w.Code != http.StatusInternalServerError {
		t.Fatalf("状态码应为 500，实际 %d", w.Code)
	}
	if strings.Contains(w.Body.String(), "chat_messages") {
		t.Fatalf("内部错误细节不该回显给客户端：%s", w.Body.String())
	}
}
