package release_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"nongyu-backend-plus/internal/extras/release"
	"nongyu-backend-plus/internal/extras/release/store"
	"nongyu-backend-plus/internal/platform"
)

type fakeDiffer struct {
	algo  string
	genFn func(oldBytes, newBytes []byte) []byte
}

func (d *fakeDiffer) Algorithm() string {
	if d.algo != "" {
		return d.algo
	}
	return release.PatchAlgorithmHDiffPatch
}

func (d *fakeDiffer) Diff(_ context.Context, oldPath, newPath, outPath string) error {
	oldB, err := os.ReadFile(oldPath)
	if err != nil {
		return err
	}
	newB, err := os.ReadFile(newPath)
	if err != nil {
		return err
	}
	patchB := d.genFn(oldB, newB)
	return os.WriteFile(outPath, patchB, 0o600)
}

func newPatchTestService(t *testing.T, differ release.PatchDiffer, k int) (*release.Service, *store.ReleaseMemoryRepo, *platform.MemoryObjectStore) {
	t.Helper()
	repo := store.NewReleaseMemoryRepo(func() time.Time { return time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC) })
	obj := platform.NewMemoryObjectStore()
	svc := release.New(release.Options{
		Repo:             repo,
		ObjectStore:      obj,
		Differ:           differ,
		RecentPatchCount: k,
	})
	return svc, repo, obj
}

func TestPatch_AutoGenerateRecentKAndThreshold(t *testing.T) {
	ctx := context.Background()
	differ := &fakeDiffer{
		genFn: func(oldB, newB []byte) []byte {
			// 当旧包标识为 "HUGE" 时，返回 >=65% 体积的补丁，触发阈值跳过。
			if bytes.HasPrefix(oldB, []byte("HUGE")) {
				return bytes.Repeat([]byte("P"), len(newB)*70/100)
			}
			return []byte(fmt.Sprintf("patch(%s->%s)", string(oldB[:4]), string(newB[:4])))
		},
	}
	svc, repo, _ := newPatchTestService(t, differ, 2)
	appID := "com.nongyu.appplus"

	fullBody := bytes.Repeat([]byte("V103"), 25) // 100 bytes
	for _, tc := range []struct {
		code int64
		body []byte
	}{
		{100, bytes.Repeat([]byte("V100"), 25)},
		{101, bytes.Repeat([]byte("HUGE"), 25)},
		{102, bytes.Repeat([]byte("V102"), 25)},
		{103, fullBody},
	} {
		if _, err := svc.Upload(ctx, release.UploadInput{
			PackBytes: tc.body, AppID: appID, VersionCode: tc.code, VersionName: fmt.Sprintf("1.0.%d", tc.code),
		}); err != nil {
			t.Fatalf("Upload v%d 失败：%v", tc.code, err)
		}
	}

	// K=2：只检查了 v102 与 v101；v102 命中补丁，v101 因体积 >=65% 被跳过，v100 超出 K 窗口不生成。
	if _, p, err := svc.LatestWithPatch(ctx, appID, 102); err != nil || p == nil {
		t.Fatalf("v102->v103 应命中补丁，got patch=%v err=%v", p, err)
	}
	if _, p, err := svc.LatestWithPatch(ctx, appID, 101); err != nil || p != nil {
		t.Fatalf("v101->v103 体积超阈值应跳过，got patch=%v err=%v", p, err)
	}
	if _, p, err := svc.LatestWithPatch(ctx, appID, 100); err != nil || p != nil {
		t.Fatalf("v100 超出近期 K=2 窗口不应生成补丁，got patch=%v err=%v", p, err)
	}

	// 再发布 v104：旧目标 (to=103) 的补丁应被清理。
	if _, err := svc.Upload(ctx, release.UploadInput{
		PackBytes: bytes.Repeat([]byte("V104"), 25), AppID: appID, VersionCode: 104, VersionName: "1.0.104",
	}); err != nil {
		t.Fatalf("Upload v104 失败：%v", err)
	}
	if _, err := repo.GetPatch(ctx, appID, 102, 103); err != release.ErrPatchNotFound {
		t.Fatalf("发布 v104 后旧目标补丁 102->103 应已清理，got err=%v", err)
	}
	if _, p, err := svc.LatestWithPatch(ctx, appID, 103); err != nil || p == nil {
		t.Fatalf("v103->v104 应命中新补丁，got patch=%v err=%v", p, err)
	}
}

