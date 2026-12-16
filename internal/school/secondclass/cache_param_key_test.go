package secondclass

// 参数进缓存键的验收测试（方案 B）。
//
// 背景：shared=true 的 dataType（actMemberList / actEvalList / actTriviaList /
// actStatus / firstReviewPerson / groupSearchList / userSearchList）存的是同一份
// 公共数据——所有查看者看到的内容一样，shared 标记本身没有错。真正的碰撞维度是
// **请求参数**（actId / page / 搜索关键字等）：缓存键 `public:<dt>` 里不含参数，
// 于是甲活动的成员名单会被乙活动命中。
//
// 修法：把参数压成键的一段后缀（见 cacheDataKey / cacheParamsSegment）。
// 这里从 HTTP seam 锁定可见行为：不同参数各存各的、同参数不同顺序同键、
// 无参类型键不变、未声明参数与必填缺失一律 400。

import (
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
)

// submitFor 往某个 (dataType, params) 回传一份最小合法 payload。
// actDetail / actStatus 的 schema 允许 payload=null，最小 payload 即可通过校验。
func submitFor(t *testing.T, engine *gin.Engine, dt, query string) {
	t.Helper()
	body := `{"schemaVersion":1,"payload":null}`
	res := doJSON(t, engine, http.MethodPost, cachePath+dt+query, body)
	if res.status != http.StatusOK {
		t.Fatalf("回传 %s%s 应 200，实际 %d: %s", dt, query, res.status, res.raw)
	}
}

// TestCache_ParamsIsolateSharedType：同一个 shared dataType、不同 actId，
// 各存各的缓存——甲活动的名单不会串给乙活动。
func TestCache_ParamsIsolateSharedType(t *testing.T) {
	engine, _, _, _ := newCacheTestServer(t, "u-1")
	const dt = "actMemberList"

	// 只用必填参数 actId，page 缺省。
	submitFor(t, engine, dt, "?actId=act-A")
	submitFor(t, engine, dt, "?actId=act-B")

	// 两个活动各自命中，互不串。
	for _, actID := range []string{"act-A", "act-B"} {
		res := doJSON(t, engine, http.MethodGet, cachePath+dt+"?actId="+actID, "")
		if res.status != http.StatusOK || res.body["code"] != nil {
			t.Errorf("actId=%s 应命中缓存，实际 %d: %s", actID, res.status, res.raw)
		}
	}

	// 没回传过的活动必须仍是未命中（证明键里真有 actId）。
	miss := doJSON(t, engine, http.MethodGet, cachePath+dt+"?actId=act-C", "")
	if miss.body["code"] != "cache_miss" {
		t.Errorf("未回传的 actId 应未命中，实际 %s", miss.raw)
	}
}

// TestCache_ParamsInKeySoDifferentPagesDontCollide：同活动不同页各占一个键。
func TestCache_ParamsInKeySoDifferentPagesDontCollide(t *testing.T) {
	engine, _, cache, _ := newCacheTestServer(t, "u-1")
	const dt = "actEvalList"

	submitFor(t, engine, dt, "?actId=act-A&page=1")

	// 第 2 页没回传过 → 未命中；第 1 页命中。
	if p2 := doJSON(t, engine, http.MethodGet, cachePath+dt+"?actId=act-A&page=2", ""); p2.body["code"] != "cache_miss" {
		t.Errorf("page=2 应未命中（键含 page），实际 %s", p2.raw)
	}
	if p1 := doJSON(t, engine, http.MethodGet, cachePath+dt+"?actId=act-A&page=1", ""); p1.body["code"] != nil {
		t.Errorf("page=1 应命中，实际 %s", p1.raw)
	}

	// 键里只该有 1 个数据键（只回传了 page=1）。
	cache.mu.Lock()
	n := len(cache.data)
	cache.mu.Unlock()
	if n != 1 {
		t.Errorf("应只有 1 个键（只回传了 page=1），实际 %d", n)
	}
}

// TestCache_ParamOrderDoesNotMatter：`?actId=1&page=2` 与 `?page=2&actId=1`
// 必须落到同一个键，否则同一个缓存能被两个 query 形态各存一份。
func TestCache_ParamOrderDoesNotMatter(t *testing.T) {
	a := cacheDataKey("u-1", DataTypeActEvalList, map[string]string{"actId": "1", "page": "2"})
	b := cacheDataKey("u-1", DataTypeActEvalList, map[string]string{"page": "2", "actId": "1"})
	if a != b {
		t.Errorf("参数顺序不应影响键：%q vs %q", a, b)
	}
	if a == cacheDataKey("u-1", DataTypeActEvalList, nil) {
		t.Errorf("带参键不应等于无参键")
	}
}

// TestCache_NoParamTypesKeepOldKeyShape：无参 dataType 的键形状不变
// （public:<dt> / <uid>:<dt>），不受这次改动影响。
func TestCache_NoParamTypesKeepOldKeyShape(t *testing.T) {
	if got := cacheDataKey("u-1", DataTypeActTypeDict, nil); got != "public:actTypeDict" {
		t.Errorf("共享无参键应保持 public:actTypeDict，实际 %q", got)
	}
	if got := cacheDataKey("u-1", DataTypeCreditRecordDetail, nil); got != "u-1:creditRecordDetail" {
		t.Errorf("私有无参键应保持 <uid>:<dt>，实际 %q", got)
	}
}

