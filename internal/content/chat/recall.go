package chat

// 消息撤回。
//
// ## 策略（2026-12-14 与维护者确认）
//
//   - 时间窗 **2 分钟**：只有刚发出的能撤。不能无限制——否则有人能把
//     几个月前说过的话悄悄删掉，群里会变成「我明明记得他说过」。
//   - **只有发送者能撤自己的**。群主/管理员不能撤别人的——
//     否则撤回会变成审查工具；删违规内容应该是另一个能力。
//   - 撤回后留痕：消息还在、seq 还在，只有内容清空，客户端渲染成
//     「xxx 撤回了一条消息」的灰字。
//   - 幂等：对已撤回的消息再撤一次，返回原消息、不报错、不覆盖原时间。
//
// ## 为什么保留 seq 与行
//
// seq 是会话内排序 / 翻页 / 已读 / sinceSeq 补发的唯一依据。
// 物理删行或重排 seq 会让客户端的已读位置与断线补发全部错乱。
// 另外撤回的消息可能涉及举报/纠纷，事后要能查到「这里曾经有过一条」。

import (
	"context"
	"time"

	"nongyu-backend-plus/internal/apperr"
)

// recallWindow 是消息可撤回的时间窗。
const recallWindow = 2 * time.Minute

// Recall 撤回一条消息。
//
// 校验顺序：成员 → 存在 → 发送者 → 时间窗 → 幂等。
// 校验顺序只能先做权限再做时间窗：非发送者不该通过错误文案
// 探出「这条消息存在多久了」。
//
// 返回 changed 表示本次是否真的改变了状态：
//   - changed=true：已撤回并推给全体成员（含发送者自己）
//   - changed=false：这条**早已撤回**（幂等调用）。此时不广播——
//     但调用方（ws handler）应把结果回给请求者，否则客户端收不到
//     任何响应会一直等（另一台设备刚撤回时就是这么个情况）。
func (s *Service) Recall(ctx context.Context, me, convID, messageID int64) (*MessageView, bool, error) {
	_, members, err := s.access(ctx, me, convID)
	if err != nil {
		return nil, false, err
	}

	msg, err := s.repo.GetMessage(ctx, convID, messageID)
	if err != nil {
		return nil, false, err
	}

	// 只有发送者能撤自己的消息。
	if msg.SenderID != me {
		return nil, false, apperr.Errorf(apperr.CodeForbidden, "只能撤回自己发送的消息")
	}

	// 已撤回：幂等返回，不报错也不改时间。
	//
	// 放在时间窗检查之前：用户撤回了再点一次，不该因为「已超过
	// 2 分钟」而报错——那条本来就已经撤回了。
	if msg.Recalled() {
		v := s.messageView(ctx, msg)
		return &v, false, nil
	}

	now := s.clock.Now()
	if now.Sub(msg.CreatedAt) > recallWindow {
		return nil, false, apperr.Errorf(apperr.CodeValidationFailed,
			"超过 %d 分钟，无法撤回", int(recallWindow.Minutes()))
	}

	updated, changed, err := s.repo.RecallMessage(ctx, convID, messageID, now)
	if err != nil {
		return nil, false, err
	}
	v := s.messageView(ctx, updated)

	if changed {
		// 推给所有成员（含发送者自己）：撤回是个变更，在线的人都要立刻看到。
		s.publish(ctx, memberIDs(members), Event{
			Type:           EventRecall,
			ConversationID: convID,
			Message:        &v,
		})
	}
	return &v, changed, nil
}
