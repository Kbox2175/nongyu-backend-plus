package release_test

// 断点续传（Range）端点验收 —— 契约 §3.1.1。
//
// 走真实 HTTP，只断言外部可观察行为：状态码、Content-Range、字节范围。
// 与 handler_test.go 同一套路（gin 路由 + 内存对象存储）。

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"

	"nongyu-backend-plus/internal/extras/release"
)

// rangeGet 发一个带 Range 头的 GET。
func rangeGet(r http.Handler, path, rangeHeader string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodGet, path, nil)
	if rangeHeader != "" {
		req.Header.Set("Range", rangeHeader)
	}
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	return w
}

// uploadOne 上传一版（每次调用都新建 router + service）。
func uploadOne(t *testing.T, code int64, payload []byte) (http.Handler, *release.Service) {
	t.Helper()
	r, svc := newReleaseRouter(t)
	if _, err := svc.Upload(context.Background(), release.UploadInput{
		PackBytes: payload, AppID: "com.nongyu.app",
		VersionCode: code, VersionName: "1.0.3",
	}); err != nil {
		t.Fatalf("上传：%v", err)
	}
	return r, svc
}

const packPath = "/releases/android/103/pack?applicationId=com.nongyu.app"

// 无 Range → 200 整包 + Accept-Ranges。
func TestHTTP_PackNoRangeReturns200Full(t *testing.T) {
	payload := []byte("0123456789abcdef")
	r, svc := newReleaseRouter(t)
	if _, err := svc.Upload(context.Background(), release.UploadInput{
		PackBytes: payload, AppID: "com.nongyu.app", VersionCode: 103, VersionName: "1.0.3",
	}); err != nil {
		t.Fatalf("上传：%v", err)
	}

	w := rangeGet(r, packPath, "")
	if w.Code != http.StatusOK {
		t.Fatalf("无 Range 应 200，实际 %d", w.Code)
	}
	if got := w.Header().Get("Accept-Ranges"); got != "bytes" {
		t.Fatalf("应声明 Accept-Ranges: bytes，得到 %q", got)
	}
	if got := w.Header().Get("Content-Length"); got != strconv.Itoa(len(payload)) {
		t.Fatalf("Content-Length 应为 %d，得到 %q", len(payload), got)
	}
	if !bytes.Equal(w.Body.Bytes(), payload) {
		t.Fatalf("整包字节不一致")
	}
	if w.Header().Get("Content-Range") != "" {
		t.Fatalf("200 不应带 Content-Range，得到 %q", w.Header().Get("Content-Range"))
	}
}

// bytes=a-b → 206 + 精确闭区间字节。
func TestHTTP_PackBoundedRangeReturns206(t *testing.T) {
	payload := []byte("0123456789abcdef") // len 16
	r, svc := newReleaseRouter(t)
	if _, err := svc.Upload(context.Background(), release.UploadInput{
		PackBytes: payload, AppID: "com.nongyu.app", VersionCode: 103, VersionName: "1.0.3",
	}); err != nil {
		t.Fatalf("上传：%v", err)
	}

	w := rangeGet(r, packPath, "bytes=4-9")
	if w.Code != http.StatusPartialContent {
		t.Fatalf("应 206，实际 %d body=%s", w.Code, w.Body.String())
	}
	if got, want := w.Header().Get("Content-Range"), "bytes 4-9/16"; got != want {
		t.Fatalf("Content-Range 应为 %q，得到 %q", want, got)
	}
	if got := w.Header().Get("Content-Length"); got != "6" {
		t.Fatalf("Content-Length 应为 6，得到 %q", got)
	}
	if !bytes.Equal(w.Body.Bytes(), payload[4:10]) {
		t.Fatalf("区间字节应为 %q，得到 %q", payload[4:10], w.Body.Bytes())
	}
	// 206 也必须带整包 sha（客户端拼接完再校验）。
	if w.Header().Get(release.SHA256Header) == "" {
		t.Fatalf("206 响应缺少 %s", release.SHA256Header)
	}
}

