package store

import (
	"context"
	"sort"
	"sync"
	"time"

	"nongyu-backend-plus/internal/extras/release"
)

// ReleaseMemoryRepo 是 release.Repo 的内存实现。
//
// 用途：装配层在没有 DATABASE_URL 时用它（本地开发/骨架期），以及域的
// HTTP 集成测用它——不必起 PG。
//
// 它不是 PG 的等价物：不做持久化；但「同一 (appId, versionCode) 不可重复」
// 与「最新 = versionCode 最大」两条语义用互斥锁严格执行，避免内存与 PG
// 行为分叉导致测试假绿。
type ReleaseMemoryRepo struct {
	mu      sync.Mutex
	rows    map[string]*release.Release      // 键：appId + "/" + versionCode
	patches map[string]*release.ReleasePatch // 键：appId + "/" + from + "->" + to
	seq     int64
	nowFn   func() time.Time
}

// NewReleaseMemoryRepo 构造内存仓储。nowFn 可为 nil（默认 time.Now）。
func NewReleaseMemoryRepo(nowFn func() time.Time) *ReleaseMemoryRepo {
	if nowFn == nil {
		nowFn = time.Now
	}
	return &ReleaseMemoryRepo{
		rows:    map[string]*release.Release{},
		patches: map[string]*release.ReleasePatch{},
		nowFn:   nowFn,
	}
}

func refKey(appID string, versionCode int64) string {
	return appID + "/" + itoa(versionCode)
}

// itoa 避免为一处拼接引入 strconv（保持 store 包依赖最小）。
func itoa(v int64) string {
	if v == 0 {
		return "0"
	}
	neg := v < 0
	if neg {
		v = -v
	}
	var buf [20]byte
	i := len(buf)
	for v > 0 {
		i--
		buf[i] = byte('0' + v%10)
		v /= 10
	}
	if neg {
		i--
		buf[i] = '-'
	}
	return string(buf[i:])
}

// Create 实现 release.Repo。
func (r *ReleaseMemoryRepo) Create(_ context.Context, rec *release.Release) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	key := refKey(rec.AppID, rec.VersionCode)
	if _, exists := r.rows[key]; exists {
		return release.ErrReleaseExists
	}
	r.seq++
	cp := *rec
	cp.ID = r.seq
	if cp.CreatedAt.IsZero() {
		cp.CreatedAt = r.nowFn()
	}
	r.rows[key] = &cp
	// 回填给调用方（与 PG 的 RETURNING 同语义）。
	rec.ID = cp.ID
	rec.CreatedAt = cp.CreatedAt
	return nil
}

// GetByRef 实现 release.Repo。返回副本，避免调用方改写仓储内部状态。
func (r *ReleaseMemoryRepo) GetByRef(_ context.Context, appID string, versionCode int64) (*release.Release, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	rec, ok := r.rows[refKey(appID, versionCode)]
	if !ok {
		return nil, release.ErrReleaseNotFound
	}
	cp := *rec
	return &cp, nil
}

// Delete 实现 release.Repo。
func (r *ReleaseMemoryRepo) Delete(_ context.Context, appID string, versionCode int64) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	key := refKey(appID, versionCode)
	if _, ok := r.rows[key]; !ok {
		return release.ErrReleaseNotFound
	}
	delete(r.rows, key)
	return nil
}

// Latest 实现 release.Repo：返回 versionCode 最大的那条。
func (r *ReleaseMemoryRepo) Latest(_ context.Context, appID string) (*release.Release, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	var best *release.Release
	for _, rec := range r.rows {
		if rec.AppID != appID {
			continue
		}
		if best == nil || rec.VersionCode > best.VersionCode {
			cp := *rec
			best = &cp
		}
	}
	if best == nil {
		return nil, release.ErrNoRelease
	}
	return best, nil
}

func patchRefKey(appID string, fromVersionCode, toVersionCode int64) string {
	return appID + "/" + itoa(fromVersionCode) + "->" + itoa(toVersionCode)
}

// ListRecentBefore 实现 release.Repo。
func (r *ReleaseMemoryRepo) ListRecentBefore(_ context.Context, appID string, beforeVersionCode int64, limit int) ([]*release.Release, error) {
	if limit <= 0 {
		return nil, nil
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	var list []*release.Release
	for _, rec := range r.rows {
		if rec.AppID == appID && rec.VersionCode < beforeVersionCode {
			cp := *rec
			list = append(list, &cp)
		}
	}
	sort.Slice(list, func(i, j int) bool {
		return list[i].VersionCode > list[j].VersionCode
	})
	if len(list) > limit {
		list = list[:limit]
	}
	return list, nil
}

// CreatePatch 实现 release.Repo。
func (r *ReleaseMemoryRepo) CreatePatch(_ context.Context, p *release.ReleasePatch) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.patches == nil {
		r.patches = map[string]*release.ReleasePatch{}
	}
	key := patchRefKey(p.AppID, p.FromVersionCode, p.ToVersionCode)
	if _, exists := r.patches[key]; exists {
		return release.ErrPatchExists
	}
	r.seq++
	cp := *p
	cp.ID = r.seq
	if cp.CreatedAt.IsZero() {
		cp.CreatedAt = r.nowFn()
	}
	r.patches[key] = &cp
	p.ID = cp.ID
	p.CreatedAt = cp.CreatedAt
	return nil
}

// GetPatch 实现 release.Repo。
func (r *ReleaseMemoryRepo) GetPatch(_ context.Context, appID string, fromVersionCode, toVersionCode int64) (*release.ReleasePatch, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	p, ok := r.patches[patchRefKey(appID, fromVersionCode, toVersionCode)]
	if !ok {
		return nil, release.ErrPatchNotFound
	}
	cp := *p
	return &cp, nil
}

// DeletePatch 实现 release.Repo。
func (r *ReleaseMemoryRepo) DeletePatch(_ context.Context, appID string, fromVersionCode, toVersionCode int64) (*release.ReleasePatch, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	key := patchRefKey(appID, fromVersionCode, toVersionCode)
	p, ok := r.patches[key]
	if !ok {
		return nil, release.ErrPatchNotFound
	}
	cp := *p
	delete(r.patches, key)
	return &cp, nil
}

// DeletePatchesForVersion 实现 release.Repo。
func (r *ReleaseMemoryRepo) DeletePatchesForVersion(_ context.Context, appID string, versionCode int64) ([]*release.ReleasePatch, error) {
	return r.deletePatchesWhere(func(p *release.ReleasePatch) bool {
		return p.AppID == appID && (p.FromVersionCode == versionCode || p.ToVersionCode == versionCode)
	}), nil
}

// DeletePatchesBeforeTarget 实现 release.Repo。
func (r *ReleaseMemoryRepo) DeletePatchesBeforeTarget(_ context.Context, appID string, toVersionCode int64) ([]*release.ReleasePatch, error) {
	return r.deletePatchesWhere(func(p *release.ReleasePatch) bool {
		return p.AppID == appID && p.ToVersionCode < toVersionCode
	}), nil
}

func (r *ReleaseMemoryRepo) deletePatchesWhere(match func(*release.ReleasePatch) bool) []*release.ReleasePatch {
	r.mu.Lock()
	defer r.mu.Unlock()
	var deleted []*release.ReleasePatch
	for k, p := range r.patches {
		if match(p) {
			cp := *p
			deleted = append(deleted, &cp)
			delete(r.patches, k)
		}
	}
	return deleted
}
