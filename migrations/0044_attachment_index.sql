-- 0044_attachment_index.sql：附件下载反查索引（2026-12-21）。
--
-- 新增两个附件下载端点后，每次下载都要按对象 key 反查：
--   - 聊天：chat_messages.attachment_key → 所在会话（成员校验）；
--   - 帖子：posts.attachments（TEXT[]）→ 含该附件的帖子（可见性/作者校验）。
-- 两者都是按 key 的高频点查，建索引避免全表扫描。
-- 部分索引条件 attachment_key <> '' 跳过普通文本/无附件消息（占绝大多数）。

BEGIN;

CREATE INDEX IF NOT EXISTS idx_chat_messages_attachment_key
    ON chat_messages (attachment_key)
    WHERE attachment_key <> '';

CREATE INDEX IF NOT EXISTS idx_posts_attachments_gin
    ON posts USING GIN (attachments);

COMMIT;
