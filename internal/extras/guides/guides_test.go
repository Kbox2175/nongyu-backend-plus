package guides

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"nongyu-backend-plus/internal/apperr"
)

func newSvc() (*Service, *MemoryRepo) {
	repo := NewMemoryRepo()
	svc := New(repo).WithClock(func() time.Time { return time.Date(2026, 12, 17, 12, 0, 0, 0, time.UTC) })
	return svc, repo
}

// sampleGuide 是契约里那份示例的样子。
func sampleGuide() *Guide {
	s := true
	return &Guide{
		GuideKey:   "timetable_intro",
		Version:    1,
		Enabled:    true,
		TargetPage: "timetable",
		Skippable:  &s,
		Steps: []Step{{
			StepID:     "step_1",
			TargetPage: "timetable",
			Mask: &Mask{
				Enabled:   boolPtr(true),
				DimAlpha:  floatPtr(0.55),
				Shape:     "rounded_rect",
				CornerDp:  intPtr(14),
				PaddingDp: intPtr(6),
			},
			MaskClickable:   boolPtr(false),
			TargetClickable: boolPtr(true),
			Spotlight: &Spotlight{
				AnchorKey: "timetable.add_btn",
				Rect:      &Rect{X: 0.85, Y: 0.05, W: 0.1, H: 0.05},
			},
			Text: "点击右上角 + 号可以手动添加自定义日程",
			TextBox: TextBox{
				Placement: "below", OffsetX: 0, OffsetY: 12, WidthDp: 260,
			},
			RequireConfirm: boolPtr(true),
			ConfirmText:    "下一步",
			Skippable:      boolPtr(true),
			Image: &Image{
				URL:      "https://example.com/guide_add.png",
				Position: "above_text", WidthDp: 180, HeightDp: 110,
			},
		}},
	}
}

func boolPtr(b bool) *bool        { return &b }
func floatPtr(f float64) *float64 { return &f }
func intPtr(i int) *int           { return &i }

func TestGetGuide(t *testing.T) {
	svc, _ := newSvc()
	ctx := context.Background()
	if err := svc.Upsert(ctx, sampleGuide()); err != nil {
		t.Fatalf("Upsert 失败: %v", err)
	}
	g, err := svc.Get(ctx, "timetable_intro")
	if err != nil {
		t.Fatalf("Get 失败: %v", err)
	}
	if g.GuideKey != "timetable_intro" || g.Version != 1 || !g.Enabled {
		t.Fatalf("配置字段不对: %+v", g)
	}
	if len(g.Steps) != 1 || g.Steps[0].StepID != "step_1" {
		t.Fatalf("steps 不对: %+v", g.Steps)
	}
}

func TestGetNotFound(t *testing.T) {
	svc, _ := newSvc()
	_, err := svc.Get(context.Background(), "no_such_guide")
	if err == nil {
		t.Fatal("不存在的 guide 应该报错")
	}
	if !errors.Is(err, ErrNotFound) {
		t.Fatalf("应返回 ErrNotFound，实际 %v", err)
	}
	code, _ := apperr.CodeOf(err)
	if code != apperr.CodeNotFound {
		t.Fatalf("错误码应为 %s，实际 %s", apperr.CodeNotFound, code)
	}
}

func TestInvalidKeyTreatedAsNotFound(t *testing.T) {
	svc, _ := newSvc()
	_, err := svc.Get(context.Background(), "bad key!")
	if !errors.Is(err, ErrNotFound) {
		t.Fatalf("非法 key 应返回 ErrNotFound，实际 %v", err)
	}
}

func TestMarkSeenAndVersion(t *testing.T) {
	svc, _ := newSvc()
	ctx := context.Background()
	if err := svc.Upsert(ctx, sampleGuide()); err != nil {
		t.Fatalf("Upsert 失败: %v", err)
	}
	if err := svc.MarkSeen(ctx, 570, "timetable_intro", SeenRequest{Version: 1, Skipped: false}); err != nil {
		t.Fatalf("MarkSeen 失败: %v", err)
	}
	v, err := svc.SeenVersion(ctx, 570, "timetable_intro")
	if err != nil || v != 1 {
		t.Fatalf("SeenVersion 应为 1，实际 %d (err=%v)", v, err)
	}
}

