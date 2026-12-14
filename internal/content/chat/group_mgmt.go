package chat

// 群管理：管理员 / 禁言 / 转让群主 / 解散 / 改资料。
//
// ## 权限分级（三层，逐级收窄）
//
//	member  → 只能发消息、退群
//	admin   → 加上：审批入群、禁言、踢普通成员、改群公告
//	owner   → 加上：增删管理员、转让群主、解散群、改群名
//
// 为什么管理员不能踢管理员、不能解散：
// 管理员是「代群主管事」，不是「第二个群主」。若管理员之间能互相踢，
// 群会变成夺权战场；若能解散，一次误操作就毁掉整个群。
// 这类不可逆操作只留给群主。
//
// ## 为什么禁言用截止时间
//
// 布尔开关需要有人记得去关，实际会变成「禁了忘了开」——那是最难解释的
// 一类线上问题（用户说「我什么都发不出去」，查半天发现是三个月前
// 有人手滑点了禁言）。截止时间让禁言天然有边界，过期自动失效。

import (
	"context"
	"time"
	"unicode/utf8"

	"nongyu-backend-plus/internal/apperr"
)

// 禁言时长上限。
//
// 不设「永久禁言」：永久禁言等价于踢人但更隐蔽（人还在群里但发不了言），
// 想要永久效果应该用踢人。给一个上限（30 天）让禁言保持「临时措施」的语义。
const maxMuteDuration = 30 * 24 * time.Hour

// SetMemberRole 增删管理员（仅群主）。
//
// role 只接受 admin / member：owner 只能通过 TransferOwner 产生，
// 否则会出现「两个群主」或「把群主降级成管理员后群无人负责」。
func (s *Service) SetMemberRole(ctx context.Context, me, convID, targetID int64, role Role) error {
	if me <= 0 {
		return apperr.Errorf(apperr.CodeUnauthorized, "缺少已认证身份")
	}
	if role != RoleAdmin && role != RoleMember {
		return apperr.Errorf(apperr.CodeValidationFailed,
			"角色只能是 admin 或 member；转让群主请用 transfer-owner")
	}

	conv, members, err := s.access(ctx, me, convID)
	if err != nil {
		return err
	}
	if conv.Type != TypeGroup {
		return apperr.Errorf(apperr.CodeValidationFailed, "仅群聊可设置成员角色")
	}
	if !isOwner(members, me) {
		return apperr.Errorf(apperr.CodeForbidden, "仅群主可增删管理员")
	}
	if targetID == me {
		return apperr.Errorf(apperr.CodeValidationFailed, "不能修改自己的角色")
	}
	if !isMember(members, targetID) {
		return apperr.Errorf(apperr.CodeNotFound, "该用户不在群里")
	}

	if err := s.repo.SetMemberRole(ctx, convID, targetID, role); err != nil {
		return err
	}
	s.publish(ctx, memberIDs(members), Event{
		Type: EventConversation, ConversationID: convID, Reason: ReasonMembersChanged,
	})
	return nil
}

// TransferOwner 转让群主（仅群主）。
//
// ## 顺序很重要：先升新群主，再降原群主
//
// 反过来的话，中间有一瞬群主是 targetID，而原群主已是 member——
// 若此时降级失败，群里会有两个 owner（数据库没有唯一约束挡这个）；
// 若先升后降失败，最多是两个 owner，比「零个 owner」好处理。
//
// 两步之间没有事务（Repo 接口不提供），所以刻意选失败后仍可恢复的顺序。
func (s *Service) TransferOwner(ctx context.Context, me, convID, targetID int64) error {
	if me <= 0 {
		return apperr.Errorf(apperr.CodeUnauthorized, "缺少已认证身份")
	}
	conv, members, err := s.access(ctx, me, convID)
	if err != nil {
		return err
	}
	if conv.Type != TypeGroup {
		return apperr.Errorf(apperr.CodeValidationFailed, "仅群聊可转让群主")
	}
	if conv.Dissolved() {
		return apperr.Errorf(apperr.CodeValidationFailed, "群已解散")
	}
	if !isOwner(members, me) {
		return apperr.Errorf(apperr.CodeForbidden, "仅群主可转让群主")
	}
	if targetID == me {
		return apperr.Errorf(apperr.CodeValidationFailed, "不能转让给自己")
	}
	if !isMember(members, targetID) {
		return apperr.Errorf(apperr.CodeNotFound, "该用户不在群里")
	}

	// 1. 先升新群主。
	if err := s.repo.SetMemberRole(ctx, convID, targetID, RoleOwner); err != nil {
		return err
	}
	// 2. 再降原群主。失败时留两个 owner（可恢复），而不是零个。
	if err := s.repo.SetMemberRole(ctx, convID, me, RoleMember); err != nil {
		return err
	}
	// 3. 同步会话的 owner_id。
	if err := s.repo.SetConversationOwner(ctx, convID, targetID); err != nil {
		return err
	}

	s.publish(ctx, memberIDs(members), Event{
		Type: EventConversation, ConversationID: convID, Reason: ReasonMembersChanged,
	})
	return nil
}

