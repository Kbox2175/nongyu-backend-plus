package chat

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"unicode/utf8"

	"nongyu-backend-plus/internal/apperr"
	"nongyu-backend-plus/internal/pagination"
	"nongyu-backend-plus/internal/platform"
)

// Limiter 是「按用户限频」的注入接缝，接口与 message.Limiter 相同
// （各域不互相 import，故各自声明；装配层同一个限流器可同时满足）。
// nil 表示不限频。返回 error 表示限流后端不可判定：按失败即拒绝处理。
type Limiter interface {
	Allow(ctx context.Context, key string) (bool, error)
}

// SendLimitKey / UploadLimitKey 生成按用户隔离的限流键，导出便于装配层与测试对齐口径。
func SendLimitKey(userID int64) string   { return "chat:send:" + strconv.FormatInt(userID, 10) }
func UploadLimitKey(userID int64) string { return "chat:upload:" + strconv.FormatInt(userID, 10) }

// CanChatFunc 判定 a 与 b 能否聊天（装配层注入「互为好友且未拉黑」）。
//
// 为什么注入而不是本包去查好友表：好友属另一个业务域，业务域之间不得互相 import。
// nil 则一律 false —— fail-closed，装配遗漏只会让聊不起来，不会放行陌生人。
type CanChatFunc func(ctx context.Context, a, b int64) (bool, error)

// UserExistsFunc 判定用户 id 是否真实存在（可选）。
type UserExistsFunc func(ctx context.Context, userID int64) (bool, error)

// Options 是构造 Service 的依赖。
type Options struct {
	// Repo 必填（缺失即 panic：依赖缺失应在装配期暴露）。
	Repo Repo
	// Clock 可为 nil，默认真实时钟。
	Clock platform.Clock
	// Limiter 可为 nil（不限频）。key 形如 chat:send:<uid> / chat:upload:<uid>。
	Limiter Limiter
	// CanChat 单聊 / 拉人入群的准入判定；nil 则一律 false。
	CanChat CanChatFunc
	// UserExists 可选；非 nil 时在 CanChat 通过后再确认对方账号仍存在。
	UserExists UserExistsFunc
	// ObjectStore 可为 nil，此时图片功能关闭。
	ObjectStore platform.ObjectStore
	// Bus 实时事件总线；nil 则只落库不推送（客户端靠 Sync 补）。
	Bus Bus
}

// Service 是聊天域的业务逻辑。
//
// 它从不直接写本地 WebSocket 连接：所有实时事件一律先经 Bus，再由每个进程的 Hub
// 投递给本进程持有的连接。这样内存总线与 Redis 总线行为一致，多实例也不重不漏。
type Service struct {
	repo       Repo
	clock      platform.Clock
	limiter    Limiter
	canChat    CanChatFunc
	userExists UserExistsFunc
	objects    platform.ObjectStore
	bus        Bus
	// qrIssuer 是二维码签发能力（见 join.go 的 QRIssuer）。
	// 为 nil 时群码端点返回「能力未启用」，其余功能不受影响。
	qrIssuer QRIssuer
	// moderator 是敏感词审核器（见 moderation.go）。
	// 为 nil 时不做审核（本地开发与测试不该因为缺词库就发不出消息）。
	moderator Moderator
}

// New 构造 Service。
func New(opts Options) *Service {
	if opts.Repo == nil {
		panic("chat: Options.Repo 必填")
	}
	if opts.Clock == nil {
		opts.Clock = platform.NewRealClock()
	}
	return &Service{
		repo: opts.Repo, clock: opts.Clock, limiter: opts.Limiter,
		canChat: opts.CanChat, userExists: opts.UserExists,
		objects: opts.ObjectStore, bus: opts.Bus,
	}
}

func notFound() error {
	return apperr.Errorf(apperr.CodeNotFound, "会话不存在")
}

// ---------- 会话 ----------

// ConversationByID 取会话元信息，**不做成员校验**。
//
// 仅供装配层的扫码解析使用：扫码时调用方还不是群成员，
// 但需要展示「群名 + 人数」让用户决定要不要进。
//
// 刻意不暴露给 HTTP 层：这个入口绕过所有权限判断，
// 一旦被业务 handler 直接调用就是越权。它只在进程内被解析器使用，
// 且解析器只取 Title 与人数，不返回消息内容。
func (s *Service) ConversationByID(ctx context.Context, convID int64) (*Conversation, error) {
	if convID <= 0 {
		return nil, notFound()
	}
	return s.repo.GetConversation(ctx, convID)
}

