package store

// 群管理的 PG 实现（migrations/0034）。

import (
	"context"
	"fmt"
	"time"

	"nongyu-backend-plus/internal/apperr"
	"nongyu-backend-plus/internal/content/chat"
)

// SetMemberRole 实现 chat.Repo。
func (r *ChatPGRepo) SetMemberRole(ctx context.Context, convID, userID int64, role chat.Role) error {
	tag, err := r.pool.Exec(ctx,
		`UPDATE chat_members SET role = $3 WHERE conversation_id = $1 AND user_id = $2`,
		convID, userID, string(role))
	if err != nil {
		return fmt.Errorf("store: 更新成员角色失败: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return apperr.Errorf(apperr.CodeNotFound, "成员不存在")
	}
	return nil
}

// SetConversationOwner 实现 chat.Repo。
func (r *ChatPGRepo) SetConversationOwner(ctx context.Context, convID, ownerID int64) error {
	tag, err := r.pool.Exec(ctx,
		`UPDATE chat_conversations SET owner_id = $2 WHERE id = $1`, convID, ownerID)
	if err != nil {
		return fmt.Errorf("store: 更新群主失败: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return apperr.Errorf(apperr.CodeNotFound, "会话不存在")
	}
	return nil
}

// SetGroupMutedUntil 实现 chat.Repo。
//
// 零值时间写入 SQL NULL（表示未禁言）。不能写零值 time.Time——
// pgx 会把它编码成一个公元 1 年的时间戳，那既不是 NULL 也不是合理的过去时间。
func (r *ChatPGRepo) SetGroupMutedUntil(ctx context.Context, convID int64, until time.Time) error {
	var v any
	if !until.IsZero() {
		v = until
	}
	tag, err := r.pool.Exec(ctx,
		`UPDATE chat_conversations SET muted_until = $2 WHERE id = $1`, convID, v)
	if err != nil {
		return fmt.Errorf("store: 设置群禁言失败: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return apperr.Errorf(apperr.CodeNotFound, "会话不存在")
	}
	return nil
}

// SetMemberMutedUntil 实现 chat.Repo。
func (r *ChatPGRepo) SetMemberMutedUntil(ctx context.Context, convID, userID int64, until time.Time) error {
	var v any
	if !until.IsZero() {
		v = until
	}
	tag, err := r.pool.Exec(ctx,
		`UPDATE chat_members SET muted_until = $3 WHERE conversation_id = $1 AND user_id = $2`,
		convID, userID, v)
	if err != nil {
		return fmt.Errorf("store: 设置成员禁言失败: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return apperr.Errorf(apperr.CodeNotFound, "成员不存在")
	}
	return nil
}

// SetConversationDissolved 实现 chat.Repo。
func (r *ChatPGRepo) SetConversationDissolved(ctx context.Context, convID int64, at time.Time) error {
	var v any
	if !at.IsZero() {
		v = at
	}
	tag, err := r.pool.Exec(ctx,
		`UPDATE chat_conversations SET dissolved_at = $2 WHERE id = $1`, convID, v)
	if err != nil {
		return fmt.Errorf("store: 更新解散状态失败: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return apperr.Errorf(apperr.CodeNotFound, "会话不存在")
	}
	return nil
}

// UpdateGroupInfo 实现 chat.Repo。
func (r *ChatPGRepo) UpdateGroupInfo(ctx context.Context, convID int64, title, notice string) error {
	tag, err := r.pool.Exec(ctx,
		`UPDATE chat_conversations SET title = $2, notice = $3 WHERE id = $1`,
		convID, title, notice)
	if err != nil {
		return fmt.Errorf("store: 更新群资料失败: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return apperr.Errorf(apperr.CodeNotFound, "会话不存在")
	}
	return nil
}
