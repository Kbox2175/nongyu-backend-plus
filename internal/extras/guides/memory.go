package guides

import (
	"context"
	"encoding/json"
	"sync"
)

// MemoryRepo 是 Repo 的内存实现（单测与无 PG 的本地开发用）。
type MemoryRepo struct {
	mu    sync.RWMutex
	items map[string]*Guide
	seen  map[int64]map[string]seenRecord
}

type seenRecord struct {
	version int
	skipped bool
}

// NewMemoryRepo 构造内存实现。
func NewMemoryRepo() *MemoryRepo {
	return &MemoryRepo{
		items: make(map[string]*Guide),
		seen:  make(map[int64]map[string]seenRecord),
	}
}

// Get 按 key 取配置。
func (r *MemoryRepo) Get(_ context.Context, key string) (*Guide, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	g, ok := r.items[key]
	if !ok {
		return nil, ErrNotFound
	}
	return cloneGuide(g), nil
}

// Upsert 写入/更新。
func (r *MemoryRepo) Upsert(_ context.Context, g *Guide) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.items[g.GuideKey] = cloneGuide(g)
	return nil
}

// MarkSeen 记录已见版本（取较大者）。
func (r *MemoryRepo) MarkSeen(_ context.Context, userID int64, key string, version int, skipped bool) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.seen[userID] == nil {
		r.seen[userID] = make(map[string]seenRecord)
	}
	cur, ok := r.seen[userID][key]
	if !ok || version >= cur.version {
		r.seen[userID][key] = seenRecord{version: version, skipped: skipped}
	}
	return nil
}

// SeenVersion 返回已见最高版本。
func (r *MemoryRepo) SeenVersion(_ context.Context, userID int64, key string) (int, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	if byKey, ok := r.seen[userID]; ok {
		return byKey[key].version, nil
	}
	return 0, nil
}

// cloneGuide 深拷贝一份配置，避免调用方改到仓库内部状态。
//
// 深拷贝而不是浅拷贝：Steps 是切片，且里面有指针字段（*Mask 等），
// 浅拷贝后调用方改一个字段会改到仓库里的值。
func cloneGuide(g *Guide) *Guide {
	if g == nil {
		return nil
	}
	b, _ := json.Marshal(g)
	var out Guide
	_ = json.Unmarshal(b, &out)
	return &out
}
