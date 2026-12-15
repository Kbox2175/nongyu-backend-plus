package store

// 入群申请的内存实现（与 join_request_pg.go 行为一致）。

import (
	"context"
	"sort"
	"strconv"
	"strings"

	"nongyu-backend-plus/internal/apperr"
	"nongyu-backend-plus/internal/content/chat"
)

// SetJoinPolicy 实现 chat.Repo。
func (r *ChatMemoryRepo) SetJoinPolicy(_ context.Context, convID int64, policy chat.JoinPolicy) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	conv, ok := r.convs[convID]
	if !ok {
		return apperr.Errorf(apperr.CodeNotFound, "会话不存在")
	}
	conv.JoinPolicy = policy
	return nil
}

// ── 群搜索（migrations/0036，2026-12-14）─────────────────────────────

// SearchGroups 实现 chat.Repo。
//
// 与 PG 同语义：只搜 type=group、searchable、未解散；
// 精确命中群 id 的排第一，其余按群名。
func (r *ChatMemoryRepo) SearchGroups(_ context.Context, q string, limit int) ([]chat.GroupSearchHit, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()

	var out []chat.GroupSearchHit
	for _, c := range r.convs {
		if c.Type != chat.TypeGroup || !c.Searchable || c.Dissolved() {
			continue
		}
		exact := strconv.FormatInt(c.ID, 10) == q
		if !exact && !strings.Contains(c.Title, q) {
			continue
		}
		members := 0
		for _, m := range r.members[c.ID] {
			_ = m
			members++
		}
		out = append(out, chat.GroupSearchHit{
			ID: c.ID, Title: c.Title, OwnerID: c.OwnerID, MemberCount: members, Exact: exact,
		})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Exact != out[j].Exact {
			return out[i].Exact
		}
		return out[i].Title < out[j].Title
	})
	if limit > 0 && len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}

// SetConversationSearchable 实现 chat.Repo。
func (r *ChatMemoryRepo) SetConversationSearchable(_ context.Context, convID int64, searchable bool) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	conv, ok := r.convs[convID]
	if !ok {
		return apperr.Errorf(apperr.CodeNotFound, "会话不存在")
	}
	conv.Searchable = searchable
	return nil
}

// ── 管理端群管理（2026-12-15）──────────────────────────────────────

// AdminListGroups 实现 chat.Repo：管理端看全部群（含已关搜索、已解散）。
//
// 与 SearchGroups 分开（见 repo.go 说明）：这是管理端视图，
// 不受 searchable 过滤；q 为空表示看全部（管理端列表默认）。
func (r *ChatMemoryRepo) AdminListGroups(_ context.Context, q string, limit int, includeDissolved bool) ([]chat.GroupSearchHit, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()

	var out []chat.GroupSearchHit
	for _, c := range r.convs {
		if c.Type != chat.TypeGroup {
			continue
		}
		if !includeDissolved && c.Dissolved() {
			continue
		}
		exact := q != "" && strconv.FormatInt(c.ID, 10) == q
		// q 为空 = 不过滤群名（管理端默认看全部，不是只看名字含空串）。
		if q != "" && !exact && !strings.Contains(c.Title, q) {
			continue
		}
		members := 0
		for _, m := range r.members[c.ID] {
			_ = m
			members++
		}
		out = append(out, chat.GroupSearchHit{
			ID: c.ID, Title: c.Title, OwnerID: c.OwnerID, MemberCount: members,
			Exact: exact, Searchable: c.Searchable, Dissolved: c.Dissolved(),
		})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Exact != out[j].Exact {
			return out[i].Exact
		}
		return out[i].ID > out[j].ID
	})
	if limit > 0 && len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}

// AdminGroupDetail 实现 chat.Repo：管理端看单个群（含已关搜索、已解散）。
func (r *ChatMemoryRepo) AdminGroupDetail(_ context.Context, convID int64) (*chat.GroupSearchHit, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()

	c, ok := r.convs[convID]
	if !ok || c.Type != chat.TypeGroup {
		return nil, apperr.Errorf(apperr.CodeNotFound, "群不存在")
	}
	members := 0
	for _, m := range r.members[c.ID] {
		_ = m
		members++
	}
	return &chat.GroupSearchHit{
		ID: c.ID, Title: c.Title, OwnerID: c.OwnerID, MemberCount: members,
		Searchable: c.Searchable, Dissolved: c.Dissolved(),
	}, nil
}

