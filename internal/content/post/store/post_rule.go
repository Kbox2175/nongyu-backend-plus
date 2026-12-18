package store

import (
	"context"
	"sync"

	"nongyu-backend-plus/internal/content/post"
)

// PostRuleMemoryRepo 是 PostRuleRepo 的内存实现。
//
// 内存版用于单测与「没配 DATABASE_URL」的本地开发。行为必须与 PG 版一致：
// 没有标签的类型返回空切片而不是 nil，也不报错（「没有规则标签」是合法状态）。
type PostRuleMemoryRepo struct {
	mu   sync.RWMutex
	tags map[post.Board][]string
}

// NewPostRuleMemoryRepo 构造空的内存规则标签仓库。
func NewPostRuleMemoryRepo() *PostRuleMemoryRepo {
	return &PostRuleMemoryRepo{tags: map[post.Board][]string{}}
}

// SetTags 登记某类型的规则标签（测试/种子数据用）。
func (r *PostRuleMemoryRepo) SetTags(board post.Board, tags ...string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.tags[board] = append([]string(nil), tags...)
}

// TagsFor 实现 post.PostRuleRepo。
func (r *PostRuleMemoryRepo) TagsFor(_ context.Context, board post.Board) ([]string, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]string, 0, len(r.tags[board]))
	out = append(out, r.tags[board]...)
	return out, nil
}

// NewSeedPostRules 返回带上内置种子（与迁移 0042 一致）的内存规则标签仓库：
// feedback 带 need_review 标签（该类型发帖后必定待审）。
func NewSeedPostRules() *PostRuleMemoryRepo {
	r := NewPostRuleMemoryRepo()
	r.SetTags(post.BoardFeedback, post.RuleTagNeedReview)
	return r
}

// 编译期确认。
var _ post.PostRuleRepo = (*PostRuleMemoryRepo)(nil)
