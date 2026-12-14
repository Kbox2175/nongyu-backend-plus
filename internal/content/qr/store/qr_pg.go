package store

// 二维码 token 的存储实现（migrations/0033）。

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"nongyu-backend-plus/internal/content/qr"
)

// QRPGRepo 是 qr.Repo 的 Postgres 实现。
type QRPGRepo struct {
	pool *pgxpool.Pool
}

// NewQRPGRepo 构造 PG 实现。pool 为 nil 时返回 nil。
func NewQRPGRepo(pool *pgxpool.Pool) *QRPGRepo {
	if pool == nil {
		return nil
	}
	return &QRPGRepo{pool: pool}
}

// 编译期确认。
var _ qr.Repo = (*QRPGRepo)(nil)

// Create 实现 qr.Repo。
func (r *QRPGRepo) Create(ctx context.Context, t *qr.Token) error {
	_, err := r.pool.Exec(ctx, `
		INSERT INTO qr_tokens (code, kind, target_id, issued_by, expires_at, created_at)
		VALUES ($1, $2, $3, $4, $5, $6)`,
		t.Code, string(t.Kind), t.TargetID, t.IssuedBy, t.ExpiresAt, t.CreatedAt)
	if err != nil {
		return fmt.Errorf("store: 写入二维码失败: %w", err)
	}
	return nil
}

// FindByCode 实现 qr.Repo。
func (r *QRPGRepo) FindByCode(ctx context.Context, code string) (*qr.Token, error) {
	var (
		t    qr.Token
		kind string
	)
	err := r.pool.QueryRow(ctx, `
		SELECT code, kind, target_id, issued_by, expires_at, revoked_at, created_at
		  FROM qr_tokens WHERE code = $1`, code,
	).Scan(&t.Code, &kind, &t.TargetID, &t.IssuedBy, &t.ExpiresAt, &t.RevokedAt, &t.CreatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, qr.ErrTokenNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("store: 查询二维码失败: %w", err)
	}
	t.Kind = qr.Kind(kind)
	return &t, nil
}

// Revoke 实现 qr.Repo。
func (r *QRPGRepo) Revoke(ctx context.Context, code string, at time.Time) error {
	tag, err := r.pool.Exec(ctx, `
		UPDATE qr_tokens SET revoked_at = $2
		 WHERE code = $1 AND revoked_at IS NULL`, code, at)
	if err != nil {
		return fmt.Errorf("store: 吊销二维码失败: %w", err)
	}
	if tag.RowsAffected() == 0 {
		// 可能是「不存在」或「已经吊销过」。区分一下：
		// 已经吊销过算成功（幂等），不存在才算错误。
		var exists bool
		if err := r.pool.QueryRow(ctx,
			`SELECT true FROM qr_tokens WHERE code = $1`, code).Scan(&exists); err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return qr.ErrTokenNotFound
			}
			return err
		}
	}
	return nil
}

// RevokeByTarget 实现 qr.Repo。
func (r *QRPGRepo) RevokeByTarget(ctx context.Context, kind qr.Kind, targetID int64, at time.Time) (int64, error) {
	tag, err := r.pool.Exec(ctx, `
		UPDATE qr_tokens SET revoked_at = $3
		 WHERE kind = $1 AND target_id = $2 AND revoked_at IS NULL`,
		string(kind), targetID, at)
	if err != nil {
		return 0, fmt.Errorf("store: 批量吊销二维码失败: %w", err)
	}
	return tag.RowsAffected(), nil
}

// ListActiveByTarget 实现 qr.Repo：取某目标未吊销的码里最新的一张。
func (r *QRPGRepo) ListActiveByTarget(ctx context.Context, kind qr.Kind, targetID int64) (*qr.Token, error) {
	var (
		t qr.Token
		k string
	)
	err := r.pool.QueryRow(ctx, `
		SELECT code, kind, target_id, issued_by, expires_at, revoked_at, created_at
		  FROM qr_tokens
		 WHERE kind = $1 AND target_id = $2 AND revoked_at IS NULL
		 ORDER BY created_at DESC, id DESC
		 LIMIT 1`, string(kind), targetID,
	).Scan(&t.Code, &k, &t.TargetID, &t.IssuedBy, &t.ExpiresAt, &t.RevokedAt, &t.CreatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		// 「没有有效码」不是错误，调用方据此新建。
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("store: 查询有效二维码失败: %w", err)
	}
	t.Kind = qr.Kind(k)
	return &t, nil
}

// ListActiveByTarget 实现 qr.Repo。
func (r *QRMemoryRepo) ListActiveByTarget(_ context.Context, kind qr.Kind, targetID int64) (*qr.Token, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()

	var best *qr.Token
	for _, t := range r.rows {
		if t.Kind != kind || t.TargetID != targetID || t.RevokedAt != nil {
			continue
		}
		// 取最新：created_at 大的优先，相同则 id 无关（内存实现没有 id），
		// 用 code 字典序兜底保证确定性。
		if best == nil || t.CreatedAt.After(best.CreatedAt) ||
			(t.CreatedAt.Equal(best.CreatedAt) && t.Code > best.Code) {
			best = t
		}
	}
	if best == nil {
		return nil, nil
	}
	cp := *best
	return &cp, nil
}

// ---------- 内存实现 ----------

// QRMemoryRepo 是 qr.Repo 的内存实现（单测与无库本地开发用）。
type QRMemoryRepo struct {
	mu   sync.RWMutex
	rows map[string]*qr.Token
}

// NewQRMemoryRepo 构造空的内存仓储。
func NewQRMemoryRepo() *QRMemoryRepo {
	return &QRMemoryRepo{rows: make(map[string]*qr.Token)}
}

// 编译期确认。
var _ qr.Repo = (*QRMemoryRepo)(nil)

// Create 实现 qr.Repo。
func (r *QRMemoryRepo) Create(_ context.Context, t *qr.Token) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, exists := r.rows[t.Code]; exists {
		// 随机码撞车概率极低，但撞了就返回错误让上层重试，
		// 而不是静默覆盖掉另一张有效的码。
		return fmt.Errorf("store: 二维码短码重复")
	}
	cp := *t
	r.rows[t.Code] = &cp
	return nil
}

// FindByCode 实现 qr.Repo。
func (r *QRMemoryRepo) FindByCode(_ context.Context, code string) (*qr.Token, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	t, ok := r.rows[code]
	if !ok {
		return nil, qr.ErrTokenNotFound
	}
	cp := *t
	return &cp, nil
}

// Revoke 实现 qr.Repo。
func (r *QRMemoryRepo) Revoke(_ context.Context, code string, at time.Time) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	t, ok := r.rows[code]
	if !ok {
		return qr.ErrTokenNotFound
	}
	if t.RevokedAt == nil {
		at := at
		t.RevokedAt = &at
	}
	return nil
}

// RevokeByTarget 实现 qr.Repo。
func (r *QRMemoryRepo) RevokeByTarget(_ context.Context, kind qr.Kind, targetID int64, at time.Time) (int64, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	var n int64
	// 按码排序保证遍历顺序稳定（map 遍历是随机的，测试会抖）。
	codes := make([]string, 0, len(r.rows))
	for c := range r.rows {
		codes = append(codes, c)
	}
	sort.Strings(codes)
	for _, c := range codes {
		t := r.rows[c]
		if t.Kind != kind || t.TargetID != targetID || t.RevokedAt != nil {
			continue
		}
		at := at
		t.RevokedAt = &at
		n++
	}
	return n, nil
}