// MemberCount 返回群成员数（不做成员校验，理由同上）。
func (s *Service) MemberCount(ctx context.Context, convID int64) (int, error) {
	members, err := s.repo.ListMembers(ctx, convID)
	if err != nil {
		return 0, err
	}
	return len(members), nil
}

// IsMember 判断某用户是否在会话里。
//
// 供扫码解析展示「已在群内」用；调用方是装配层的解析器。
func (s *Service) IsMember(ctx context.Context, convID, userID int64) (bool, error) {
	members, err := s.repo.ListMembers(ctx, convID)
	if err != nil {
		return false, err
	}
	return isMember(members, userID), nil
}

// OpenDirect 打开（必要时创建）我与 peer 的单聊，幂等。
func (s *Service) OpenDirect(ctx context.Context, me, peer int64) (*ConversationView, error) {
	if me <= 0 || peer <= 0 {
		return nil, apperr.Errorf(apperr.CodeValidationFailed, "用户 id 非法")
	}
	if peer == me {
		return nil, apperr.Errorf(apperr.CodeSelfSendForbidden, "不能和自己聊天")
	}
	if err := s.requireCanChat(ctx, me, peer); err != nil {
		return nil, err
	}
	conv, created, err := s.repo.GetOrCreateDirect(ctx, me, peer)
	if err != nil {
		return nil, err
	}
	if created {
		s.publish(ctx, []int64{me, peer}, Event{Type: EventConversation, ConversationID: conv.ID, Reason: ReasonCreated})
	}
	return s.detail(ctx, me, conv.ID)
}

// CreateGroup 建群，创建者为 owner。
func (s *Service) CreateGroup(ctx context.Context, me int64, title string, memberIDs []int64) (*ConversationView, error) {
	title = strings.TrimSpace(title)
	if n := utf8.RuneCountInString(title); n < 1 || n > MaxGroupTitleLen {
		return nil, apperr.Errorf(apperr.CodeValidationFailed, "群名需为 1~%d 个字符", MaxGroupTitleLen)
	}
	ids, err := normalizeIDs(memberIDs, me)
	if err != nil {
		return nil, err
	}
	if len(ids) < 1 || len(ids) > MaxGroupMembers-1 {
		return nil, apperr.Errorf(apperr.CodeValidationFailed, "群成员需为 1~%d 人（不含自己）", MaxGroupMembers-1)
	}
	for _, id := range ids {
		if err := s.requireCanChat(ctx, me, id); err != nil {
			// 不透露是哪一个不满足，避免借此探测好友 / 拉黑关系。
			return nil, err
		}
	}
	conv, err := s.repo.CreateGroup(ctx, me, title, ids)
	if err != nil {
		return nil, err
	}
	s.publish(ctx, append([]int64{me}, ids...), Event{Type: EventConversation, ConversationID: conv.ID, Reason: ReasonCreated})
	return s.detail(ctx, me, conv.ID)
}

// AddMembers 群主拉人入群。
func (s *Service) AddMembers(ctx context.Context, me, convID int64, ids []int64) (*ConversationView, error) {
	conv, members, err := s.access(ctx, me, convID)
	if err != nil {
		return nil, err
	}
	if conv.Type != TypeGroup {
		return nil, apperr.Errorf(apperr.CodeValidationFailed, "单聊不能加人")
	}
	if !isOwner(members, me) {
		return nil, apperr.Errorf(apperr.CodeForbidden, "仅群主可以拉人")
	}
	norm, err := normalizeIDs(ids, me)
	if err != nil {
		return nil, err
	}
	in := map[int64]bool{}
	for _, m := range members {
		in[m.UserID] = true
	}
	var fresh []int64
	for _, id := range norm {
		if !in[id] {
			fresh = append(fresh, id)
		}
	}
	if len(norm) == 0 {
		return nil, apperr.Errorf(apperr.CodeValidationFailed, "userIds 不能为空")
	}
	if len(members)+len(fresh) > MaxGroupMembers {
		return nil, apperr.Errorf(apperr.CodeValidationFailed, "群人数不能超过 %d", MaxGroupMembers)
	}
	for _, id := range fresh {
		if err := s.requireCanChat(ctx, me, id); err != nil {
			return nil, err
		}
	}
	if len(fresh) > 0 {
		added, err := s.repo.AddMembers(ctx, convID, fresh, MaxGroupMembers)
		if err != nil {
			return nil, err
		}
		if len(added) > 0 {
			// 新成员收到「created」（多了一个会话），老成员收到「members_changed」。
			s.publish(ctx, added, Event{Type: EventConversation, ConversationID: convID, Reason: ReasonCreated})
			s.publish(ctx, memberIDs(members), Event{Type: EventConversation, ConversationID: convID, Reason: ReasonMembersChanged})
		}
	}
	return s.detail(ctx, me, convID)
}

