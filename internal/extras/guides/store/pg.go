package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"nongyu-backend-plus/internal/extras/guides"
)

// PGRepo 是 guides.Repo 的 PostgreSQL 实现。
//
// 与 MemoryRepo 行为对齐：
//   - Get 不存在返回 guides.ErrNotFound
//   - MarkSeen 取较大版本（不倒退）
//   - SeenVersion 无记录返回 0
type PGRepo struct {
	pool  *pgxpool.Pool
	nowFn func() time.Time
}

// 编译期断言。
var _ guides.Repo = (*PGRepo)(nil)

// NewPGRepo 构造 PG 仓储。
func NewPGRepo(pool *pgxpool.Pool, now func() time.Time) *PGRepo {
	if now == nil {
		now = time.Now
	}
	return &PGRepo{pool: pool, nowFn: now}
}

// Get 按 key 取一份配置。
func (r *PGRepo) Get(ctx context.Context, key string) (*guides.Guide, error) {
	const q = `
SELECT guide_key, version, enabled, target_page, skippable, steps
FROM guides WHERE guide_key = $1`

	var g guides.Guide
	var targetPage *string
	var stepsRaw []byte
	err := r.pool.QueryRow(ctx, q, key).Scan(
		&g.GuideKey, &g.Version, &g.Enabled, &targetPage, &g.Skippable, &stepsRaw,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, guides.ErrNotFound
		}
		return nil, fmt.Errorf("guides: 查询失败：%w", err)
	}
	if targetPage != nil {
		g.TargetPage = *targetPage
	}
	steps, err := guides.ParseSteps(stepsRaw)
	if err != nil {
		// 库里的配置结构不合法属于运维/写入问题，但读路径不该 500：
		// 返回错误由上层决定（当前实现让上层按 500 处理，便于暴露脏数据）。
		return nil, err
	}
	g.Steps = steps
	return &g, nil
}

// Upsert 写入/更新一份配置。
func (r *PGRepo) Upsert(ctx context.Context, g *guides.Guide) error {
	steps, err := json.Marshal(g.Steps)
	if err != nil {
		return fmt.Errorf("guides: steps 序列化失败：%w", err)
	}
	const q = `
INSERT INTO guides (guide_key, version, enabled, target_page, skippable, steps, updated_at)
VALUES ($1,$2,$3,$4,$5,$6,$7)
ON CONFLICT (guide_key) DO UPDATE SET
    version     = EXCLUDED.version,
    enabled     = EXCLUDED.enabled,
    target_page = EXCLUDED.target_page,
    skippable   = EXCLUDED.skippable,
    steps       = EXCLUDED.steps,
    updated_at  = EXCLUDED.updated_at`

	var targetPage *string
	if g.TargetPage != "" {
		targetPage = &g.TargetPage
	}
	if _, err := r.pool.Exec(ctx, q,
		g.GuideKey, g.Version, g.Enabled, targetPage, g.Skippable, steps, r.nowFn(),
	); err != nil {
		return fmt.Errorf("guides: 写入失败：%w", err)
	}
	return nil
}

// MarkSeen 记录已见版本（取较大者，不倒退）。
//
// 用 GREATEST 而不是「先读后写」：并发两次上报不同版本时，
// 读-改-写会丢更新；一条 SQL 原子比较才能保证「不倒退」。
func (r *PGRepo) MarkSeen(ctx context.Context, userID int64, key string, version int, skipped bool) error {
	const q = `
INSERT INTO guide_seen (user_id, guide_key, seen_version, skipped, first_seen_at, last_seen_at)
VALUES ($1,$2,$3,$4,$5,$5)
ON CONFLICT (user_id, guide_key) DO UPDATE SET
    seen_version  = GREATEST(guide_seen.seen_version, EXCLUDED.seen_version),
    skipped       = EXCLUDED.skipped,
    last_seen_at  = EXCLUDED.last_seen_at`

	if _, err := r.pool.Exec(ctx, q, userID, key, version, skipped, r.nowFn()); err != nil {
		return fmt.Errorf("guides: 记录已见版本失败：%w", err)
	}
	return nil
}

// SeenVersion 返回已见最高版本；无记录返回 0。
func (r *PGRepo) SeenVersion(ctx context.Context, userID int64, key string) (int, error) {
	const q = `SELECT seen_version FROM guide_seen WHERE user_id = $1 AND guide_key = $2`
	var v int
	err := r.pool.QueryRow(ctx, q, userID, key).Scan(&v)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return 0, nil
		}
		return 0, fmt.Errorf("guides: 查询已见版本失败：%w", err)
	}
	return v, nil
}
