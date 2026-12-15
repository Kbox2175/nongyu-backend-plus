-- 0038_post_reaction_anonymous.sql：帖子点赞/收藏支持匿名标记与互动明细查询索引。
--
-- 需求：
--   1. GET /posts/me/received-summary：今日/累计获赞与被收藏汇总 + 关注你的用户列表；
--   2. GET /posts/me/interactions：获赞/被收藏作品与对应用户明细列表（支持匿名互动：
--      anonymous=true 时隐藏 userId 与 nickname，但保留 avatarUrl）。

BEGIN;

ALTER TABLE post_reactions
    ADD COLUMN IF NOT EXISTS anonymous BOOLEAN NOT NULL DEFAULT FALSE;

COMMENT ON COLUMN post_reactions.anonymous IS
    '匿名互动：对外隐藏 userId（null）与 nickname（匿名用户），但保留头像展示。';

-- 加速「查我名下帖子收到的点赞/收藏明细」按时间倒序翻页。
CREATE INDEX IF NOT EXISTS idx_post_reactions_target_created
    ON post_reactions (target_type, target_id, created_at DESC, id DESC);

COMMIT;