func TestPatch_HTTPEndpointsAndRangeDownload(t *testing.T) {
	gin.SetMode(gin.TestMode)
	ctx := context.Background()
	svc, _, _ := newPatchTestService(t, nil, 5)
	appID := "com.nongyu.appplus"

	r := gin.New()
	release.RegisterSession(r, svc)
	release.RegisterAdmin(r, svc, func(*gin.Context) (string, bool) { return "admin-1", true })

	fullAPK := bytes.Repeat([]byte("APK11-"), 20) // 120 bytes
	if _, err := svc.Upload(ctx, release.UploadInput{
		PackBytes: bytes.Repeat([]byte("APK10-"), 20), AppID: appID, VersionCode: 10, VersionName: "1.0.10",
	}); err != nil {
		t.Fatal(err)
	}
	v11, err := svc.Upload(ctx, release.UploadInput{
		PackBytes: fullAPK, AppID: appID, VersionCode: 11, VersionName: "1.0.11",
	})
	if err != nil {
		t.Fatal(err)
	}

	// 1. 上传超大补丁（>=65%）应返回 400。
	oversized := bytes.Repeat([]byte("X"), len(fullAPK)*65/100)
	if w := uploadPatchHTTP(t, r, appID, 11, 10, oversized); w.Code != http.StatusBadRequest {
		t.Fatalf("超 65%% 补丁应返回 400，实际 %d body=%s", w.Code, w.Body.String())
	}

	// 2. 上传有效补丁（20 bytes < 65%）。
	patchBytes := []byte("0123456789abcdefghij")
	w := uploadPatchHTTP(t, r, appID, 11, 10, patchBytes)
	if w.Code != http.StatusCreated {
		t.Fatalf("上传有效补丁应返回 201，实际 %d body=%s", w.Code, w.Body.String())
	}

	// 重复上传应返回 409。
	if wDup := uploadPatchHTTP(t, r, appID, 11, 10, patchBytes); wDup.Code != http.StatusConflict {
		t.Fatalf("重复上传补丁应返回 409，实际 %d body=%s", wDup.Code, wDup.Body.String())
	}

	// 3. /latest?currentVersionCode=10 应携带 patch 对象。
	wLatestHit := doHTTP(r, http.MethodGet, "/releases/android/latest?applicationId="+appID+"&currentVersionCode=10")
	if wLatestHit.Code != http.StatusOK {
		t.Fatalf("GET latest 失败：%d body=%s", wLatestHit.Code, wLatestHit.Body.String())
	}
	var latestBody map[string]any
	if err := json.Unmarshal(wLatestHit.Body.Bytes(), &latestBody); err != nil {
		t.Fatal(err)
	}
	patchObj, ok := latestBody["patch"].(map[string]any)
	if !ok || patchObj == nil {
		t.Fatalf("命中补丁时应下发 patch 字段，got=%v", latestBody)
	}
	if patchObj["targetApkSha256"] != v11.SHA256 {
		t.Fatalf("targetApkSha256 不匹配：got=%v want=%s", patchObj["targetApkSha256"], v11.SHA256)
	}
	if patchObj["downloadUrl"] != "/releases/android/11/patches/10" {
		t.Fatalf("downloadUrl 不匹配：got=%v", patchObj["downloadUrl"])
	}

	// 4. /latest?currentVersionCode=9 无补丁应省略 patch 字段（走全量兜底）。
	wLatestMiss := doHTTP(r, http.MethodGet, "/releases/android/latest?applicationId="+appID+"&currentVersionCode=9")
	var missBody map[string]any
	if err := json.Unmarshal(wLatestMiss.Body.Bytes(), &missBody); err != nil {
		t.Fatal(err)
	}
	if _, exists := missBody["patch"]; exists {
		t.Fatalf("未命中补丁时不应下发 patch 字段，got=%v", missBody["patch"])
	}

	// 5. 下载补丁整包并校验响应头 + sha256。
	wDL := doHTTP(r, http.MethodGet, "/releases/android/11/patches/10?applicationId="+appID)
	if wDL.Code != http.StatusOK {
		t.Fatalf("下载补丁失败：%d body=%s", wDL.Code, wDL.Body.String())
	}
	sum := sha256.Sum256(patchBytes)
	wantPatchSHA := hex.EncodeToString(sum[:])
	if got := wDL.Header().Get(release.PatchSHA256Header); got != wantPatchSHA {
		t.Fatalf("PatchSHA256Header 不符：got=%s want=%s", got, wantPatchSHA)
	}
	if got := wDL.Header().Get(release.TargetAPKSHA256Header); got != v11.SHA256 {
		t.Fatalf("TargetAPKSHA256Header 不符：got=%s want=%s", got, v11.SHA256)
	}
	if !bytes.Equal(wDL.Body.Bytes(), patchBytes) {
		t.Fatalf("补丁字节不一致")
	}

	// 6. /latest/patch 支持 Range 断点续传（206）。
	reqRange := httptest.NewRequest(http.MethodGet, "/releases/android/latest/patch?applicationId="+appID+"&fromVersionCode=10", nil)
	reqRange.Header.Set("Range", "bytes=0-3")
	wRange := httptest.NewRecorder()
	r.ServeHTTP(wRange, reqRange)
	if wRange.Code != http.StatusPartialContent {
		t.Fatalf("Range 请求应返回 206，实际 %d", wRange.Code)
	}
	if wRange.Body.String() != "0123" {
		t.Fatalf("Range 内容应为 0123，实际 %q", wRange.Body.String())
	}

	// 7. 删除版本 v11 时应连带清理补丁。
	wDel := doHTTP(r, http.MethodDelete, "/admin/releases/11?applicationId="+appID)
	if wDel.Code != http.StatusOK {
		t.Fatalf("删除版本失败：%d body=%s", wDel.Code, wDel.Body.String())
	}
	wAfterDel := doHTTP(r, http.MethodGet, "/releases/android/11/patches/10?applicationId="+appID)
	if wAfterDel.Code != http.StatusNotFound {
		t.Fatalf("删除版本后补丁应返回 404，实际 %d", wAfterDel.Code)
	}
}

func uploadPatchHTTP(t *testing.T, r http.Handler, appID string, toCode, fromCode int64, body []byte) *httptest.ResponseRecorder {
	t.Helper()
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	_ = mw.WriteField("applicationId", appID)
	_ = mw.WriteField("fromVersionCode", strconv.FormatInt(fromCode, 10))
	fw, err := mw.CreateFormFile("file", filepath.Base("update.patch"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := io.Copy(fw, bytes.NewReader(body)); err != nil {
		t.Fatal(err)
	}
	_ = mw.Close()

	req := httptest.NewRequest(http.MethodPost, fmt.Sprintf("/admin/releases/%d/patches", toCode), &buf)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	return w
}

func doHTTP(r http.Handler, method, path string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	return w
}
