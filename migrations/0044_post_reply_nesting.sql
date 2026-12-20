-- 0044_post_reply_nesting.sql：帖子评论支持多级（对他人的评论再评论）。
--
-- 需求（2026-12-20 维护者）：探索页帖子功能要求「点赞 / 收藏 / 评论」，
-- 并明确要求**多级评论**——可对他人的评论再评论与点赞。
--
-- 旧规格（spec-六类常见功能.md Q28 / map #43 子票 #49 Q11）刻意选了
-- 「不嵌套」，0005_content.sql 的 post_replies 甚至注释「加 parent_reply_id
-- 就等于开了嵌套的口子」。本次需求**覆盖**该决策，故新增此列。
--
-- ## 契约
-- - parent_reply_id 为 NULL / 0 表示评论的是帖子本身（一级评论）；
-- - 非 0 指向同帖的另一条 post_replies.id（父评论）；
-- - 层级不设上限：数据层允许任意深度，UI 自行决定缩进封顶后压平。
--
-- ## 为什么不建自引用外键
-- 父评论的合法性由 Service.AddReply 校验（存在、未软删、属于同一帖子）。
-- 评论只有软删、没有硬删路径，不会产生悬空引用；加自引用 FK 反而让
-- 幂等重放（本仓迁移无版本表，每次启动全量重放）与测试 DDL 同步多一处
-- 约束漂移面。保持无 FK 与 0005 的 post_reactions 同一取向。

BEGIN;

ALTER TABLE post_replies
    ADD COLUMN IF NOT EXISTS parent_reply_id BIGINT;

COMMENT ON COLUMN post_replies.parent_reply_id IS
    '父评论 id。NULL/0 表示评论的是帖子本身（一级评论）；非 0 指向同帖另一条评论，支持多级。';

COMMIT;
