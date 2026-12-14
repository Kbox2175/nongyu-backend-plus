-- 消息撤回（2026-12-14）。
--
-- 撤回是「软删」：只清空内容并记下时间，**不删行、不重排 seq**。
-- 原因：
--   - seq 是会话内单调递增的排序/翻页/已读唯一依据，重排会让客户端
--     的已读位置与 sinceSeq 补发全部错乱；
--   - 撤回的消息可能涉及举报/纠纷，事后要能查到「这里曾经有过一条」。
--
-- recalled_at 为 NULL 表示未撤回。非 NULL 时 body / attachment_key 已清空。

BEGIN;

ALTER TABLE chat_messages
    ADD COLUMN IF NOT EXISTS recalled_at TIMESTAMPTZ;

-- 部分索引：查「未撤回的消息」走这个，避免全表扫。
-- 撤回的消息很少，绝大多数查询都不需要它。
CREATE INDEX IF NOT EXISTS idx_chat_messages_active
    ON chat_messages (conversation_id, seq)
    WHERE recalled_at IS NULL;

COMMIT;