// TestMarkSeenNoVersionRegression 验证「已见版本不倒退」。
//
// 实现上见 version 相同只更新 skipped，不会把更大的版本覆盖成小的。
func TestMarkSeenNoVersionRegression(t *testing.T) {
	svc, repo := newSvc()
	ctx := context.Background()
	if err := svc.Upsert(ctx, sampleGuide()); err != nil {
		t.Fatalf("Upsert 失败: %v", err)
	}
	// 直接往仓储里写入更高版本（模拟配置升级过、用户旧设备上报低版本）
	if err := repo.MarkSeen(ctx, 1, "timetable_intro", 3, false); err != nil {
		t.Fatalf("MarkSeen 失败: %v", err)
	}
	if err := repo.MarkSeen(ctx, 1, "timetable_intro", 1, true); err != nil {
		t.Fatalf("MarkSeen 失败: %v", err)
	}
	v, err := repo.SeenVersion(ctx, 1, "timetable_intro")
	if err != nil {
		t.Fatalf("SeenVersion 失败: %v", err)
	}
	if v != 3 {
		t.Fatalf("已见版本不应倒退：期望 3，实际 %d", v)
	}
}

// TestMarkSeenRejectsFutureVersion 验证上报版本不能超过配置当前版本。
func TestMarkSeenRejectsFutureVersion(t *testing.T) {
	svc, _ := newSvc()
	ctx := context.Background()
	if err := svc.Upsert(ctx, sampleGuide()); err != nil {
		t.Fatalf("Upsert 失败: %v", err)
	}
	err := svc.MarkSeen(ctx, 570, "timetable_intro", SeenRequest{Version: 5})
	if err == nil {
		t.Fatal("版本高于配置应报错")
	}
	code, _ := apperr.CodeOf(err)
	if code != apperr.CodeValidationFailed {
		t.Fatalf("错误码应为 validation_failed，实际 %s", code)
	}
}

// TestMarkSeenRequiresUser 验证无用户身份被拒。
func TestMarkSeenRequiresUser(t *testing.T) {
	svc, _ := newSvc()
	ctx := context.Background()
	_ = svc.Upsert(ctx, sampleGuide())
	err := svc.MarkSeen(ctx, 0, "timetable_intro", SeenRequest{Version: 1})
	if err == nil {
		t.Fatal("无用户应报错")
	}
	code, _ := apperr.CodeOf(err)
	if code != apperr.CodeUnauthorized {
		t.Fatalf("错误码应为 unauthorized，实际 %s", code)
	}
}

// TestValidateStepsErrors 覆盖各类结构不合法。
func TestValidateStepsErrors(t *testing.T) {
	cases := []struct {
		name  string
		steps []Step
		want  string
	}{
		{"空 steps", nil, "steps 不能为空"},
		{"缺 stepId", []Step{{Text: "x", TextBox: TextBox{Placement: "below"}}}, "缺少 stepId"},
		{"重复 stepId", []Step{
			{StepID: "s1", Text: "x", TextBox: TextBox{Placement: "below"}},
			{StepID: "s1", Text: "y", TextBox: TextBox{Placement: "below"}},
		}, "stepId 重复"},
		{"缺 text", []Step{{StepID: "s1", TextBox: TextBox{Placement: "below"}}}, "缺少 text"},
		{"缺 placement", []Step{{StepID: "s1", Text: "x"}}, "缺少 textBox.placement"},
		{"非法 placement", []Step{{StepID: "s1", Text: "x", TextBox: TextBox{Placement: "diagonal"}}}, "textBox.placement 非法"},
		{"非法 mask.shape", []Step{{StepID: "s1", Text: "x",
			TextBox: TextBox{Placement: "below"},
			Mask:    &Mask{Shape: "tri"}}}, "mask.shape 非法"},
		{"开启遮挡但无 spotlight", []Step{{StepID: "s1", Text: "x",
			TextBox: TextBox{Placement: "below"},
			Mask:    &Mask{}}}, "缺少 spotlight"},
		{"spotlight 既无 anchor 也无 rect", []Step{{StepID: "s1", Text: "x",
			TextBox:   TextBox{Placement: "below"},
			Mask:      &Mask{},
			Spotlight: &Spotlight{}}}, "既无 anchorKey 也无 rect"},
		{"image 缺 url", []Step{{StepID: "s1", Text: "x",
			TextBox: TextBox{Placement: "below"},
			Image:   &Image{}}}, "image.url 不能为空"},
	}
	for _, c := range cases {
		err := validateSteps(c.steps)
		if err == nil {
			t.Fatalf("%s: 应报错", c.name)
		}
		if !strings.Contains(err.Error(), c.want) {
			t.Fatalf("%s: 期望包含 %q，实际 %v", c.name, c.want, err)
		}
	}
}

