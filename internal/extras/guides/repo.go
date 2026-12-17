package guides

import "context"

// Repo 是引导配置与已见状态的持久化接缝。
//
// 业务域只定义接口；实现放本域 store/ 子包（PG + 内存），
// 由装配层按是否配了 DATABASE_URL 选择。
type Repo interface {
	// Get 按 key 取一份配置；不存在返回 ErrNotFound。
	Get(ctx context.Context, key string) (*Guide, error)

	// Upsert 写入/更新一份配置（管理端用）。
	//
	// 按 key 幂等覆盖：配置是「一份文档」而非「版本历史」，
	// 客户端只看最新版本号（version 存在 Guide 里）。
	Upsert(ctx context.Context, g *Guide) error

	// MarkSeen 记录「某用户看到/跳过了某 guide 的某版本」。
	//
	// 语义是「取较大者」：同一用户多次上报时只在 seen_version 更高时覆盖，
	// 避免「先报 version 2 再报 version 1」把状态倒退。
	MarkSeen(ctx context.Context, userID int64, key string, version int, skipped bool) error

	// SeenVersion 返回某用户对某 guide 已见的最高版本；没记录返回 0。
	SeenVersion(ctx context.Context, userID int64, key string) (int, error)
}
