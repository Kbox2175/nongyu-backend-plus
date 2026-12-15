// Package chat 是「实时聊天」业务域：单聊 / 群聊、消息持久化、已读位置、图片消息，
// 以及基于 WebSocket 的实时投递。
//
// 架构约束（README「架构约束」）：
//   - 本包只依赖 apperr / platform / pagination / gin / coder/websocket，
//     **不 import server / app / identity / friend 等其它业务域**。
//     「能不能聊」（是否好友、是否被拉黑）由装配层通过 Options.CanChat 注入；
//   - 进程**无状态**：会话、成员、消息、已读位置全在仓储里；本机内存里唯一允许
//     存在的状态是「当前进程持有的 WebSocket 连接」（Hub）。多实例之间靠 Bus
//     （生产为 Redis pub/sub）广播，因此 Service 从不直接写本地连接。
package chat

import (
	"time"
)

// ConversationType 是会话类型，闭集。
type ConversationType string

const (
	TypeDirect ConversationType = "direct"
	TypeGroup  ConversationType = "group"
)

// Role 是成员在会话里的角色，闭集。
type Role string

const (
	// RoleOwner 群主，一个群有且只有一个。
	RoleOwner Role = "owner"
	// RoleAdmin 管理员：可审批入群、禁言、踢普通成员、改群公告。
	//
	// 但不能踢其他管理员、不能转让群主、不能解散群——
	// 那些是群主专属。管理员是「代群主管事」，不是「第二个群主」。
	RoleAdmin Role = "admin"
	// RoleMember 普通成员。
	RoleMember Role = "member"
)

// CanManage 判断该角色是否能做日常管理（审批/禁言/踢普通成员）。
func (r Role) CanManage() bool {
	return r == RoleOwner || r == RoleAdmin
}

// Kind 是消息类型，闭集。
type Kind string

const (
	KindText  Kind = "text"
	KindImage Kind = "image"
)

// 业务上限。集中成常量，既是校验口径也是测试锁定点。
const (
	MaxGroupMembers  = 200  // 群总人数上限（含群主）
	MaxGroupTitleLen = 50   // 群名 rune 数上限
	MaxTextLen       = 2000 // 文本消息 rune 数上限
	MaxCaptionLen    = 200  // 图片消息附言 rune 数上限
	MaxClientMsgID   = 64   // ClientMsgID 字节数上限

	DefaultHistoryLimit = 30
	MaxHistoryLimit     = 100
	DefaultListLimit    = 20
	MaxListLimit        = 50

	// MaxImageBytes 是单张聊天图片的体积上限。
	MaxImageBytes = 5 << 20
	// attachmentURLTTL 是图片预签名 URL 的有效期。刻意取短：已签发的 URL
	// 在过期前无法回收，聊天图片又是私密内容。
	attachmentURLTTL = 5 * time.Minute
)

// Conversation 是一个会话。
//
// LastSeq 既是会话内最后一条消息的序号，也是下一条消息分配序号的计数器；
// 消息排序、游标、已读位置全部以 seq 为准，不依赖时间戳（时钟会回拨、同刻会撞）。
type Conversation struct {
	ID            int64
	Type          ConversationType
	Title         string
	OwnerID       int64
	LastSeq       int64
	LastMessageAt time.Time
	CreatedAt     time.Time
	// JoinPolicy 决定扫码入群的行为：open 直接进，approval 需审批。
	//
	// 只对群有意义；单聊恒为 approval（实际上单聊不走加群流程）。
	JoinPolicy JoinPolicy
	// Notice 是群公告，仅群主/管理员可改。
	Notice string
	// MutedUntil 是全群禁言截止时间；零值表示未禁言。
	//
	// 用截止时间而不是布尔开关：布尔需要有人记得去关，
	// 实际会变成「禁了忘了开」。截止时间让禁言天然有边界。
	MutedUntil time.Time
	// DissolvedAt 是解散时间；非零表示已解散。
	//
	// 软删：误解散不可恢复是事故，且解散的群可能涉及举报，
	// 需要事后查证。硬删会把证据一起抹掉。
	DissolvedAt time.Time
	// Searchable 表示该群是否可被群搜索命中（2026-12-14）。
	// 默认 true；群主/管理员可关闭。单聊恒为 false（不会被搜到）。
	Searchable bool
}

// GroupSearchHit 是群搜索结果的一行（仓储层返回的原始形状）。
type GroupSearchHit struct {
	ID          int64
	Title       string
	OwnerID     int64
	MemberCount int
	// Exact 表示这是「纯数字精确匹配到群 id」的那一条。
	Exact bool
	// Searchable / Dissolved 只在管理端视图（AdminListGroups / AdminGroupDetail）
	// 里取真实值；用户搜索恒为 true / false（因为已筛掉）。
	Searchable bool
	Dissolved  bool
}

// Muted 判断群当前是否处于全群禁言状态。
func (c *Conversation) Muted(now time.Time) bool {
	return !c.MutedUntil.IsZero() && now.Before(c.MutedUntil)
}

// Dissolved 判断群是否已解散。
func (c *Conversation) Dissolved() bool {
	return !c.DissolvedAt.IsZero()
}

// JoinPolicy 是群的加入策略。
type JoinPolicy string

const (
	// JoinOpen 扫码直接进群。
	JoinOpen JoinPolicy = "open"
	// JoinApproval 扫码生成入群申请，等群主/管理员处理。
	JoinApproval JoinPolicy = "approval"
)