// RemoveMember 退群（target==me）或群主踢人。
func (s *Service) RemoveMember(ctx context.Context, me, convID, target int64) error {
	conv, members, err := s.access(ctx, me, convID)
	if err != nil {
		return err
	}
	if conv.Type != TypeGroup {
		return apperr.Errorf(apperr.CodeValidationFailed, "单聊不能退出或移除成员")
	}
	if target != me {
		if !isOwner(members, me) {
			return apperr.Errorf(apperr.CodeForbidden, "仅群主可以移除成员")
		}
		if !isMember(members, target) {
			return apperr.Errorf(apperr.CodeNotFound, "该用户不在群里")
		}
	}
	if _, err := s.repo.RemoveMember(ctx, convID, target); err != nil {
		return err
	}
	var rest []int64
	for _, m := range members {
		if m.UserID != target {
			rest = append(rest, m.UserID)
		}
	}
	s.publish(ctx, []int64{target}, Event{Type: EventConversation, ConversationID: convID, Reason: ReasonRemoved})
	s.publish(ctx, rest, Event{Type: EventConversation, ConversationID: convID, Reason: ReasonMembersChanged})
	return nil
}

// GetConversation 返回会话详情（含成员及各自 lastReadSeq）。非成员一律 404。
func (s *Service) GetConversation(ctx context.Context, me, convID int64) (*ConversationView, error) {
	return s.detail(ctx, me, convID)
}

// ListConversations 按 (last_message_at, id) 倒序游标分页列出我的会话。
func (s *Service) ListConversations(ctx context.Context, me int64, cursor string, limit int) (*ConversationPage, error) {
	after, ok := pagination.Decode(cursor)
	if !ok {
		return nil, apperr.Errorf(apperr.CodeInvalidCursor, "游标无法解析")
	}
	if limit <= 0 {
		limit = DefaultListLimit
	}
	if limit > MaxListLimit {
		limit = MaxListLimit
	}
	rows, err := s.repo.ListConversations(ctx, me, after, limit+1)
	if err != nil {
		return nil, err
	}
	page := &ConversationPage{Items: make([]ConversationView, 0, len(rows))}
	if len(rows) > limit {
		rows = rows[:limit]
		last := rows[len(rows)-1]
		page.Next = pagination.Encode(pagination.Cursor{Time: last.LastMessageAt, ID: last.ID})
	}
	for _, r := range rows {
		page.Items = append(page.Items, s.summaryView(ctx, r))
	}
	return page, nil
}

// UnreadTotal 返回我所有会话的未读总数。
func (s *Service) UnreadTotal(ctx context.Context, me int64) (int64, error) {
	return s.repo.UnreadTotal(ctx, me)
}

// ---------- 消息 ----------