// MuteGroup 全群禁言（群主/管理员）。
//
// until 为零值表示解除禁言。
func (s *Service) MuteGroup(ctx context.Context, me, convID int64, until time.Time) error {
	conv, members, err := s.access(ctx, me, convID)
	if err != nil {
		return err
	}
	if conv.Type != TypeGroup {
		return apperr.Errorf(apperr.CodeValidationFailed, "仅群聊可禁言")
	}
	if !canManage(members, me) {
		return apperr.Errorf(apperr.CodeForbidden, "仅群主或管理员可禁言")
	}
	if err := validateMuteUntil(until); err != nil {
		return err
	}
	if err := s.repo.SetGroupMutedUntil(ctx, convID, until); err != nil {
		return err
	}
	s.publish(ctx, memberIDs(members), Event{
		Type: EventConversation, ConversationID: convID, Reason: ReasonMembersChanged,
	})
	return nil
}

// MuteMember 禁言单个成员（群主/管理员）。
func (s *Service) MuteMember(ctx context.Context, me, convID, targetID int64, until time.Time) error {
	conv, members, err := s.access(ctx, me, convID)
	if err != nil {
		return err
	}
	if conv.Type != TypeGroup {
		return apperr.Errorf(apperr.CodeValidationFailed, "仅群聊可禁言")
	}
	if !canManage(members, me) {
		return apperr.Errorf(apperr.CodeForbidden, "仅群主或管理员可禁言")
	}
	if targetID == me {
		return apperr.Errorf(apperr.CodeValidationFailed, "不能禁言自己")
	}
	if !isMember(members, targetID) {
		return apperr.Errorf(apperr.CodeNotFound, "该用户不在群里")
	}
	// 管理员不能禁言其他管理员或群主：否则管理员之间能互相压制。
	if !isOwner(members, me) {
		target := roleOf(members, targetID)
		if target == RoleOwner || target == RoleAdmin {
			return apperr.Errorf(apperr.CodeForbidden, "管理员不能禁言群主或其他管理员")
		}
	}
	if err := validateMuteUntil(until); err != nil {
		return err
	}
	if err := s.repo.SetMemberMutedUntil(ctx, convID, targetID, until); err != nil {
		return err
	}
	s.publish(ctx, memberIDs(members), Event{
		Type: EventConversation, ConversationID: convID, Reason: ReasonMembersChanged,
	})
	return nil
}

// DissolveGroup 解散群（仅群主）。
//
// 软删：标记 dissolved_at，不删消息。
// 解散后成员不能再发消息，历史消息对普通成员不再可见（但库里保留，
// 便于处理举报/纠纷时查证）。
func (s *Service) DissolveGroup(ctx context.Context, me, convID int64) error {
	conv, members, err := s.access(ctx, me, convID)
	if err != nil {
		return err
	}
	if conv.Type != TypeGroup {
		return apperr.Errorf(apperr.CodeValidationFailed, "仅群聊可解散")
	}
	if !isOwner(members, me) {
		return apperr.Errorf(apperr.CodeForbidden, "仅群主可解散群")
	}
	if conv.Dissolved() {
		return nil // 幂等
	}
	if err := s.repo.SetConversationDissolved(ctx, convID, s.clock.Now()); err != nil {
		return err
	}
	s.publish(ctx, memberIDs(members), Event{
		Type: EventConversation, ConversationID: convID, Reason: ReasonMembersChanged,
	})
	return nil
}