// TestValidateKey 覆盖 key 校验。
func TestValidateKey(t *testing.T) {
	for _, good := range []string{"timetable_intro", "explore_intro", "a", "abc-123_X"} {
		if err := ValidateKey(good); err != nil {
			t.Fatalf("%q 应合法: %v", good, err)
		}
	}
	for _, bad := range []string{"", "a b", "a/b", "a%b", strings.Repeat("a", MaxKeyLen+1)} {
		if err := ValidateKey(bad); err == nil {
			t.Fatalf("%q 应不合法", bad)
		}
	}
}

// TestStepsRoundTripJSON 验证 JSON 序列化/反序列化后字段不丢。
func TestStepsRoundTripJSON(t *testing.T) {
	g := sampleGuide()
	b, err := json.Marshal(g)
	if err != nil {
		t.Fatalf("marshal 失败: %v", err)
	}
	var out Guide
	if err := json.Unmarshal(b, &out); err != nil {
		t.Fatalf("unmarshal 失败: %v", err)
	}
	steps, err := ParseSteps([]byte(mustJSON(t, out.Steps)))
	if err != nil {
		t.Fatalf("ParseSteps 失败: %v", err)
	}
	st := steps[0]
	if st.Spotlight == nil || st.Spotlight.Rect == nil || st.Spotlight.Rect.X != 0.85 {
		t.Fatalf("spotlight 丢了: %+v", st.Spotlight)
	}
	if st.TextBox.Placement != "below" || st.TextBox.WidthDp != 260 {
		t.Fatalf("textBox 丢了: %+v", st.TextBox)
	}
	if st.Image == nil || st.Image.Position != "above_text" || st.Image.WidthDp != 180 {
		t.Fatalf("image 丢了: %+v", st.Image)
	}
}

func mustJSON(t *testing.T, v any) []byte {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatalf("marshal 失败: %v", err)
	}
	return b
}

// ---- HTTP handler 层 ----

func newTestRouter(svc *Service, uid int64) *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	RegisterSession(r, svc, func(c *gin.Context) (int64, bool) {
		if uid <= 0 {
			return 0, false
		}
		return uid, true
	})
	return r
}

func TestHandlerGetGuide(t *testing.T) {
	svc, _ := newSvc()
	_ = svc.Upsert(context.Background(), sampleGuide())
	r := newTestRouter(svc, 570)

	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/guides/timetable_intro", nil)
	r.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("应 200，实际 %d: %s", w.Code, w.Body.String())
	}
	var g Guide
	if err := json.Unmarshal(w.Body.Bytes(), &g); err != nil {
		t.Fatalf("响应不是合法 JSON: %v", err)
	}
	if g.GuideKey != "timetable_intro" || g.Version != 1 {
		t.Fatalf("响应字段不对: %+v", g)
	}
}

func TestHandlerGetNotFound(t *testing.T) {
	svc, _ := newSvc()
	r := newTestRouter(svc, 570)
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/guides/missing", nil)
	r.ServeHTTP(w, req)
	if w.Code != http.StatusNotFound {
		t.Fatalf("应 404，实际 %d", w.Code)
	}
	var er errorResponse
	_ = json.Unmarshal(w.Body.Bytes(), &er)
	if er.Code != "not_found" {
		t.Fatalf("错误码应为 not_found，实际 %q", er.Code)
	}
}

func TestHandlerRequiresAuth(t *testing.T) {
	svc, _ := newSvc()
	r := newTestRouter(svc, 0) // 未认证
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/guides/timetable_intro", nil)
	r.ServeHTTP(w, req)
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("未认证应 401，实际 %d", w.Code)
	}
}

func TestHandlerMarkSeen(t *testing.T) {
	svc, _ := newSvc()
	_ = svc.Upsert(context.Background(), sampleGuide())
	r := newTestRouter(svc, 570)

	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/guides/timetable_intro/seen",
		strings.NewReader(`{"version":1,"skipped":false}`))
	req.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("应 200，实际 %d: %s", w.Code, w.Body.String())
	}
	if !strings.Contains(w.Body.String(), `"status":"ok"`) {
		t.Fatalf("响应应含 status ok，实际 %s", w.Body.String())
	}
}

func TestHandlerMarkSeenBadVersion(t *testing.T) {
	svc, _ := newSvc()
	_ = svc.Upsert(context.Background(), sampleGuide())
	r := newTestRouter(svc, 570)
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/guides/timetable_intro/seen",
		strings.NewReader(`{"version":0}`))
	req.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(w, req)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("version 0 应 400，实际 %d", w.Code)
	}
}

// errorResponse 用于解析 handler 的错误体。
type errorResponse struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}
