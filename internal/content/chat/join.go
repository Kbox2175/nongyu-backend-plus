package chat

// 扫码加群与入群申请审批。
//
// ## 为什么单开一个文件
//
// service.go 已经有成员管理（AddMembers 只允许群主拉人）。本文件是
// **另一个入口**：外部用户凭群二维码自己申请进来。
//
// 两者的权限模型完全不同：
//   - AddMembers：群主主动拉人，被拉的人没有表态机会；
//   - 本文件：申请人主动请求，群主审批。
//
// 混在一起会让「谁有权限把谁弄进群」变得难以推理。

import (
	"context"
	"strings"
	"time"

	"nongyu-backend-plus/internal/apperr"
)

// JoinResult 是加群的结果。
type JoinResult struct {
	// Status 是 joined（已直接进群）或 pending（已提交申请待审批）。
	Status string
	// ConversationID 是目标群。
	ConversationID int64
	// RequestID 在 status=pending 时有值。
	RequestID int64
}

// 加群结果的状态取值。
const (
	JoinStatusJoined  = "joined"
	JoinStatusPending = "pending"
)

// QRIssuer 是二维码签发能力的窄接口。
//
// 用窄接口而不是直接依赖 qr.Service：chat 域只需要「签发一张群码」，
// 不需要知道二维码怎么存、怎么解析。这样 chat 不 import qr 包，
// 两个域保持独立（装配层负责把 qr.Service 传进来）。
type QRIssuer interface {
	// IssueGroup 为群签发二维码，返回码与过期时间。
	//
	// refresh=true 时先吊销该群已有的码。
	IssueGroup(ctx context.Context, convID, ownerID int64, refresh bool) (code string, expiresAt time.Time, err error)
}

// BindQRIssuer 接入二维码签发能力。未接入时群码端点返回 503。
func (s *Service) BindQRIssuer(iss QRIssuer) {
	s.qrIssuer = iss
}

// IssueGroupQR 为群签发二维码（群主可刷新，普通成员看当前码）。
//
// ## 为什么普通成员也能看
//
// 群码是「邀请入口」，不是敏感信息——成员本来就该能把同学拉进来。
// 但**只有群主能刷新**：刷新会吊销旧码，让已经发出去的码失效，
// 那是有副作用的操作，不该人人都能做。
func (s *Service) IssueGroupQR(ctx context.Context, me, convID int64, refresh bool) (string, time.Time, error) {
	if me <= 0 {
		return "", time.Time{}, apperr.Errorf(apperr.CodeUnauthorized, "缺少已认证身份")
	}
	if s.qrIssuer == nil {
		return "", time.Time{}, apperr.Errorf(apperr.CodeValidationFailed, "二维码能力未启用")
	}

	conv, members, err := s.access(ctx, me, convID)
	if err != nil {
		return "", time.Time{}, err
	}
	if conv.Type != TypeGroup {
		return "", time.Time{}, apperr.Errorf(apperr.CodeValidationFailed, "仅群聊可生成二维码")
	}
	if refresh && !isOwner(members, me) {
		return "", time.Time{}, apperr.Errorf(apperr.CodeForbidden, "仅群主可刷新群二维码")
	}

	return s.qrIssuer.IssueGroup(ctx, convID, me, refresh)
}

// SetJoinPolicy 修改群的加入策略（仅群主）。
//
// 单独一个入口而不是塞进建群参数：策略是**可以后来改的**——
// 建群时选「需审批」，用了两个月觉得太麻烦改成「自由加入」，
// 这是正常演进。
func (s *Service) SetJoinPolicy(ctx context.Context, me, convID int64, policy JoinPolicy) error {
	if me <= 0 {
		return apperr.Errorf(apperr.CodeUnauthorized, "缺少已认证身份")
	}
	if !policy.Valid() {
		return apperr.Errorf(apperr.CodeValidationFailed, "joinPolicy 取值非法")
	}
	conv, members, err := s.access(ctx, me, convID)
	if err != nil {
		return err
	}
	if conv.Type != TypeGroup {
		return apperr.Errorf(apperr.CodeValidationFailed, "仅群聊可设置加入策略")
	}
	if !isOwner(members, me) {
		return apperr.Errorf(apperr.CodeForbidden, "仅群主可修改加入策略")
	}
	return s.repo.SetJoinPolicy(ctx, convID, policy)
}

