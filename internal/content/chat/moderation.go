package chat

// 聊天消息的敏感词审核。
//
// ## 为什么在 chat 包内定义窄接口，而不是 import post
//
// 架构约束：域之间不互相 import（README 架构约束第 1 条）。
// post 域有一个 Moderator 接口，但那是对「帖子」说的（title + body → 帖子状态）。
// 聊天需要的是「这段文字能不能发」。
//
// 两个接口形状碰巧一样，但语义不同：帖子是「先发再审核」，
// 聊天是「审核不过就不发」。强行共用一个接口会把两种策略绑死。
//
// 装配层把同一个词库缓存（post.ModeratorCache）同时接给两边——
// 复用词库，不是复用接口。

import (
	"log/slog"

	"nongyu-backend-plus/internal/apperr"
)

// ModerationResult 是一次内容审核的结果。
type ModerationResult struct {
	// Hit 是否命中敏感词。
	Hit bool
	// Word 命中的词。**仅用于日志排查，绝不进任何对外响应**。
	//
	// 把它回给用户等于告诉他「改哪个词就能绕过」。
	Word string
}

// Moderator 是聊天内容的审核器。
//
// 实现不应返回错误：审核器故障时放行（fail-open），
// 不能因为词库抖动就让所有人发不了消息。
type Moderator interface {
	// Check 审核一段待发送的文本。
	Check(text string) ModerationResult
}

// Send 审核命中时的统一错误文案。
//
// **不透露命中哪个词**：说了等于告诉对方规则，改个词就能绕过。
// 也不说「被审核拦截」——只说是内容问题。
const moderationRejectedMessage = "消息包含不适合发送的内容，请修改后重试"

// 审核器的日志器（装配层注入）。
var moderationLogger = slog.Default()

// BindModerator 接入敏感词审核器。
//
// 未接入（nil）时不做任何审核——本地开发与测试不该因为缺词库就发不出消息。
func (s *Service) BindModerator(m Moderator) {
	s.moderator = m
}

// checkModeration 审核一段文本，命中返回错误。
//
// ## 为什么是「拒发」而不是「待审」
//
// 帖子可以「转待审」：作者自己看得见，公开列表看不见。
// 聊天没有这个选项——群聊里几百人在实时看，消息一旦落库就已经推给人了。
//
// 三条路：
//   - 拒发：唯一能真正拦住的做法（微信/QQ 的常规做法）
//   - 静默丢弃：发送者以为发出去了，对方收不到 → 群里会变成「你为什么不回我」
//   - 照发打标记：等于没审核，只是留了证据
//
// 选拒发。错误文案不透露命中词，避免用户试出规律。
func (s *Service) checkModeration(text string) error {
	if s.moderator == nil {
		return nil
	}
	res := s.moderator.Check(text)
	if !res.Hit {
		return nil
	}
	// 命中词只进日志，给管理端排查误伤用，不进响应。
	moderationLogger.Warn("聊天消息被敏感词拦截",
		"word", res.Word,
		"len", len(text))
	return apperr.Errorf(apperr.CodeValidationFailed, moderationRejectedMessage)
}