// Send 发送一条消息（HTTP 与 WS 共用）。
//
// 重复的 ClientMsgID 返回已有那条，且不再向任何人投递。
func (s *Service) Send(ctx context.Context, me, convID int64, in SendInput) (*MessageView, error) {
	conv, members, err := s.access(ctx, me, convID)
	if err != nil {
		return nil, err
	}

	// 群解散后谁都不能发——包括群主。
	//
	// 解散是「这个群结束了」，不是「普通成员被禁言」。若群主还能发，
	// 群会变成群主的个人公告板，与「已解散」的语义矛盾。
	if conv.Dissolved() {
		return nil, apperr.Errorf(apperr.CodeForbidden, "群已解散，无法发送消息")
	}

	// 禁言检查：全群禁言与管理权、单人禁言取或关系。
	//
	// 放在 Send 而不是 handler：这是业务规则，且将来若有别的发消息入口
	// （如系统消息转发）也要受同一约束。
	if err := checkMuted(conv, members, me, s.clock.Now()); err != nil {
		return nil, err
	}

	kind, body, err := s.validateSend(me, in)
	if err != nil {
		return nil, err
	}

	// 敏感词审核：命中即拒发（见 moderation.go 对「拒发 vs 待审」的取舍）。
	//
	// 位置放在 validateSend 之后、限流之前：
	//   - 之后：先保证 kind/长度合法，再做内容审核（审核要读 body）
	//   - 之前：被审核拦下的消息不消耗用户配额
	if err := s.checkModeration(body); err != nil {
		return nil, err
	}

	if err := s.allow(ctx, SendLimitKey(me)); err != nil {
		return nil, err
	}
	if conv.Type == TypeDirect {
		// 每次发送都重新判定：好友被删 / 拉黑后立即不能发，而历史仍可读。
		for _, m := range members {
			if m.UserID != me {
				if err := s.requireCanChat(ctx, me, m.UserID); err != nil {
					return nil, err
				}
			}
		}
	}
	if kind == KindImage && s.objects != nil {
		if _, err := s.objects.Stat(ctx, in.AttachmentKey); err != nil {
			if errors.Is(err, platform.ErrObjectNotFound) {
				return nil, apperr.Errorf(apperr.CodeValidationFailed, "附件不存在，请先上传")
			}
			return nil, err
		}
	}
	msg, created, err := s.repo.AppendMessage(ctx, AppendInput{
		ConversationID: convID, SenderID: me, Kind: kind, Body: body,
		AttachmentKey: in.AttachmentKey, ClientMsgID: in.ClientMsgID, At: s.clock.Now(),
	})
	if err != nil {
		return nil, err
	}
	view := s.messageView(ctx, msg)
	if created {
		// 含发送者自己：多端同步。
		s.publish(ctx, memberIDs(members), Event{Type: EventMessage, ConversationID: convID, Message: &view})
	}
	return &view, nil
}

// History 返回 seq < beforeSeq 的消息（倒序）；beforeSeq<=0 从最新开始。
func (s *Service) History(ctx context.Context, me, convID, beforeSeq int64, limit int) ([]MessageView, error) {
	if _, _, err := s.access(ctx, me, convID); err != nil {
		return nil, err
	}
	msgs, err := s.repo.MessagesBefore(ctx, convID, beforeSeq, clampLimit(limit))
	if err != nil {
		return nil, err
	}
	return s.messageViews(ctx, msgs), nil
}

// Sync 返回 seq > afterSeq 的消息（升序），供断线重连补发。
func (s *Service) Sync(ctx context.Context, me, convID, afterSeq int64, limit int) ([]MessageView, error) {
	if _, _, err := s.access(ctx, me, convID); err != nil {
		return nil, err
	}
	if afterSeq < 0 {
		afterSeq = 0
	}
	msgs, err := s.repo.MessagesAfter(ctx, convID, afterSeq, clampLimit(limit))
	if err != nil {
		return nil, err
	}
	return s.messageViews(ctx, msgs), nil
}

// SyncPage 是 WS `sync` 帧用的补发方法：除消息外还带回「还有没有更多」
// 与「会话当前 last_seq」。
//
// 与 Sync 分开而不是给它加返回值：Sync 的语义是「给我这批消息」，
// 调用方（HTTP 端点）只关心消息本身。补发需要额外两个信息才能
// 正确分页与判断同步完成，那是另一个关注点。
//
// hasMore 的判断方式是**多取一条**：请求 limit+1 条，若真拿到
// limit+1 条就说明还有更多，返回时截掉多的那条。这样只需一次查询。
func (s *Service) SyncPage(ctx context.Context, me, convID, afterSeq int64, limit int) (msgs []MessageView, hasMore bool, lastSeq int64, err error) {
	conv, _, err := s.access(ctx, me, convID)
	if err != nil {
		return nil, false, 0, err
	}
	if afterSeq < 0 {
		afterSeq = 0
	}
	if limit <= 0 || limit > 500 {
		limit = 100
	}

	rows, err := s.repo.MessagesAfter(ctx, convID, afterSeq, limit+1)
	if err != nil {
		return nil, false, 0, err
	}
	if len(rows) > limit {
		hasMore = true
		rows = rows[:limit]
	}
	return s.messageViews(ctx, rows), hasMore, conv.LastSeq, nil
}