// UpdateGroupInfo 改群名与公告。
//
// 群名仅群主可改（改群名影响所有人对群的认知，是「群体身份」）；
// 公告群主与管理员都可改（公告是日常通知，属于运营动作）。
func (s *Service) UpdateGroupInfo(ctx context.Context, me, convID int64, title, notice string) error {
	conv, members, err := s.access(ctx, me, convID)
	if err != nil {
		return err
	}
	if conv.Type != TypeGroup {
		return apperr.Errorf(apperr.CodeValidationFailed, "仅群聊可修改资料")
	}
	if conv.Dissolved() {
		return apperr.Errorf(apperr.CodeValidationFailed, "群已解散")
	}

	if title != "" && title != conv.Title {
		if !isOwner(members, me) {
			return apperr.Errorf(apperr.CodeForbidden, "仅群主可修改群名")
		}
	}
	if !canManage(members, me) {
		return apperr.Errorf(apperr.CodeForbidden, "仅群主或管理员可修改群资料")
	}

	if err := ValidateGroupTitle(title); err != nil {
		return err
	}
	if err := ValidateNotice(notice); err != nil {
		return err
	}

	if err := s.repo.UpdateGroupInfo(ctx, convID, title, notice); err != nil {
		return err
	}
	s.publish(ctx, memberIDs(members), Event{
		Type: EventConversation, ConversationID: convID, Reason: ReasonMembersChanged,
	})
	return nil
}

// checkMuted 判断某成员当前是否被禁言，禁言则返回错误。
//
// ## 三个判断，任一命中即不能发言
//
//  1. 全群禁言生效，且发言者**没有**管理权（群主/管理员不受全群禁言影响）；
//  2. 发言者被单独禁言；
//  3. 单聊不走禁言（没有群概念）。
//
// 全群禁言不约束管理员的理由：禁言的目的是「让群里安静下来」，
// 而群主/管理员需要能发通知说明原因。若把他们也禁掉，
// 全群禁言就变成「群里彻底没人能说话」，那等于把群废了。
func checkMuted(conv *Conversation, members []Member, me int64, now time.Time) error {
	if conv.Type != TypeGroup {
		return nil
	}

	// 单人禁言：优先报这个，因为对用户来说更具体（「你被禁言到 X」）。
	for _, m := range members {
		if m.UserID == me && m.Muted(now) {
			return apperr.Errorf(apperr.CodeForbidden,
				"你已被禁言，解除时间 %s", m.MutedUntil.Format("2006-01-02 15:04"))
		}
	}

	// 全群禁言：管理权豁免。
	if conv.Muted(now) && !canManage(members, me) {
		return apperr.Errorf(apperr.CodeForbidden,
			"群已全员禁言，解除时间 %s", conv.MutedUntil.Format("2006-01-02 15:04"))
	}

	return nil
}

// ---------- 校验 ----------

// MaxNoticeLen 是群公告的长度上限。
//
// 比群名宽松得多：公告是几段话，但也不能无限长——
// 它会出现在每个成员打开群聊时的顶部。
const MaxNoticeLen = 500

// ValidateGroupTitle 校验群名。
//
// 允许空串（表示「不改」），非空时必须满足长度。
func ValidateGroupTitle(title string) error {
	if title == "" {
		return nil
	}
	n := utf8.RuneCountInString(title)
	if n < 1 || n > MaxGroupTitleLen {
		return apperr.Errorf(apperr.CodeValidationFailed,
			"群名需为 1~%d 字", MaxGroupTitleLen)
	}
	return nil
}

// ValidateNotice 校验群公告。
//
// 空串合法（表示清空公告）。
func ValidateNotice(notice string) error {
	if n := utf8.RuneCountInString(notice); n > MaxNoticeLen {
		return apperr.Errorf(apperr.CodeValidationFailed,
			"群公告不能超过 %d 字", MaxNoticeLen)
	}
	return nil
}

// ---------- 内部辅助 ----------

// canManage 判断该用户是否有日常管理权（群主或管理员）。
func canManage(members []Member, userID int64) bool {
	return roleOf(members, userID).CanManage()
}

// roleOf 返回成员角色；不在群里返回空串。
func roleOf(members []Member, userID int64) Role {
	for _, m := range members {
		if m.UserID == userID {
			return m.Role
		}
	}
	return ""
}

// validateMuteUntil 校验禁言截止时间。
//
// 零值合法（表示解除禁言）；非零时不能是过去，也不能超过上限。
func validateMuteUntil(until time.Time) error {
	if until.IsZero() {
		return nil
	}
	if !until.After(time.Now()) {
		return apperr.Errorf(apperr.CodeValidationFailed, "禁言截止时间必须在未来（解除禁言请传空值）")
	}
	if until.Sub(time.Now()) > maxMuteDuration {
		return apperr.Errorf(apperr.CodeValidationFailed, "禁言时长不能超过 30 天")
	}
	return nil
}