// CreateJoinRequest 实现 chat.Repo。
func (r *ChatMemoryRepo) CreateJoinRequest(_ context.Context, convID, userID int64, message string) (*chat.JoinRequest, bool, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	// 已有 pending 就返回它（与 PG 的 ON CONFLICT DO NOTHING 同语义）。
	for _, req := range r.joinReqs {
		if req.ConversationID == convID && req.UserID == userID && req.Status == chat.JoinPending {
			cp := *req
			return &cp, false, nil
		}
	}

	r.nextJoinID++
	req := &chat.JoinRequest{
		ID:             r.nextJoinID,
		ConversationID: convID,
		UserID:         userID,
		Message:        message,
		Status:         chat.JoinPending,
		CreatedAt:      r.nowFn(),
	}
	r.joinReqs[req.ID] = req
	cp := *req
	return &cp, true, nil
}

// ListJoinRequests 实现 chat.Repo。
func (r *ChatMemoryRepo) ListJoinRequests(_ context.Context, convID, userID int64, status chat.JoinRequestStatus, limit int) ([]chat.JoinRequest, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	r.mu.RLock()
	defer r.mu.RUnlock()

	out := make([]chat.JoinRequest, 0, 16)
	for _, req := range r.joinReqs {
		if convID > 0 && req.ConversationID != convID {
			continue
		}
		if userID > 0 && req.UserID != userID {
			continue
		}
		if status != "" && req.Status != status {
			continue
		}
		out = append(out, *req)
	}
	// 与 PG 的 ORDER BY created_at DESC, id DESC 一致。
	// 必须显式排序：map 遍历顺序是随机的，不排会让测试抖动。
	sort.Slice(out, func(i, j int) bool {
		if !out[i].CreatedAt.Equal(out[j].CreatedAt) {
			return out[i].CreatedAt.After(out[j].CreatedAt)
		}
		return out[i].ID > out[j].ID
	})
	if len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}

// FindJoinRequest 实现 chat.Repo。
func (r *ChatMemoryRepo) FindJoinRequest(_ context.Context, id int64) (*chat.JoinRequest, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	req, ok := r.joinReqs[id]
	if !ok {
		return nil, apperr.Errorf(apperr.CodeNotFound, "申请不存在")
	}
	cp := *req
	return &cp, nil
}

// HandleJoinRequest 实现 chat.Repo。
func (r *ChatMemoryRepo) HandleJoinRequest(_ context.Context, id, handledBy int64, status chat.JoinRequestStatus) (*chat.JoinRequest, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	req, ok := r.joinReqs[id]
	if !ok {
		return nil, apperr.Errorf(apperr.CodeNotFound, "申请不存在")
	}
	// 只对 pending 生效：已处理的不能被覆盖。
	if req.Status != chat.JoinPending {
		return nil, apperr.Errorf(apperr.CodeValidationFailed, "该申请已被处理")
	}

	now := r.nowFn()
	req.Status = status
	req.HandledBy = handledBy
	req.HandledAt = &now
	cp := *req
	return &cp, nil
}

// CancelJoinRequest 实现 chat.Repo。
func (r *ChatMemoryRepo) CancelJoinRequest(_ context.Context, id, userID int64) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	req, ok := r.joinReqs[id]
	// 不是自己的、已处理的、不存在的——统一报「不可撤回」，
	// 不区分是为了不泄露「这条申请存在但不是你的」。
	if !ok || req.UserID != userID || req.Status != chat.JoinPending {
		return apperr.Errorf(apperr.CodeNotFound, "申请不存在或不可撤回")
	}

	now := r.nowFn()
	req.Status = chat.JoinCancelled
	req.HandledAt = &now
	return nil
}