// JoinByID 是「凭群 ID 申请/加入」的入口，由上层（扫码解析后）调用。
//
// 调用方负责先把 code 解析成 convID；本方法只看群策略。
// 这样「码怎么来」与「进不进得去」解耦——将来若有邀请链接等
// 其它入口，也能复用本方法。
func (s *Service) JoinByID(ctx context.Context, me, convID int64, message string) (*JoinResult, error) {
	if me <= 0 {
		return nil, apperr.Errorf(apperr.CodeUnauthorized, "缺少已认证身份")
	}
	if convID <= 0 {
		return nil, apperr.Errorf(apperr.CodeValidationFailed, "会话 id 非法")
	}

	conv, err := s.repo.GetConversation(ctx, convID)
	if err != nil {
		return nil, err
	}
	if conv.Type != TypeGroup {
		// 单聊不能「加入」：它由两人关系唯一确定，没有第三方入口。
		return nil, apperr.Errorf(apperr.CodeValidationFailed, "该会话不是群聊，无法加入")
	}

	members, err := s.repo.ListMembers(ctx, convID)
	if err != nil {
		return nil, err
	}

	// 已经是成员：幂等返回 joined。
	//
	// 不报错是因为「重复扫码」是正常操作（手滑、返回再点一次），
	// 报错会让用户以为出了问题。
	if isMember(members, me) {
		return &JoinResult{Status: JoinStatusJoined, ConversationID: convID}, nil
	}

	if len(members) >= MaxGroupMembers {
		return nil, apperr.Errorf(apperr.CodeValidationFailed, "群已满（上限 %d 人）", MaxGroupMembers)
	}

	// open 策略：直接进群。
	if conv.JoinPolicy == JoinOpen {
		added, err := s.repo.AddMembers(ctx, convID, []int64{me}, MaxGroupMembers)
		if err != nil {
			return nil, err
		}
		if len(added) > 0 {
			// 新成员收到「created」，老成员收到「members_changed」——
			// 与 AddMembers 走同一套事件，客户端不需要区分入口。
			s.publish(ctx, added, Event{Type: EventConversation, ConversationID: convID, Reason: ReasonCreated})
			s.publish(ctx, memberIDs(members), Event{Type: EventConversation, ConversationID: convID, Reason: ReasonMembersChanged})
		}
		return &JoinResult{Status: JoinStatusJoined, ConversationID: convID}, nil
	}

	// approval 策略：生成待审批申请。
	req, created, err := s.repo.CreateJoinRequest(ctx, convID, me, strings.TrimSpace(message))
	if err != nil {
		return nil, err
	}
	_ = created
	return &JoinResult{
		Status:         JoinStatusPending,
		ConversationID: convID,
		RequestID:      req.ID,
	}, nil
}

// JoinRequestView 是入群申请的对外形状。
type JoinRequestView struct {
	ID                int64  `json:"id"`
	ConversationID    int64  `json:"conversationId"`
	ConversationTitle string `json:"conversationTitle"`
	UserID            int64  `json:"userId"`
	Message           string `json:"message"`
	Status            string `json:"status"`
	CreatedAt         string `json:"createdAt"`
}

// ListJoinRequests 返回入群申请。
//
// 两种视角共用这一个方法，靠参数区分：
//   - 传 convID（必填）：群主看本群待处理，调用方必须是群主或管理员；
//   - convID=0：看自己发出的申请。
//
// 不合并成「一次返回两类」是因为两者权限门槛不同——
// 看别人的申请需要审批权，看自己的不需要。
func (s *Service) ListJoinRequests(ctx context.Context, me, convID int64, status JoinRequestStatus, limit int) ([]JoinRequestView, error) {
	if me <= 0 {
		return nil, apperr.Errorf(apperr.CodeUnauthorized, "缺少已认证身份")
	}

	if convID > 0 {
		// 看本群的申请：必须是群主或管理员。
		if err := s.requireGroupAdmin(ctx, me, convID); err != nil {
			return nil, err
		}
	}

	var (
		reqs []JoinRequest
		err  error
	)
	if convID > 0 {
		reqs, err = s.repo.ListJoinRequests(ctx, convID, 0, status, limit)
	} else {
		// 看自己发出的：强制按 me 过滤，不接受调用方指定 userId。
		reqs, err = s.repo.ListJoinRequests(ctx, 0, me, status, limit)
	}
	if err != nil {
		return nil, err
	}

	out := make([]JoinRequestView, 0, len(reqs))
	for _, r := range reqs {
		v := JoinRequestView{
			ID: r.ID, ConversationID: r.ConversationID,
			UserID: r.UserID, Message: r.Message,
			Status:    string(r.Status),
			CreatedAt: r.CreatedAt.Format("2006-01-02T15:04:05Z07:00"),
		}
		// 群名：列表里要显示「谁申请加入哪个群」。
		if conv, err := s.repo.GetConversation(ctx, r.ConversationID); err == nil {
			v.ConversationTitle = conv.Title
		}
		out = append(out, v)
	}
	return out, nil
}

