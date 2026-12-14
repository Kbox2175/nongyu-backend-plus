-- 0034_group_management.sql：群管理（管理员 / 禁言 / 转让 / 解散 / 改资料）。
--
-- 需求（2026-12-14 维护者）：补齐群聊管理接口——踢人、禁言、转让群主、
-- 增删管理员、销毁群聊。
--
-- 此前只有「群主拉人 / 群主踢人 / 退群」，其余全缺。

BEGIN;

-- ---------- 1. 成员角色扩展：owner / admin / member ----------
--
-- 原 CHECK 只允许 owner/member，加 admin 要先放开再收紧。
-- 用 DROP + ADD 而不是 ALTER TYPE：本仓用 TEXT + CHECK 而非枚举，
-- 理由见 0005 那段注释（枚举加值要 ALTER TYPE，迁移成本更高）。
ALTER TABLE chat_members DROP CONSTRAINT IF EXISTS chat_members_role_check;
ALTER TABLE chat_members ADD CONSTRAINT chat_members_role_check
    CHECK (role IN ('owner', 'admin', 'member'));

COMMENT ON COLUMN chat_members.role IS
    'owner=群主（唯一）；admin=管理员（可审批入群/禁言/踢普通成员）；member=普通成员。';

-- ---------- 2. 禁言 ----------

-- 全群禁言：到点自动解除，不用定时任务。
--
-- 为什么用「截止时间」而不是布尔开关：
--   布尔开关需要有人记得去关，实际会变成「禁了忘了开」。
--   截止时间让「禁言」天然有边界，过期自动失效，不需要任何后台任务。
ALTER TABLE chat_conversations ADD COLUMN IF NOT EXISTS muted_until TIMESTAMPTZ;

COMMENT ON COLUMN chat_conversations.muted_until IS
    '全群禁言截止时间。NULL 或已过期表示未禁言。';

-- 单人禁言：同样用截止时间。
--
-- NULL 表示该成员未被单独禁言。全群禁言与单人禁言取**或**关系：
-- 任一生效则该成员不能发言。
ALTER TABLE chat_members ADD COLUMN IF NOT EXISTS muted_until TIMESTAMPTZ;

COMMENT ON COLUMN chat_members.muted_until IS
    '该成员被单独禁言的截止时间。NULL 或已过期表示未禁言。全群禁言另见 chat_conversations.muted_until。';

-- ---------- 3. 解散 ----------

-- 软删除：标记解散时间，不删行。
--
-- 为什么软删：误解散不可恢复是事故；且解散的群可能涉及举报/纠纷，
-- 需要事后查证「当时群里说了什么」。硬删会把这些证据一起抹掉。
ALTER TABLE chat_conversations ADD COLUMN IF NOT EXISTS dissolved_at TIMESTAMPTZ;

COMMENT ON COLUMN chat_conversations.dissolved_at IS
    '群解散时间。非空即已解散：成员不能再发消息，历史消息对普通成员不再可见。';

-- 解散后列表要能快速过滤，加部分索引。
CREATE INDEX IF NOT EXISTS idx_chat_conversations_active
    ON chat_conversations (id) WHERE dissolved_at IS NULL;

-- ---------- 4. 群资料（改群名 / 公告） ----------

ALTER TABLE chat_conversations ADD COLUMN IF NOT EXISTS notice TEXT NOT NULL DEFAULT '';

COMMENT ON COLUMN chat_conversations.notice IS
    '群公告。仅群主/管理员可改。空串表示无公告。';

COMMIT;
