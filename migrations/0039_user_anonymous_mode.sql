-- 0039_user_anonymous_mode.sql：用户「完全匿名（隐身）」模式。
--
-- 三档隐私阶梯：
--   1. 公开（searchable=true,  anonymous_mode=false）：可搜索、可按精准 ID 查资料、互动实名；
--   2. 不可搜索（searchable=false, anonymous_mode=false）：搜不到，但精准 ID 仍可查公开资料；
--   3. 完全匿名（searchable=false, anonymous_mode=true）：搜不到，其他用户按精准 ID 也查不到资料
--      （仅返回匿名占位 + 头像），且该用户发帖、点赞、收藏自动匿名（评论本就不暴露作者）。

BEGIN;

ALTER TABLE user_profiles
    ADD COLUMN IF NOT EXISTS anonymous_mode BOOLEAN NOT NULL DEFAULT FALSE;

COMMENT ON COLUMN user_profiles.anonymous_mode IS
    '完全匿名（隐身）模式：开启后强制不可搜索、精准 ID 仅返回头像、发帖/点赞/收藏自动匿名。';

COMMIT;