// bytes=a- → 206 到末尾。
func TestHTTP_PackOpenEndedRange(t *testing.T) {
	payload := []byte("0123456789abcdef")
	r, svc := newReleaseRouter(t)
	if _, err := svc.Upload(context.Background(), release.UploadInput{
		PackBytes: payload, AppID: "com.nongyu.app", VersionCode: 103, VersionName: "1.0.3",
	}); err != nil {
		t.Fatalf("上传：%v", err)
	}

	w := rangeGet(r, packPath, "bytes=10-")
	if w.Code != http.StatusPartialContent {
		t.Fatalf("应 206，实际 %d", w.Code)
	}
	if got, want := w.Header().Get("Content-Range"), "bytes 10-15/16"; got != want {
		t.Fatalf("Content-Range 应为 %q，得到 %q", want, got)
	}
	if !bytes.Equal(w.Body.Bytes(), payload[10:]) {
		t.Fatalf("尾段字节不一致")
	}
}

// bytes=-n → 206 末 n 字节（含 n 超过总长时钳到整包）。
func TestHTTP_PackSuffixRange(t *testing.T) {
	payload := []byte("0123456789abcdef")
	r, svc := newReleaseRouter(t)
	if _, err := svc.Upload(context.Background(), release.UploadInput{
		PackBytes: payload, AppID: "com.nongyu.app", VersionCode: 103, VersionName: "1.0.3",
	}); err != nil {
		t.Fatalf("上传：%v", err)
	}

	w := rangeGet(r, packPath, "bytes=-4")
	if w.Code != http.StatusPartialContent {
		t.Fatalf("应 206，实际 %d", w.Code)
	}
	if got, want := w.Header().Get("Content-Range"), "bytes 12-15/16"; got != want {
		t.Fatalf("Content-Range 应为 %q，得到 %q", want, got)
	}
	if !bytes.Equal(w.Body.Bytes(), payload[12:]) {
		t.Fatalf("末段字节不一致")
	}

	// n 大于总长：钳到整包（等价于 0-(size-1)）。
	w = rangeGet(r, packPath, "bytes=-999")
	if w.Code != http.StatusPartialContent {
		t.Fatalf("应 206，实际 %d", w.Code)
	}
	if got, want := w.Header().Get("Content-Range"), "bytes 0-15/16"; got != want {
		t.Fatalf("Content-Range 应为 %q，得到 %q", want, got)
	}
}

// 起点 ≥ size → 416 + `bytes */size`，无 body。
func TestHTTP_PackUnsatisfiableRangeReturns416(t *testing.T) {
	payload := []byte("0123456789abcdef")
	r, svc := newReleaseRouter(t)
	if _, err := svc.Upload(context.Background(), release.UploadInput{
		PackBytes: payload, AppID: "com.nongyu.app", VersionCode: 103, VersionName: "1.0.3",
	}); err != nil {
		t.Fatalf("上传：%v", err)
	}

	for _, h := range []string{"bytes=16-20", "bytes=99-"} {
		w := rangeGet(r, packPath, h)
		if w.Code != http.StatusRequestedRangeNotSatisfiable {
			t.Fatalf("%s 应 416，实际 %d", h, w.Code)
		}
		if got, want := w.Header().Get("Content-Range"), "bytes */16"; got != want {
			t.Fatalf("%s Content-Range 应为 %q，得到 %q", h, want, got)
		}
		if w.Body.Len() != 0 {
			t.Fatalf("%s 416 不应有 body，得到 %d 字节", h, w.Body.Len())
		}
	}
}

// 非法 / 多区间 / 非 bytes 单位 → 忽略 Range 回 200 整包。
func TestHTTP_PackInvalidRangeFallsBackTo200(t *testing.T) {
	payload := []byte("0123456789abcdef")
	r, svc := newReleaseRouter(t)
	if _, err := svc.Upload(context.Background(), release.UploadInput{
		PackBytes: payload, AppID: "com.nongyu.app", VersionCode: 103, VersionName: "1.0.3",
	}); err != nil {
		t.Fatalf("上传：%v", err)
	}

	for _, h := range []string{
		"bytes=0-1,3-4", // 多区间
		"items=0-1",     // 非 bytes 单位
		"bytes=abc-def", // 数字非法
		"bytes=5-1",     // end < start
		"bytes=",        // 空
		"garbage",       // 无 -
	} {
		w := rangeGet(r, packPath, h)
		if w.Code != http.StatusOK {
			t.Fatalf("%s 应回退 200 整包，实际 %d", h, w.Code)
		}
		if !bytes.Equal(w.Body.Bytes(), payload) {
			t.Fatalf("%s 回退时字节应完整", h)
		}
	}
}