// HandleJoinRequest 审批一条申请。
//
// accept=true 时把申请人加入群；accept=false 只改状态。
func (s *Service) HandleJoinRequest(ctx context.Context, me, reqID int64, accept bool) (*JoinRequestView, error) {
	if me <= 0 {
		return nil, apperr.Errorf(apperr.CodeUnauthorized, "缺少已认证身份")
	}

	req, err := s.repo.FindJoinRequest(ctx, reqID)
	if err != nil {
		return nil, err
	}
	if err := s.requireGroupAdmin(ctx, me, req.ConversationID); err != nil {
		return nil, err
	}

	status := JoinRejected
	if accept {
		status = JoinAccepted
	}

	handled, err := s.repo.HandleJoinRequest(ctx, reqID, me, status)
	if err != nil {
		return nil, err
	}

	// 同意后把人加进群。
	//
	// 顺序是「先改状态再加人」：如果加人失败，状态已经是 accepted 但人不在群里。
	// 反过来（先加人再改状态）若改状态失败，人已在群里但申请显示 pending——
	// 后者更糟，因为群主会重复点同意。
	//
	// 加人失败时不回滚状态，但要返回错误让群主知道。实际极少发生
	// （群满会在 JoinByID 就拦住）。
	if accept {
		added, addErr := s.repo.AddMembers(ctx, req.ConversationID, []int64{req.UserID}, MaxGroupMembers)
		if addErr != nil {
			return nil, addErr
		}
		if len(added) > 0 {
			s.publish(ctx, added, Event{Type: EventConversation, ConversationID: req.ConversationID, Reason: ReasonCreated})
			// 老成员要收到「有人进群」——但此时申请人已不在 members 列表里
			// （那是加人前读的），所以重新读一次成员。
			if latest, err := s.repo.ListMembers(ctx, req.ConversationID); err == nil {
				s.publish(ctx, memberIDs(latest), Event{
					Type: EventConversation, ConversationID: req.ConversationID,
					Reason: ReasonMembersChanged,
				})
			}
		}
	}

	v := &JoinRequestView{
		ID: handled.ID, ConversationID: handled.ConversationID,
		UserID: handled.UserID, Message: handled.Message,
		Status:    string(handled.Status),
		CreatedAt: handled.CreatedAt.Format("2006-01-02T15:04:05Z07:00"),
	}
	if conv, err := s.repo.GetConversation(ctx, handled.ConversationID); err == nil {
		v.ConversationTitle = conv.Title
	}
	return v, nil
}

// CancelJoinRequest 申请人撤回自己的申请。
func (s *Service) CancelJoinRequest(ctx context.Context, me, reqID int64) error {
	if me <= 0 {
		return apperr.Errorf(apperr.CodeUnauthorized, "缺少已认证身份")
	}
	return s.repo.CancelJoinRequest(ctx, reqID, me)
}

// requireGroupAdmin 校验调用方是该群的所有者。
//
// 本仓的群成员角色只有 owner / member 两种，没有独立的「群管理员」。
// 加一个 RoleAdmin 会引出「谁能任命管理员」「管理员能不能踢管理员」
// 一串权限问题，而当前需求只要求「群主审批」，所以先用群主。
//
// 若将来要支持多管理员，在这里扩展即可——调用点不用改。
func (s *Service) requireGroupAdmin(ctx context.Context, me, convID int64) error {
	members, err := s.repo.ListMembers(ctx, convID)
	if err != nil {
		return err
	}
	if !isMember(members, me) {
		// 不是成员：一律 not_found，不泄露「这个群存在」。
		return notFound()
	}
	if isOwner(members, me) {
		return nil
	}
	return apperr.Errorf(apperr.CodeForbidden, "仅群主可处理入群申请")
}
