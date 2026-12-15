package store

// 入群申请的 PG 实现（migrations/0033）。

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"nongyu-backend-plus/internal/apperr"
	"nongyu-backend-plus/internal/content/chat"
)

const joinReqColumns = `id, conversation_id, user_id, message, status, handled_by, handled_at, created_at`

func scanJoinRequest(row pgRowScanner) (*chat.JoinRequest, error) {
	var r chat.JoinRequest
	var status string
	var handledBy *int64
	if err := row.Scan(&r.ID, &r.ConversationID, &r.UserID, &r.Message,
		&status, &handledBy, &r.HandledAt, &r.CreatedAt); err != nil {
		return nil, err
	}
	r.Status = chat.JoinRequestStatus(status)
	if handledBy != nil {
		r.HandledBy = *handledBy
	}
	return &r, nil
}

// SetJoinPolicy 实现 chat.Repo。
func (r *ChatPGRepo) SetJoinPolicy(ctx context.Context, convID int64, policy chat.JoinPolicy) error {
	tag, err := r.pool.Exec(ctx,
		`UPDATE chat_conversations SET join_policy = $2 WHERE id = $1`,
		convID, string(policy))
	if err != nil {
		return fmt.Errorf("store: 更新加入策略失败: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return apperr.Errorf(apperr.CodeNotFound, "会话不存在")
	}
	return nil
}

// ── 群搜索（migrations/0036，2026-12-14）─────────────────────────────

// SearchGroups 实现 chat.Repo。
//
// 排序：精确命中群 id 的排第一（q 是纯数字且该群存在且可搜），
// 其余按群名。
//
// LIKE 通配符转义：用户输入 % 或 _ 不能当通配符用，否则搜 "%" 会返回全部。
func (r *ChatPGRepo) SearchGroups(ctx context.Context, q string, limit int) ([]chat.GroupSearchHit, error) {
	like := "%" + escapeLike(q) + "%"

	rows, err := r.pool.Query(ctx, `
		SELECT c.id, c.title, c.owner_id,
		       (SELECT count(*) FROM chat_members m WHERE m.conversation_id = c.id)::int AS member_count,
		       (c.id::text = $1) AS exact
		  FROM chat_conversations c
		 WHERE c.type = 'group'
		   AND c.searchable
		   AND c.dissolved_at IS NULL
		   AND (c.id::text = $1 OR c.title ILIKE $2 ESCAPE '\')
		 ORDER BY exact DESC, c.title ASC, c.id ASC
		 LIMIT $3`, q, like, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []chat.GroupSearchHit
	for rows.Next() {
		var h chat.GroupSearchHit
		if err := rows.Scan(&h.ID, &h.Title, &h.OwnerID, &h.MemberCount, &h.Exact); err != nil {
			return nil, err
		}
		out = append(out, h)
	}
	return out, rows.Err()
}

// SetConversationSearchable 实现 chat.Repo。
func (r *ChatPGRepo) SetConversationSearchable(ctx context.Context, convID int64, searchable bool) error {
	tag, err := r.pool.Exec(ctx,
		`UPDATE chat_conversations SET searchable = $2 WHERE id = $1`,
		convID, searchable)
	if err != nil {
		return fmt.Errorf("store: 更新可搜索开关失败: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return apperr.Errorf(apperr.CodeNotFound, "会话不存在")
	}
	return nil
}

// ── 管理端群管理（2026-12-15）──────────────────────────────────────

// AdminListGroups 实现 chat.Repo：管理端看全部群（含已关搜索、已解散）。
//
// 与 SearchGroups 分开（见 repo.go 说明）：这是管理端视图，不该受
// searchable 过滤。
func (r *ChatPGRepo) AdminListGroups(ctx context.Context, q string, limit int, includeDissolved bool) ([]chat.GroupSearchHit, error) {
	like := "%" + escapeLike(q) + "%"
	if q == "" {
		like = "%"
	}
	rows, err := r.pool.Query(ctx, `
		SELECT c.id, c.title, c.owner_id,
		       (SELECT count(*) FROM chat_members m WHERE m.conversation_id = c.id)::int AS member_count,
		       (c.id::text = $1) AS exact,
		       c.searchable, c.dissolved_at IS NOT NULL
		  FROM chat_conversations c
		 WHERE c.type = 'group'
		   AND ($2 = TRUE OR c.dissolved_at IS NULL)
		   AND (c.id::text = $1 OR c.title ILIKE $3 ESCAPE '\')
		 ORDER BY exact DESC, c.id DESC
		 LIMIT $4`, q, includeDissolved, like, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []chat.GroupSearchHit
	for rows.Next() {
		var h chat.GroupSearchHit
		if err := rows.Scan(&h.ID, &h.Title, &h.OwnerID, &h.MemberCount, &h.Exact,
			&h.Searchable, &h.Dissolved); err != nil {
			return nil, err
		}
		out = append(out, h)
	}
	return out, rows.Err()
}

// AdminGroupDetail 实现 chat.Repo：管理端看单个群（含关闭搜索的）。
//
// 只在 type=group 上返回；单聊按「群不存在」处理（管理端群管理只管群）。
func (r *ChatPGRepo) AdminGroupDetail(ctx context.Context, convID int64) (*chat.GroupSearchHit, error) {
	var h chat.GroupSearchHit
	err := r.pool.QueryRow(ctx, `
		SELECT c.id, c.title, c.owner_id,
		       (SELECT count(*) FROM chat_members m WHERE m.conversation_id = c.id)::int AS member_count,
		       FALSE,
		       c.searchable, c.dissolved_at IS NOT NULL
		  FROM chat_conversations c
		 WHERE c.id = $1 AND c.type = 'group'`, convID).
		Scan(&h.ID, &h.Title, &h.OwnerID, &h.MemberCount, &h.Exact, &h.Searchable, &h.Dissolved)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, apperr.Errorf(apperr.CodeNotFound, "群不存在")
		}
		return nil, err
	}
	return &h, nil
}

// escapeLike 转义 ILIKE 的通配符。
//
// 不转义的话：搜 "%" 会返回全部结果；搜 "a_b" 会把下划线当单字符通配。
func escapeLike(s string) string {
	s = strings.ReplaceAll(s, `\`, `\\`)
	s = strings.ReplaceAll(s, "%", `\%`)
	s = strings.ReplaceAll(s, "_", `\_`)
	return s
}

// CreateJoinRequest 实现 chat.Repo。
//
// 用 ON CONFLICT DO NOTHING 配合部分唯一索引（conv+user+status='pending'）：
// 并发下「先查再插」会同时通过，唯一索引才是真正的闸门。
// 冲突时把已有那条读出来返回（created=false），用户重复扫码不该看到失败。
func (r *ChatPGRepo) CreateJoinRequest(ctx context.Context, convID, userID int64, message string) (*chat.JoinRequest, bool, error) {
	req, err := scanJoinRequest(r.pool.QueryRow(ctx, `
		INSERT INTO chat_join_requests (conversation_id, user_id, message)
		VALUES ($1, $2, $3)
		ON CONFLICT DO NOTHING
		RETURNING `+joinReqColumns, convID, userID, message))
	if err == nil {
		return req, true, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return nil, false, fmt.Errorf("store: 创建入群申请失败: %w", err)
	}

	// 冲突：已有 pending 申请，取回来。
	existing, err := scanJoinRequest(r.pool.QueryRow(ctx, `
		SELECT `+joinReqColumns+` FROM chat_join_requests
		 WHERE conversation_id = $1 AND user_id = $2 AND status = 'pending'`, convID, userID))
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			// 竞态：冲突了但随后又被处理掉了。让调用方重试一次即可。
			return nil, false, apperr.Errorf(apperr.CodeValidationFailed, "申请状态已变化，请重试")
		}
		return nil, false, err
	}
	return existing, false, nil
}

// ListJoinRequests 实现 chat.Repo。
func (r *ChatPGRepo) ListJoinRequests(ctx context.Context, convID, userID int64, status chat.JoinRequestStatus, limit int) ([]chat.JoinRequest, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	// 两个过滤条件都用「参数恒在、条件恒写」，避免动态拼 SQL。
	rows, err := r.pool.Query(ctx, `
		SELECT `+joinReqColumns+` FROM chat_join_requests
		 WHERE ($1 <= 0 OR conversation_id = $1)
		   AND ($2 <= 0 OR user_id = $2)
		   AND ($3 = '' OR status = $3)
		 ORDER BY created_at DESC, id DESC
		 LIMIT $4`, convID, userID, string(status), limit)
	if err != nil {
		return nil, fmt.Errorf("store: 查询入群申请失败: %w", err)
	}
	defer rows.Close()

	out := make([]chat.JoinRequest, 0, 16)
	for rows.Next() {
		req, err := scanJoinRequest(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *req)
	}
	return out, rows.Err()
}

// FindJoinRequest 实现 chat.Repo。
func (r *ChatPGRepo) FindJoinRequest(ctx context.Context, id int64) (*chat.JoinRequest, error) {
	req, err := scanJoinRequest(r.pool.QueryRow(ctx,
		`SELECT `+joinReqColumns+` FROM chat_join_requests WHERE id = $1`, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, apperr.Errorf(apperr.CodeNotFound, "申请不存在")
	}
	if err != nil {
		return nil, err
	}
	return req, nil
}

// HandleJoinRequest 实现 chat.Repo。
//
// WHERE 里带 status='pending'：只有待处理的才能被处理。
// 不用「先查再改」——并发下两个管理员同时点会都通过。
func (r *ChatPGRepo) HandleJoinRequest(ctx context.Context, id, handledBy int64, status chat.JoinRequestStatus) (*chat.JoinRequest, error) {
	req, err := scanJoinRequest(r.pool.QueryRow(ctx, `
		UPDATE chat_join_requests
		   SET status = $2, handled_by = $3, handled_at = now()
		 WHERE id = $1 AND status = 'pending'
		 RETURNING `+joinReqColumns, id, string(status), handledBy))
	if errors.Is(err, pgx.ErrNoRows) {
		// 要么不存在，要么已经被处理过。区分一下给准确提示。
		if _, findErr := r.FindJoinRequest(ctx, id); findErr != nil {
			return nil, findErr
		}
		return nil, apperr.Errorf(apperr.CodeValidationFailed, "该申请已被处理")
	}
	if err != nil {
		return nil, fmt.Errorf("store: 处理入群申请失败: %w", err)
	}
	return req, nil
}

// CancelJoinRequest 实现 chat.Repo。
func (r *ChatPGRepo) CancelJoinRequest(ctx context.Context, id, userID int64) error {
	tag, err := r.pool.Exec(ctx, `
		UPDATE chat_join_requests SET status = 'cancelled', handled_at = now()
		 WHERE id = $1 AND user_id = $2 AND status = 'pending'`, id, userID)
	if err != nil {
		return fmt.Errorf("store: 撤回入群申请失败: %w", err)
	}
	if tag.RowsAffected() == 0 {
		// 三种可能：不存在 / 不是自己的 / 已处理。对调用方统一说「不能撤回」，
		// 不区分是为了不泄露「这条申请存在但不是你的」。
		return apperr.Errorf(apperr.CodeNotFound, "申请不存在或不可撤回")
	}
	return nil
}

// pgRowScanner 是本文件用的行扫描接口（与 chat_pg.go 的 pg.RowScanner 等价）。
type pgRowScanner interface {
	Scan(dest ...any) error
}

// 编译期确保 time 被使用（handled_at 的扫描依赖 *time.Time）。
var _ = time.Time{}