// Valid 判断取值是否合法。
func (p JoinPolicy) Valid() bool {
	return p == JoinOpen || p == JoinApproval
}

// JoinRequestStatus 是入群申请的状态。
type JoinRequestStatus string

const (
	JoinPending   JoinRequestStatus = "pending"
	JoinAccepted  JoinRequestStatus = "accepted"
	JoinRejected  JoinRequestStatus = "rejected"
	JoinCancelled JoinRequestStatus = "cancelled"
)

// JoinRequest 是一条入群申请。
type JoinRequest struct {
	ID             int64
	ConversationID int64
	UserID         int64
	Message        string
	Status         JoinRequestStatus
	HandledBy      int64
	HandledAt      *time.Time
	CreatedAt      time.Time
}

// Member 是会话成员。LastReadSeq 是该成员的已读位置。
type Member struct {
	ConversationID int64
	UserID         int64
	Role           Role
	LastReadSeq    int64
	JoinedAt       time.Time
	// MutedUntil 是该成员被单独禁言的截止时间；零值表示未禁言。
	//
	// 与群的 MutedUntil 取**或**关系：任一生效则该成员不能发言。
	MutedUntil time.Time
}

// Muted 判断该成员当前是否被禁言（单独禁言）。
func (m *Member) Muted(now time.Time) bool {
	return !m.MutedUntil.IsZero() && now.Before(m.MutedUntil)
}

// Message 是一条聊天消息。
type Message struct {
	ID             int64
	ConversationID int64
	Seq            int64
	SenderID       int64
	Kind           Kind
	Body           string
	AttachmentKey  string
	ClientMsgID    string
	CreatedAt      time.Time
	// RecalledAt 非零表示这条消息已被撤回。
	//
	// 撤回是**软删**：保留这行、保留 seq，只清空 body 与 attachment_key。
	// 保留 seq 是因为它是排序/翻页/已读的唯一依据——重排会让客户端的
	// 已读位置与断线补发全部错乱。
	RecalledAt time.Time
}

// Recalled 报告这条消息是否已撤回。
func (m *Message) Recalled() bool { return !m.RecalledAt.IsZero() }

// ConversationSummary 是「我的会话列表」里的一项（仓储层返回的原始形状）。
type ConversationSummary struct {
	Conversation
	// MyLastReadSeq 是请求者自己的已读位置，unread = LastSeq - MyLastReadSeq。
	MyLastReadSeq int64
	// PeerID 仅单聊有值：对方的用户 id。
	PeerID      int64
	LastMessage *Message
}

// AppendInput 是仓储追加一条消息的入参。
type AppendInput struct {
	ConversationID int64
	SenderID       int64
	Kind           Kind
	Body           string
	AttachmentKey  string
	ClientMsgID    string
	// At 是消息时间；零值时仓储用自己的时钟。
	At time.Time
}

// ---------- 对外 JSON 形状（camelCase） ----------

// MessageView 是客户端看到的消息形状。
type MessageView struct {
	ID             int64     `json:"id"`
	ConversationID int64     `json:"conversationId"`
	Seq            int64     `json:"seq"`
	SenderID       int64     `json:"senderId"`
	Kind           string    `json:"kind"`
	Body           string    `json:"body"`
	AttachmentKey  string    `json:"attachmentKey,omitempty"`
	AttachmentURL  string    `json:"attachmentUrl,omitempty"`
	ClientMsgID    string    `json:"clientMsgId,omitempty"`
	CreatedAt      time.Time `json:"createdAt"`
	// Recalled 表示这条消息已被撤回；此时 Body 为空、AttachmentKey/URL 不出现。
	// 客户端据此渲染成「xxx 撤回了一条消息」的灰字。
	Recalled   bool       `json:"recalled,omitempty"`
	RecalledAt *time.Time `json:"recalledAt,omitempty"`
}

// MemberView 是成员的对外形状。
type MemberView struct {
	UserID      int64     `json:"userId"`
	Role        string    `json:"role"`
	LastReadSeq int64     `json:"lastReadSeq"`
	JoinedAt    time.Time `json:"joinedAt"`
}

// ConversationView 是会话的对外形状。列表项带 lastMessage / unread / peerId；
// 详情额外带 members。
type ConversationView struct {
	ID            int64        `json:"id"`
	Type          string       `json:"type"`
	Title         string       `json:"title"`
	OwnerID       int64        `json:"ownerId"`
	LastSeq       int64        `json:"lastSeq"`
	LastMessageAt time.Time    `json:"lastMessageAt"`
	CreatedAt     time.Time    `json:"createdAt"`
	PeerID        int64        `json:"peerId,omitempty"`
	Unread        int64        `json:"unread"`
	LastMessage   *MessageView `json:"lastMessage,omitempty"`
	Members       []MemberView `json:"members,omitempty"`
}

// ConversationPage 是会话列表的一页。
type ConversationPage struct {
	Items []ConversationView `json:"items"`
	// Next 是下一页游标；空串表示没有更多。
	Next string `json:"next,omitempty"`
}

// UploadResult 是图片上传的结果：key 用于随后发图片消息，url 是短时预览地址。
type UploadResult struct {
	Key string `json:"key"`
	URL string `json:"url"`
}

// SendInput 是发送消息的入参，HTTP 与 WS 共用。
type SendInput struct {
	Kind          string `json:"kind"`
	Body          string `json:"body"`
	AttachmentKey string `json:"attachmentKey"`
	ClientMsgID   string `json:"clientMsgId"`
}
