package store

import (
	"context"

	"github.com/jackc/pgx/v5/pgxpool"

	"nongyu-backend-plus/internal/content/post"
)

// PostRulePGRepo 从 post_rule 表读帖子类型的规则标签。
//
// 与 DetailRulePGRepo 同一口径：每次现查、不做进程内缓存——规则表低频写、
// 量极小，管理员改表后立刻生效；缓存会让「刚加的标签要等重启才生效」。
type PostRulePGRepo struct {
	pool *pgxpool.Pool
}

// NewPostRulePGRepo 构造 PG 规则标签仓库。
func NewPostRulePGRepo(pool *pgxpool.Pool) *PostRulePGRepo {
	return &PostRulePGRepo{pool: pool}
}

// TagsFor 实现 post.PostRuleRepo。
//
// 只返回**已启用类型**的标签：类型被停用后不再接受新发帖，标签也不再生效。
func (r *PostRulePGRepo) TagsFor(ctx context.Context, board post.Board) ([]string, error) {
	rows, err := r.pool.Query(ctx, `
		SELECT r.tag
		  FROM post_rule r
		  JOIN post_types t ON t.code = r.type_code
		 WHERE r.type_code = $1 AND t.enabled
		 ORDER BY r.tag`, string(board))
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]string, 0, 2)
	for rows.Next() {
		var tag string
		if err := rows.Scan(&tag); err != nil {
			return nil, err
		}
		out = append(out, tag)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

// 编译期确认。
var _ post.PostRuleRepo = (*PostRulePGRepo)(nil)