// MarkRead 把我的已读位置推进到 seq（只前进，不超过 last_seq），返回当前位置。
// 有推进时向其他成员发 read 回执。
func (s *Service) MarkRead(ctx context.Context, me, convID, seq int64) (int64, error) {
	if seq < 0 {
		return 0, apperr.Errorf(apperr.CodeValidationFailed, "seq 非法")
	}
	_, members, err := s.access(ctx, me, convID)
	if err != nil {
		return 0, err
	}
	cur, advanced, err := s.repo.AdvanceRead(ctx, convID, me, seq)
	if err != nil {
		return 0, err
	}
	if advanced {
		var others []int64
		for _, m := range members {
			if m.UserID != me {
				others = append(others, m.UserID)
			}
		}
		s.publish(ctx, others, Event{Type: EventRead, ConversationID: convID, UserID: me, Seq: cur})
	}
	return cur, nil
}

// ---------- 图片上传 ----------

// sniffLen 是内容嗅探需要的头部字节数（http.DetectContentType 只看前 512 字节）。
const sniffLen = 512

var imageExt = map[string]string{
	"image/jpeg": "jpg",
	"image/png":  "png",
	"image/gif":  "gif",
	"image/webp": "webp",
}

// UploadAttachment 上传一张聊天图片。
//
// 只信内容嗅探，不信文件名与客户端声明的 Content-Type；体积用 LimitReader 兜底，
// 声称的 size 不可信。key 带 chat/<me>/ 前缀：图片归属靠前缀表达（无状态，
// 不在进程内记「谁传了哪个 key」），发消息时校验前缀即可防止盗用别人的图。
// ObjectStore 为 nil（功能未开启）返回 CodeNotFound。filename 仅作占位，
// 扩展名由嗅探结果决定。
func (s *Service) UploadAttachment(ctx context.Context, me int64, r io.Reader, size int64, filename string) (*UploadResult, error) {
	_ = filename
	if s.objects == nil {
		return nil, apperr.Errorf(apperr.CodeNotFound, "图片功能未开启")
	}
	if size > MaxImageBytes {
		return nil, apperr.Errorf(apperr.CodePayloadTooLarge, "图片不能超过 %dMB", MaxImageBytes>>20)
	}
	if err := s.allow(ctx, UploadLimitKey(me)); err != nil {
		return nil, err
	}
	data, err := io.ReadAll(io.LimitReader(r, MaxImageBytes+1))
	if err != nil {
		return nil, apperr.Errorf(apperr.CodeValidationFailed, "读取上传内容失败")
	}
	if len(data) > MaxImageBytes {
		return nil, apperr.Errorf(apperr.CodePayloadTooLarge, "图片不能超过 %dMB", MaxImageBytes>>20)
	}
	head := data
	if len(head) > sniffLen {
		head = head[:sniffLen]
	}
	ct := http.DetectContentType(head)
	ext, ok := imageExt[ct]
	if !ok {
		return nil, apperr.Errorf(apperr.CodeUnsupportedMedia, "仅支持 jpeg/png/gif/webp 图片")
	}
	var rnd [16]byte
	if _, err := rand.Read(rnd[:]); err != nil {
		return nil, err
	}
	key := attachmentPrefix(me) + hex.EncodeToString(rnd[:]) + "." + ext
	if _, err := s.objects.Put(ctx, key, bytes.NewReader(data), int64(len(data)), ct); err != nil {
		return nil, err
	}
	return &UploadResult{Key: key, URL: attachmentURL(key)}, nil
}

// attachmentURL 返回聊天附件的后端相对路径（客户端自行拼 BASE_URL 并带 Bearer 访问）。
//
// 不再用 MinIO 预签名直链：聊天图片是私密内容，直链绕过「当前用户是不是会话成员」
// 的校验，签出去之后在过期前也收不回来（2026-12-21）。
func attachmentURL(key string) string {
	return "/chat/attachments/" + key
}

