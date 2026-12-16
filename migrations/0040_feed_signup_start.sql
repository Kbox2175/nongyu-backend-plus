-- 0040_feed_signup_start.sql：二课帖子统一按「报名开始时间（signup_start_at）」计算分层与优先级。
--
-- 变更原因（2026-12-16 维护者决定）：
--   二课活动的核心痛点是「抢报名名额」——临近报名开始前最活跃，开始后逐渐下沉；
--   故将排序时间（feed_at）、临期加速（LayerHot）与下沉/过滤（LayerCold）全部改为以
--   signup_start_at（报名开始时间）为基准，替代原 signup_end_at / startTime。

BEGIN;

ALTER TABLE feed_items
    ADD COLUMN IF NOT EXISTS signup_start_at TIMESTAMPTZ;

CREATE INDEX IF NOT EXISTS idx_feed_signup_start
    ON feed_items (signup_start_at)
    WHERE deleted_at IS NULL AND source_type = 'secondclass_post';

-- 回填历史二课条目：优先取 payload->>'signupStartTime'（RFC3339），缺失时退回已有 feed_at。
UPDATE feed_items
   SET signup_start_at = COALESCE(
           NULLIF(payload->>'signupStartTime', '')::timestamptz,
           feed_at
       ),
       feed_at = COALESCE(
           NULLIF(payload->>'signupStartTime', '')::timestamptz,
           feed_at
       )
 WHERE source_type = 'secondclass_post'
   AND signup_start_at IS NULL;

COMMIT;