// TestCache_UnknownQueryParamRejected：未在 recipe 声明的参数一律 400，
// 绝不让客户端随意塞参数改写键组成（规格 §6.8 同一原则）。
func TestCache_UnknownQueryParamRejected(t *testing.T) {
	engine, _, _, _ := newCacheTestServer(t, "u-1")

	for _, query := range []string{"?foo=1", "?actId=1&evil=2"} {
		res := doJSON(t, engine, http.MethodGet, cachePath+"actMemberList"+query, "")
		if res.status != http.StatusBadRequest {
			t.Errorf("未知参数 %s 应回 400，实际 %d: %s", query, res.status, res.raw)
		}
		if res.body["code"] != "invalid_params" {
			t.Errorf("未知参数 code 应为 invalid_params，实际 %v", res.body["code"])
		}
	}
}

// TestCache_MissingRequiredParamRejected：GET/POST/DELETE 缺必填参数一律 400，
// 带参 dataType 的键只能靠参数定位。
func TestCache_MissingRequiredParamRejected(t *testing.T) {
	engine, _, cache, _ := newCacheTestServer(t, "u-1")

	body := `{"schemaVersion":1,"payload":null}`
	for _, method := range []string{http.MethodGet, http.MethodPost, http.MethodDelete} {
		res := doJSON(t, engine, method, cachePath+"actMemberList", body)
		if res.status != http.StatusBadRequest {
			t.Errorf("%s 缺 actId 应回 400，实际 %d: %s", method, res.status, res.raw)
		}
		if res.body["code"] != "invalid_params" {
			t.Errorf("%s code 应为 invalid_params，实际 %v", method, res.body["code"])
		}
	}

	// 只有可选参数（page）也不够。
	res := doJSON(t, engine, http.MethodGet, cachePath+"actMemberList?page=2", "")
	if res.status != http.StatusBadRequest {
		t.Errorf("只有 page 应仍回 400，实际 %d: %s", res.status, res.raw)
	}

	cache.mu.Lock()
	n := len(cache.data)
	cache.mu.Unlock()
	if n != 0 {
		t.Errorf("缺参请求不应产生缓存键，实际 %d", n)
	}
}

// TestCache_ParameterizedInvalidateTargetsRightKey：失效也带参数，
// 只删对应参数的缓存，同用户其他参数的缓存不受影响。
func TestCache_ParameterizedInvalidateTargetsRightKey(t *testing.T) {
	engine, _, _, _ := newCacheTestServer(t, "u-1")
	const dt = "myActList"

	submitFor(t, engine, dt, "?page=1")
	submitFor(t, engine, dt, "?page=2")

	// 失效 page=1。
	del := doJSON(t, engine, http.MethodDelete, cachePath+dt+"?page=1", "")
	if del.status != http.StatusOK {
		t.Fatalf("带参失效应成功，实际 %d: %s", del.status, del.raw)
	}

	if mm := doJSON(t, engine, http.MethodGet, cachePath+dt+"?page=1", ""); mm.body["code"] != "cache_miss" {
		t.Errorf("page=1 失效后应未命中: %s", mm.raw)
	}
	if hit := doJSON(t, engine, http.MethodGet, cachePath+dt+"?page=2", ""); hit.body["code"] != nil {
		t.Errorf("page=2 不应被连带删掉: %s", hit.raw)
	}
}

// TestCache_InvalidateThrottleKeyIncludesParams：节流标记也带参数，
// 不同参数的失效互不阻塞。
func TestCache_InvalidateThrottleKeyIncludesParams(t *testing.T) {
	engine, _, _, _ := newCacheTestServer(t, "u-1")
	const dt = "myActList"

	if res := doJSON(t, engine, http.MethodDelete, cachePath+dt+"?page=1", ""); res.status != http.StatusOK {
		t.Fatalf("首次失效 page=1 应成功: %d %s", res.status, res.raw)
	}
	// 同参数 60 秒内重复 → 429。
	if res := doJSON(t, engine, http.MethodDelete, cachePath+dt+"?page=1", ""); res.status != http.StatusTooManyRequests {
		t.Errorf("同参数重复失效应 429，实际 %d", res.status)
	}
	// 不同参数不共用节流标记。
	if res := doJSON(t, engine, http.MethodDelete, cachePath+dt+"?page=2", ""); res.status != http.StatusOK {
		t.Errorf("不同参数失效应放行，实际 %d: %s", res.status, res.raw)
	}
}

// TestCache_FallbackStillWorksWithParams：fallback 是缓存子域开关，不是 dataType 参数，
// 带参 dataType 的 stale 回落仍可用。
func TestCache_FallbackStillWorksWithParams(t *testing.T) {
	engine, _, cache, clock := newCacheTestServer(t, "u-1")
	const dt = "actStatus"
	const query = "?actId=act-A"

	submitFor(t, engine, dt, query)

	// 把该带参键的 fetchedAt 往前拨，越过短组 12 分钟窗口。
	key := cacheDataKey("u-1", DataTypeActStatus, map[string]string{"actId": "act-A"})
	cache.mu.Lock()
	raw := cache.data[key]
	var entry cachedEntry
	if err := json.Unmarshal(raw, &entry); err != nil {
		cache.mu.Unlock()
		t.Fatalf("解缓存条目失败: %v", err)
	}
	entry.FetchedAt = entry.FetchedAt.Add(-13 * time.Minute)
	cache.data[key], _ = json.Marshal(entry)
	cache.mu.Unlock()
	_ = clock

	normal := doJSON(t, engine, http.MethodGet, cachePath+dt+query, "")
	if normal.body["code"] != "cache_miss" {
		t.Errorf("超过新鲜度窗口应未命中: %s", normal.raw)
	}
	fb := doJSON(t, engine, http.MethodGet, cachePath+dt+query+"&fallback=1", "")
	if fb.body["code"] == "cache_miss" {
		t.Fatalf("fallback=1 应下发旧数据: %s", fb.raw)
	}
	if fb.body["stale"] != true {
		t.Errorf("fallback 命中应标 stale=true: %v", fb.body["stale"])
	}
}
