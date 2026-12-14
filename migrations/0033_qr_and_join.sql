-- 0033_qr_and_join.sql：二维码签发 + 群加入策略 + 入群申请。
--
-- 需求（2026-12-14 维护者）：
--   A. 二维码签发与统一解析（个人码 / 群码 / 统一 resolve）
--   B. 扫码加群、入群申请审批（此前 POST /chat/conversations/:id/members
--      要求调用方已是群成员，外部用户扫码进不来）
--
-- ## 为什么二维码用「随机短码存库」而不是无状态签名 token
--
-- 无状态方案（code = 目标ID + 过期 + HMAC）不需要新表，但有两个硬伤：
--   1. **无法单独吊销**。个人码泄露后只能等它过期，或者换密钥让
--      所有码一起失效——后者是核弹，前者太慢。
--   2. **无法限流刷新**。用户反复点「刷新二维码」会生成无数有效码，
--      而每个都是合法的。存库才能「同一目标只保留最近 N 个」。
--
-- 存库的代价是一次查询，可以接受。

BEGIN;

-- ---------- 二维码 token ----------

CREATE TABLE IF NOT EXISTS qr_tokens (
    id          BIGSERIAL   PRIMARY KEY,
    -- 短码本体。随机生成，**不含任何可解码的目标信息**——
    -- 码里带目标 ID 等于把「谁是谁」暴露给任何扫到码的人。
    code        TEXT        NOT NULL,
    -- user / group
    kind        TEXT        NOT NULL CHECK (kind IN ('user', 'group')),
    -- kind=user 时是用户 ID；kind=group 时是会话 ID。
    -- 不用外键：两种目标落在不同的表，单一外键无法同时指向。
    target_id   BIGINT      NOT NULL,
    -- 签发人。群码由群主签发，个人码是本人。
    issued_by   BIGINT      NOT NULL,
    -- 过期时间。个人码与群码的有效期不同（见应用层）。
    expires_at  TIMESTAMPTZ NOT NULL,
    -- 吊销时间。非空即失效，但保留行以便排查「这个码曾经有效过」。
    revoked_at  TIMESTAMPTZ,
    created_at  TIMESTAMPTZ NOT NULL DEFAULT now()
);

-- 码是查询入口，必须唯一。
CREATE UNIQUE INDEX IF NOT EXISTS uq_qr_tokens_code ON qr_tokens (code);

-- 刷新时要「找到某目标的当前有效码」，按目标查。
CREATE INDEX IF NOT EXISTS idx_qr_tokens_target
    ON qr_tokens (kind, target_id) WHERE revoked_at IS NULL;

COMMENT ON TABLE qr_tokens IS
    '二维码短码。随机生成、存库、可吊销；解析时按 code 反查目标。';

-- ---------- 群的加入策略 ----------

-- open     = 扫码直接进群
-- approval = 扫码生成入群申请，等群主/管理员处理
--
-- 默认 approval 而不是 open：**默认更严的那一侧**。
-- 建群的人通常没想到「这个群会被陌生人扫到」，默认放行等于替他做
-- 了一个他可能不同意的决定。
ALTER TABLE chat_conversations ADD COLUMN IF NOT EXISTS join_policy TEXT NOT NULL DEFAULT 'approval';

-- 用 CHECK 而不是枚举类型：加值要 ALTER TYPE，迁移成本更高。
ALTER TABLE chat_conversations DROP CONSTRAINT IF EXISTS chk_chat_join_policy;
ALTER TABLE chat_conversations ADD CONSTRAINT chk_chat_join_policy
    CHECK (join_policy IN ('open', 'approval'));

COMMENT ON COLUMN chat_conversations.join_policy IS
    'open=扫码直接进群；approval=扫码后需群主/管理员审批。默认 approval。';

-- ---------- 入群申请 ----------

CREATE TABLE IF NOT EXISTS chat_join_requests (
    id              BIGSERIAL   PRIMARY KEY,
    conversation_id BIGINT      NOT NULL REFERENCES chat_conversations (id) ON DELETE CASCADE,
    -- 申请人。
    user_id         BIGINT      NOT NULL,
    -- 申请理由（可选）。
    message         TEXT        NOT NULL DEFAULT '',
    -- pending / accepted / rejected / cancelled
    --
    -- cancelled 是申请人自己撤回。与 rejected 分开存：
    -- 「群主拒绝了你」和「你自己撤回了」对申请人来说是两件事，
    -- 合成一个状态会让界面无法正确显示。
    status          TEXT        NOT NULL DEFAULT 'pending'
                    CHECK (status IN ('pending', 'accepted', 'rejected', 'cancelled')),
    -- 处理人与处理时间。pending 时为空。
    handled_by      BIGINT,
    handled_at      TIMESTAMPTZ,
    created_at      TIMESTAMPTZ NOT NULL DEFAULT now()
);

-- 同一个人对同一个群只能有一条待处理申请。
--
-- 用部分唯一索引而不是应用层判重：并发下应用层的「先查再插」
-- 会同时通过，唯一索引才是真正的闸门。
CREATE UNIQUE INDEX IF NOT EXISTS uq_chat_join_requests_pending
    ON chat_join_requests (conversation_id, user_id)
    WHERE status = 'pending';

-- 群主看「本群待处理申请」。
CREATE INDEX IF NOT EXISTS idx_chat_join_requests_conv
    ON chat_join_requests (conversation_id, status, created_at DESC);

-- 用户看「我发出的申请」。
CREATE INDEX IF NOT EXISTS idx_chat_join_requests_user
    ON chat_join_requests (user_id, status, created_at DESC);

COMMENT ON TABLE chat_join_requests IS
    '入群申请。扫码遇到 join_policy=approval 的群时生成，群主/管理员审批。';

COMMIT;