// OpenAttachment 校验当前用户可读该聊天附件，并打开对象存储流返回 (流, Content-Type)。
//
// 规则：
//   - key 必须形如 chat/<uid>/<文件名>（与 UploadAttachment 生成的形状一致）——
//     非该形状一律 404，防把任意对象 key 当聊天附件取；
//   - 该 key 已被某条消息引用 → 当前用户必须是那条消息所在会话的成员；
//   - 尚未被消息引用（刚上传还没发，或消息已撤回被清空 key）→ 只有上传者本人
//     （key 前缀里的 uid）可读；
//   - 其余情况一律 CodeNotFound（404 隐藏「存在但没权限」与「不存在」的差别）。
func (s *Service) OpenAttachment(ctx context.Context, me int64, key string) (io.ReadCloser, string, error) {
	if s.objects == nil || me <= 0 {
		return nil, "", attachmentNotFound()
	}
	ownerID, ok := parseAttachmentKey(key)
	if !ok {
		return nil, "", attachmentNotFound()
	}
	msg, err := s.repo.FindMessageByAttachmentKey(ctx, key)
	if err == nil {
		// 已被消息引用：必须是消息所属会话的成员。
		members, merr := s.repo.ListMembers(ctx, msg.ConversationID)
		if merr != nil {
			return nil, "", merr
		}
		if !isMember(members, me) {
			return nil, "", attachmentNotFound()
		}
	} else if code, ok := apperr.CodeOf(err); !ok || code != apperr.CodeNotFound {
		return nil, "", err
	} else if ownerID != me {
		// 尚未发送（或已撤回）：只允许上传者本人访问。
		return nil, "", attachmentNotFound()
	}

	ct := ""
	if info, serr := s.objects.Stat(ctx, key); serr == nil {
		ct = info.ContentType
	} else if !errors.Is(serr, platform.ErrObjectNotFound) {
		return nil, "", serr
	}
	rc, err := s.objects.Get(ctx, key)
	if err != nil {
		if errors.Is(err, platform.ErrObjectNotFound) {
			return nil, "", attachmentNotFound()
		}
		return nil, "", err
	}
	if ct == "" {
		ct = contentTypeByExt(key)
	}
	return rc, ct, nil
}

// attachmentNotFound 是附件鉴权/不存在时的统一 404 错误（不区分「没权限」与「不存在」）。
func attachmentNotFound() error {
	return apperr.Errorf(apperr.CodeNotFound, "附件不存在")
}

// parseAttachmentKey 校验并拆解聊天附件 key（形状 chat/<uid>/<文件名>），返回上传者 uid。
//
// 形状与 UploadAttachment 生成的完全一致：前缀 chat/、一段纯数字 uid、单段文件名
// （不含 / 与 ..）。不满足即非法——不能让任意对象 key 借这个端点读出来。
func parseAttachmentKey(key string) (int64, bool) {
	rest, ok := strings.CutPrefix(key, "chat/")
	if !ok {
		return 0, false
	}
	uidPart, name, ok := strings.Cut(rest, "/")
	if !ok || uidPart == "" || name == "" || strings.Contains(name, "/") || strings.Contains(name, "..") {
		return 0, false
	}
	for i := 0; i < len(uidPart); i++ {
		if uidPart[i] < '0' || uidPart[i] > '9' {
			return 0, false
		}
	}
	uid, err := strconv.ParseInt(uidPart, 10, 64)
	if err != nil || uid <= 0 {
		return 0, false
	}
	return uid, true
}

// contentTypeByExt 按扩展名推断 Content-Type（对象元信息缺失时的兜底）。
// 聊天附件只允许 jpeg/png/gif/webp 四种（上传时内容嗅探白名单），未知一律 octet-stream。
func contentTypeByExt(key string) string {
	lower := strings.ToLower(key)
	switch {
	case strings.HasSuffix(lower, ".jpg"), strings.HasSuffix(lower, ".jpeg"):
		return "image/jpeg"
	case strings.HasSuffix(lower, ".png"):
		return "image/png"
	case strings.HasSuffix(lower, ".gif"):
		return "image/gif"
	case strings.HasSuffix(lower, ".webp"):
		return "image/webp"
	default:
		return "application/octet-stream"
	}
}

func attachmentPrefix(userID int64) string {
	return "chat/" + strconv.FormatInt(userID, 10) + "/"
}

// ---------- 内部工具 ----------

