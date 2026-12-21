package chat

import (
	"context"
	"time"

	"nongyu-backend-plus/internal/pagination"
)

// Repo 是聊天域的仓储接口。内存与 PostgreSQL 各一个实现（见 chat/store）。
//
// 约定：
//   - 「不存在」一律返回 apperr.CodeNotFound；
//   - 授权（谁能看 / 谁能改）由 Service 判定，仓储只保证**原子性**：
//     seq 分配、人数上限、幂等创建、owner 转让这些「读-改-写」必须在一个事务 / 一把锁里完成，
//     放在 Service 里先查后写在并发下会放过两条。
type Repo interface {
	// GetOrCreateDirect 幂等地取得 a、b 之间唯一的单聊（direct_key = "<小id>:<大id>"）。
	// created=true 表示本次调用新建了它；并发调用只会有一个得到 true。
	GetOrCreateDirect(ctx context.Context, a, b int64) (conv *Conversation, created bool, err error)

	// CreateGroup 建群：ownerID 为 owner，memberIDs 为普通成员（调用方已去重、剔除 owner）。
	CreateGroup(ctx context.Context, ownerID int64, title string, memberIDs []int64) (*Conversation, error)

	GetConversation(ctx context.Context, id int64) (*Conversation, error)

	// ListMembers 按 (joined_at, user_id) 升序返回成员。
	ListMembers(ctx context.Context, convID int64) ([]Member, error)

	// AddMembers 原子地加人：已在群的忽略，返回**实际新增**的 id；
	// 加完后总人数超过 maxMembers 则整体回滚并返回 CodeValidationFailed。
	// 新成员的 last_read_seq 置为当前 last_seq（入群前的历史不算未读）。
	AddMembers(ctx context.Context, convID int64, userIDs []int64, maxMembers int) ([]int64, error)

	// RemoveMember 物理删除成员行；若被删的是 owner，则所有权转给
	// 「加入最早的其他成员」并返回其 id，没有其他成员时返回 0（会话保留但无人可访问）。
	// 成员不存在返回 CodeNotFound。
	RemoveMember(ctx context.Context, convID, userID int64) (newOwnerID int64, err error)

	// AppendMessage 在**同一事务**里：分配会话内下一个 seq、落消息、
	// 把发送者的 last_read_seq 推进到该 seq。发送者不是成员返回 CodeNotFound。
	// ClientMsgID 非空且同 (会话,发送者,ClientMsgID) 已存在时，返回已有那条且 created=false
	// （且不消耗 seq）。
	AppendMessage(ctx context.Context, in AppendInput) (msg *Message, created bool, err error)

	// MessagesBefore 返回 seq < beforeSeq 的消息，seq 倒序；beforeSeq<=0 表示从最新开始。
	MessagesBefore(ctx context.Context, convID, beforeSeq int64, limit int) ([]Message, error)
	// MessagesAfter 返回 seq > afterSeq 的消息，seq 升序。
	MessagesAfter(ctx context.Context, convID, afterSeq int64, limit int) ([]Message, error)

	// GetMessage 按 id 取一条消息（撤回前要做发送者与时间窗校验）。
	// 不存在返回 CodeNotFound。
	GetMessage(ctx context.Context, convID, messageID int64) (*Message, error)

	// FindMessageByAttachmentKey 按附件对象 key 反查带该附件的消息。
	//
	// 附件下载鉴权用：拿到 key 后要知道它属于哪个会话，才能校验当前用户是不是成员。
	// 撤回会把 attachment_key 清空，因此已撤回的消息查不到（按「尚未发送」处理）。
	// 不存在返回 CodeNotFound。
	FindMessageByAttachmentKey(ctx context.Context, attachmentKey string) (*Message, error)

	// RecallMessage 把消息标记为已撤回：设 recalled_at、清空 body 与 attachment_key。
	//
	// **只清内容，不删行、不动 seq**：seq 是排序/翻页/已读的唯一依据，
	// 重排会让客户端已读位置与 sinceSeq 补发全部错乱。
	// 已撤回的消息再撤回返回 created=false（幂等）。
	RecallMessage(ctx context.Context, convID, messageID int64, at time.Time) (msg *Message, changed bool, err error)

	// AdvanceRead 只前进不后退：seq 超过会话 last_seq 时按 last_seq 截断。
	// 返回成员当前的已读位置，以及本次是否真的推进了。
	AdvanceRead(ctx context.Context, convID, userID, seq int64) (cur int64, advanced bool, err error)

	// ListConversations 按 (last_message_at, id) 倒序返回我的会话；
	// after 非零时只返回严格排在它之后的。调用方要「多取一条」判断是否还有下一页。
	ListConversations(ctx context.Context, userID int64, after pagination.Cursor, limit int) ([]ConversationSummary, error)

	// ---- 群管理（migrations/0034）----

	// SetMemberRole 修改成员角色。不存在返回 CodeNotFound。
	//
	// 转让群主是两次调用（原群主降级 + 新群主升级），由服务层在
	// 同一事务语义下完成——但本接口不提供事务，所以服务层的顺序
	// 必须是「先升新群主，再降原群主」，失败时不会出现无群主的群。
	SetMemberRole(ctx context.Context, convID, userID int64, role Role) error

	// SetConversationOwner 同步会话的 owner_id（转让群主时用）。
	SetConversationOwner(ctx context.Context, convID, ownerID int64) error

	// SetGroupMutedUntil 设置全群禁言截止时间（零值表示解除）。
	SetGroupMutedUntil(ctx context.Context, convID int64, until time.Time) error

	// SetMemberMutedUntil 设置单个成员的禁言截止时间（零值表示解除）。
	SetMemberMutedUntil(ctx context.Context, convID, userID int64, until time.Time) error

	// SetConversationDissolved 标记群解散（零值表示撤销解散）。
	SetConversationDissolved(ctx context.Context, convID int64, at time.Time) error

	// UpdateGroupInfo 改群名与公告。空串表示清空。
	UpdateGroupInfo(ctx context.Context, convID int64, title, notice string) error

	// SetJoinPolicy 修改群的加入策略。不存在返回 CodeNotFound。
	SetJoinPolicy(ctx context.Context, convID int64, policy JoinPolicy) error

	// ---- 搜索（migrations/0036）----

	// SearchGroups 按「群名模糊 / 精确群 id」搜可被搜索的群。
	//
	// 只返回 type=group、searchable=true 且未解散的群。
	// 排序：精确命中群 id 的排第一，其余按群名。
	SearchGroups(ctx context.Context, q string, limit int) ([]GroupSearchHit, error)

	// SetConversationSearchable 设置群是否可被搜索。不存在返回 CodeNotFound。
	SetConversationSearchable(ctx context.Context, convID int64, searchable bool) error

	// ---- 管理端群管理（2026-12-15）----

	// AdminListGroups 是管理端的群列表（不筛 searchable，管理端要看全部）。
	//
	//   - q 非空：群名模糊匹配（同时支持精确群 id）
	//   - includeDissolved 为真：含已解散的群（排障要能看到历史）
	//
	// 与 SearchGroups 分开的理由：那是「用户搜群」，只该看到可被搜的活跃群；
	// 这是「管理端看群」，要看全部（含已关搜索、已解散）。
	// 混用一个方法加开关，漏传开关就会让普通用户搜到已解散/已关闭的群。
	AdminListGroups(ctx context.Context, q string, limit int, includeDissolved bool) ([]GroupSearchHit, error)

	// AdminGroupDetail 是管理端群详情（含关闭搜索也看得到）。
	AdminGroupDetail(ctx context.Context, convID int64) (*GroupSearchHit, error)

	// CreateJoinRequest 创建一条待处理申请。
	//
	// 同一个人对同一个群已有 pending 申请时返回已有的那条
	// （created=false），而不是报错——用户重复扫码不该看到失败。
	CreateJoinRequest(ctx context.Context, convID, userID int64, message string) (req *JoinRequest, created bool, err error)

	// ListJoinRequests 按 conversationID 或 userID 过滤（二选一，都用 0 表示不过滤），
	// created_at 倒序。
	//
	// 传 conversationID 是「群主看本群待处理」，传 userID 是「我看自己发出的」。
	ListJoinRequests(ctx context.Context, convID, userID int64, status JoinRequestStatus, limit int) ([]JoinRequest, error)

	// FindJoinRequest 取单条。不存在返回 CodeNotFound。
	FindJoinRequest(ctx context.Context, id int64) (*JoinRequest, error)

	// HandleJoinRequest 原子地把 pending 改成 accepted/rejected 并记录处理人。
	//
	// **只对 pending 生效**：已经处理过的申请再处理一次返回 CodeValidationFailed，
	// 避免「群主点了同意、管理员又点了拒绝」这种互相覆盖。
	HandleJoinRequest(ctx context.Context, id, handledBy int64, status JoinRequestStatus) (*JoinRequest, error)

	// CancelJoinRequest 申请人撤回自己的待处理申请。
	//
	// 只能撤回自己的、且只能撤回 pending：别人不能替你撤，
	// 已处理的也不能撤（否则等于把已生效的决定抹掉）。
	CancelJoinRequest(ctx context.Context, id, userID int64) error

	// UnreadTotal 返回我所有会话未读数之和。
	UnreadTotal(ctx context.Context, userID int64) (int64, error)
}
