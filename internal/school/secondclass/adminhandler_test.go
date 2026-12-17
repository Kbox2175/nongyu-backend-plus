package secondclass

// 管理端公共缓存清理测试。

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
)

func newAdminCacheServer(t *testing.T) (*gin.Engine, *Service, *memCache) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	clock := newFakeClock()
	cache := newMemCache(func() time.Time { return clock.Now() })
	validator, err := NewSchemaValidator()
	if err != nil {
		t.Fatalf("编译 schema 失败: %v", err)
	}
	svc := New(Options{Cache: cache, Schema: validator, Clock: clock})
	engine := gin.New()
	RegisterAdmin(engine, svc)
	return engine, svc, cache
}

// TestAdminInvalidatePublicCache 验证管理端能删公共缓存键。
func TestAdminInvalidatePublicCache(t *testing.T) {
	engine, svc, cache := newAdminCacheServer(t)
	ctx := context.Background()

	// 先塞一条公共缓存
	key := cacheDataKey("", DataTypeCreditRule, nil)
	raw, _ := json.Marshal(cachedEntry{
		Payload:       json.RawMessage(`[]`),
		SchemaVersion: 1,
		FetchedAt:     time.Now(),
	})
	if err := cache.Set(ctx, key, raw, time.Hour); err != nil {
		t.Fatalf("写缓存失败: %v", err)
	}

	// 管理端删
	req := httptest.NewRequest(http.MethodDelete,
		"/admin/secondclass/public-cache/"+string(DataTypeCreditRule), nil)
	w := httptest.NewRecorder()
	engine.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("应 200，实际 %d: %s", w.Code, w.Body.String())
	}
	// 缓存应已删
	got, _ := cache.Get(ctx, key)
	if got != nil {
		t.Fatal("公共缓存应已删除")
	}
	_ = svc
}

// TestAdminInvalidatePrivateRejected 验证管理端不能清私有类（应 400）。
func TestAdminInvalidatePrivateRejected(t *testing.T) {
	engine, _, _ := newAdminCacheServer(t)
	// DataTypeSecondclassCredit 是私有类（shared=false）
	req := httptest.NewRequest(http.MethodDelete,
		"/admin/secondclass/public-cache/"+string(DataTypeSecondclassCredit), nil)
	w := httptest.NewRecorder()
	engine.ServeHTTP(w, req)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("私有类应 400，实际 %d: %s", w.Code, w.Body.String())
	}
	var resp map[string]any
	_ = json.Unmarshal(w.Body.Bytes(), &resp)
	if resp["code"] != "not_shared" {
		t.Fatalf("错误码应为 not_shared，实际 %v", resp["code"])
	}
}

// TestAdminInvalidateUnknownType 验证未知名 400。
func TestAdminInvalidateUnknownType(t *testing.T) {
	engine, _, _ := newAdminCacheServer(t)
	req := httptest.NewRequest(http.MethodDelete,
		"/admin/secondclass/public-cache/nope", nil)
	w := httptest.NewRecorder()
	engine.ServeHTTP(w, req)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("未知名应 400，实际 %d", w.Code)
	}
}

// TestInvalidatePublicCacheRequiresShared 验证 Service 层拒绝私有类。
func TestInvalidatePublicCacheRequiresShared(t *testing.T) {
	_, svc, _ := newAdminCacheServer(t)
	err := svc.InvalidatePublicCache(context.Background(), DataTypeSecondclassCredit, nil)
	if err == nil {
		t.Fatal("私有类应报错")
	}
	if err != ErrNotSharedDataType {
		t.Fatalf("应返回 ErrNotSharedDataType，实际 %v", err)
	}
}