// access 校验 me 是会话成员并返回会话与成员列表。非成员（含会话不存在）一律 404，防探测。
func (s *Service) access(ctx context.Context, me, convID int64) (*Conversation, []Member, error) {
	if me <= 0 || convID <= 0 {
		return nil, nil, notFound()
	}
	members, err := s.repo.ListMembers(ctx, convID)
	if err != nil {
		return nil, nil, err
	}
	if !isMember(members, me) {
		return nil, nil, notFound()
	}
	conv, err := s.repo.GetConversation(ctx, convID)
	if err != nil {
		return nil, nil, err
	}
	return conv, members, nil
}

func (s *Service) detail(ctx context.Context, me, convID int64) (*ConversationView, error) {
	conv, members, err := s.access(ctx, me, convID)
	if err != nil {
		return nil, err
	}
	v := ConversationView{
		ID: conv.ID, Type: string(conv.Type), Title: conv.Title, OwnerID: conv.OwnerID,
		LastSeq: conv.LastSeq, LastMessageAt: conv.LastMessageAt, CreatedAt: conv.CreatedAt,
		Members: make([]MemberView, 0, len(members)),
	}
	for _, m := range members {
		v.Members = append(v.Members, MemberView{
			UserID: m.UserID, Role: string(m.Role), LastReadSeq: m.LastReadSeq, JoinedAt: m.JoinedAt,
		})
		if m.UserID == me {
			v.Unread = conv.LastSeq - m.LastReadSeq
		} else if conv.Type == TypeDirect {
			v.PeerID = m.UserID
		}
	}
	return &v, nil
}

func (s *Service) summaryView(ctx context.Context, r ConversationSummary) ConversationView {
	v := ConversationView{
		ID: r.ID, Type: string(r.Type), Title: r.Title, OwnerID: r.OwnerID,
		LastSeq: r.LastSeq, LastMessageAt: r.LastMessageAt, CreatedAt: r.CreatedAt,
		PeerID: r.PeerID, Unread: r.LastSeq - r.MyLastReadSeq,
	}
	if r.LastMessage != nil {
		mv := s.messageView(ctx, r.LastMessage)
		v.LastMessage = &mv
	}
	return v
}

func (s *Service) messageView(ctx context.Context, m *Message) MessageView {
	v := MessageView{
		ID: m.ID, ConversationID: m.ConversationID, Seq: m.Seq, SenderID: m.SenderID,
		Kind: string(m.Kind), Body: m.Body, AttachmentKey: m.AttachmentKey,
		ClientMsgID: m.ClientMsgID, CreatedAt: m.CreatedAt,
	}

	// 已撤回：**不返回正文与附件**，只给撤回标记让客户端渲染灰字。
	//
	// 虽然 store 层已把 body/attachment_key 清空，这里仍显式短路：
	// 一是防御「某天有人改了 store 忘了清」；二是不必为撤回的图片做一次
	// 无意义的预签名（附件还在对象存储里，但不该再下发 URL）。
	if m.Recalled() {
		at := m.RecalledAt
		v.Recalled = true
		v.RecalledAt = &at
		v.Body = ""
		v.AttachmentKey = ""
		v.AttachmentURL = ""
		return v
	}

	if m.Kind == KindImage && m.AttachmentKey != "" && s.objects != nil {
		// 只下发后端相对路径：下载走 /chat/attachments/*key 按会话成员鉴权，
		// 不再签发 MinIO 直链（直链无法回收，也绕过了成员校验）。
		v.AttachmentURL = attachmentURL(m.AttachmentKey)
	}
	return v
}

func (s *Service) messageViews(ctx context.Context, msgs []Message) []MessageView {
	out := make([]MessageView, 0, len(msgs))
	for i := range msgs {
		out = append(out, s.messageView(ctx, &msgs[i]))
	}
	return out
}

