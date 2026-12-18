package post

import (
	"context"
	"strings"
)

// RuleTagNeedReview 是 post_rule 表的规则标签：带这个标签的类型，
// 发帖后**必定**待审（status=pending），无论机器审核是否命中。
//
// 目的：某些板块（当前是 feedback）在人工审核前不出现在公开列表与 feed。
// 标签从数据库 post_rule 表读、不写死代码：加/去标签只需改表，不用发版。
const RuleTagNeedReview = "need_review"

// ruleReviewReason 是规则标签强制待审时写给作者/管理员看的原因。
const ruleReviewReason = "该类型帖子需人工审核后展示"

// PostRuleRepo 读取帖子类型的规则标签（post_rule 表）。
//
// 域内接口、实现放 store（与 DetailRuleRepo 同一条分层约束）。
type PostRuleRepo interface {
	// TagsFor 返回某类型的全部规则标签；没有标签时返回空切片（不是错误）。
	TagsFor(ctx context.Context, board Board) ([]string, error)
}

// BindRuleTags 注入规则标签仓库。允许为 nil（未配置时不强制待审）。
func (s *Service) BindRuleTags(r PostRuleRepo) { s.ruleTags = r }

// needsReview 判断某类型是否带 need_review 标签。
//
// 读规则失败时**按需要审核处理**（fail-closed）：规则查询与落库共用同一个库，
// 查询失败时帖子大概率也写不进去；即便写进去了，也不能让本该待审的内容
// 因为一次规则查询失败就绕过审核直接进 feed。
func (s *Service) needsReview(ctx context.Context, board Board) bool {
	if s.ruleTags == nil {
		return false
	}
	tags, err := s.ruleTags.TagsFor(ctx, board)
	if err != nil {
		if s.logger != nil {
			s.logger.Warn("读取帖子类型规则标签失败，按待审处理",
				"board", string(board), "err", err.Error())
		}
		return true
	}
	for _, t := range tags {
		if strings.EqualFold(strings.TrimSpace(t), RuleTagNeedReview) {
			return true
		}
	}
	return false
}
