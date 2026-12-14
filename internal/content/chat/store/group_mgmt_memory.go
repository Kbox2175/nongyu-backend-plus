package store

// 群管理的内存实现（与 group_mgmt_pg.go 行为一致）。

import (
	"context"
	"fmt"
	"time"

	"nongyu-backend-plus/internal/apperr"
	"nongyu-backend-plus/internal/content/chat"
)

// SetMemberRole 实现 chat.Repo。
func (r *ChatMemoryRepo) SetMemberRole(_ context.Context, convID, userID int64, role chat.Role) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	members, ok := r.members[convID]
	if !ok {
		return apperr.Errorf(apperr.CodeNotFound, "成员不存在")
	}
	m, ok := members[userID]
	if !ok {
		return apperr.Errorf(apperr.CodeNotFound, "成员不存在")
	}
	m.Role = role
	return nil
}

// SetConversationOwner 实现 chat.Repo。
func (r *ChatMemoryRepo) SetConversationOwner(_ context.Context, convID, ownerID int64) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	conv, ok := r.convs[convID]
	if !ok {
		return apperr.Errorf(apperr.CodeNotFound, "会话不存在")
	}
	conv.OwnerID = ownerID
	return nil
}

// SetGroupMutedUntil 实现 chat.Repo。
func (r *ChatMemoryRepo) SetGroupMutedUntil(_ context.Context, convID int64, until time.Time) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	conv, ok := r.convs[convID]
	if !ok {
		return apperr.Errorf(apperr.CodeNotFound, "会话不存在")
	}
	conv.MutedUntil = until
	return nil
}

// SetMemberMutedUntil 实现 chat.Repo。
func (r *ChatMemoryRepo) SetMemberMutedUntil(_ context.Context, convID, userID int64, until time.Time) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	members, ok := r.members[convID]
	if !ok {
		return apperr.Errorf(apperr.CodeNotFound, "成员不存在")
	}
	m, ok := members[userID]
	if !ok {
		return apperr.Errorf(apperr.CodeNotFound, "成员不存在")
	}
	m.MutedUntil = until
	return nil
}

// SetConversationDissolved 实现 chat.Repo。
func (r *ChatMemoryRepo) SetConversationDissolved(_ context.Context, convID int64, at time.Time) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	conv, ok := r.convs[convID]
	if !ok {
		return apperr.Errorf(apperr.CodeNotFound, "会话不存在")
	}
	conv.DissolvedAt = at
	return nil
}

// UpdateGroupInfo 实现 chat.Repo。
func (r *ChatMemoryRepo) UpdateGroupInfo(_ context.Context, convID int64, title, notice string) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	conv, ok := r.convs[convID]
	if !ok {
		return apperr.Errorf(apperr.CodeNotFound, "会话不存在")
	}
	if title != "" {
		conv.Title = title
	}
	conv.Notice = notice
	return nil
}

// 编译期确保 fmt 被用到（保持与其他文件的 import 风格一致）。
var _ = fmt.Sprintf