// validateSend 校验发送入参，返回规范化后的 kind 与 body。
func (s *Service) validateSend(me int64, in SendInput) (Kind, string, error) {
	if len(in.ClientMsgID) > MaxClientMsgID {
		return "", "", apperr.Errorf(apperr.CodeValidationFailed, "clientMsgId 不能超过 %d 字节", MaxClientMsgID)
	}
	body := strings.TrimSpace(in.Body)
	switch Kind(in.Kind) {
	case KindText:
		if n := utf8.RuneCountInString(body); n < 1 || n > MaxTextLen {
			return "", "", apperr.Errorf(apperr.CodeValidationFailed, "文本需为 1~%d 个字符", MaxTextLen)
		}
		if in.AttachmentKey != "" {
			return "", "", apperr.Errorf(apperr.CodeValidationFailed, "文本消息不能带附件")
		}
		return KindText, body, nil
	case KindImage:
		// 归属靠 key 前缀；剩余部分必须是单段文件名，挡住 chat/<me>/../<他人>/x 之类的穿越写法。
		rest, ok := strings.CutPrefix(in.AttachmentKey, attachmentPrefix(me))
		if !ok || rest == "" || strings.Contains(rest, "/") || strings.Contains(rest, "..") {
			return "", "", apperr.Errorf(apperr.CodeValidationFailed, "attachmentKey 非法")
		}
		if utf8.RuneCountInString(body) > MaxCaptionLen {
			return "", "", apperr.Errorf(apperr.CodeValidationFailed, "图片附言不能超过 %d 个字符", MaxCaptionLen)
		}
		return KindImage, body, nil
	default:
		return "", "", apperr.Errorf(apperr.CodeValidationFailed, "kind 仅支持 text / image")
	}
}

// requireCanChat：不满足准入返回 CodeForbidden；判定器出错原样上抛（按 500 处理，fail-closed）。
func (s *Service) requireCanChat(ctx context.Context, a, b int64) error {
	if s.canChat == nil {
		return apperr.Errorf(apperr.CodeForbidden, "不能与该用户聊天")
	}
	ok, err := s.canChat(ctx, a, b)
	if err != nil {
		return err
	}
	if !ok {
		return apperr.Errorf(apperr.CodeForbidden, "不能与该用户聊天")
	}
	if s.userExists != nil {
		// 放在 CanChat 之后：陌生人拿到的永远是 403，探测不出账号是否存在。
		exists, err := s.userExists(ctx, b)
		if err != nil {
			return err
		}
		if !exists {
			return apperr.Errorf(apperr.CodeNotFound, "用户不存在")
		}
	}
	return nil
}

func (s *Service) allow(ctx context.Context, key string) error {
	if s.limiter == nil {
		return nil
	}
	ok, err := s.limiter.Allow(ctx, key)
	if err != nil {
		return err
	}
	if !ok {
		return apperr.Errorf(apperr.CodeRateLimited, "操作过于频繁，请稍后再试")
	}
	return nil
}

// publish 向 Bus 发布一条事件。消息已落库，总线故障不应让发送失败：
// 只记日志，客户端重连后靠 Sync 补齐。用 WithoutCancel 是为了不让
// 「客户端刚断开」导致已落库消息的推送被一并取消。
func (s *Service) publish(ctx context.Context, to []int64, ev Event) {
	if s.bus == nil || len(to) == 0 {
		return
	}
	raw, err := json.Marshal(ev)
	if err != nil {
		slog.Error("聊天事件编码失败", "err", err)
		return
	}
	payload, err := json.Marshal(busPayload{To: to, Event: raw})
	if err != nil {
		slog.Error("聊天事件编码失败", "err", err)
		return
	}
	if err := s.bus.Publish(context.WithoutCancel(ctx), payload); err != nil {
		slog.Warn("聊天事件发布失败", "type", ev.Type, "err", err)
	}
}

func clampLimit(n int) int {
	if n <= 0 {
		return DefaultHistoryLimit
	}
	if n > MaxHistoryLimit {
		return MaxHistoryLimit
	}
	return n
}

// normalizeIDs 去重、剔除 self，非法 id（<=0）直接拒绝。保持首次出现的顺序。
func normalizeIDs(ids []int64, self int64) ([]int64, error) {
	seen := map[int64]bool{self: true}
	out := make([]int64, 0, len(ids))
	for _, id := range ids {
		if id <= 0 {
			return nil, apperr.Errorf(apperr.CodeValidationFailed, "用户 id 非法")
		}
		if seen[id] {
			continue
		}
		seen[id] = true
		out = append(out, id)
	}
	return out, nil
}

func isMember(ms []Member, uid int64) bool {
	for _, m := range ms {
		if m.UserID == uid {
			return true
		}
	}
	return false
}

func isOwner(ms []Member, uid int64) bool {
	for _, m := range ms {
		if m.UserID == uid && m.Role == RoleOwner {
			return true
		}
	}
	return false
}

func memberIDs(ms []Member) []int64 {
	out := make([]int64, 0, len(ms))
	for _, m := range ms {
		out = append(out, m.UserID)
	}
	return out
}
