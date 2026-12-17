-- 新手引导（guide）配置与用户已读状态
--
-- ## 两份数据
--
-- 1. guides：配置本体（客户端要展示的覆盖层 JSON）。
--    按 key 唯一，带 version 用来判断「是不是新版本」。
-- 2. guide_seen：每个用户对每个 guide 已看到/跳过的版本。
--
-- ## 为什么配置整份存 JSONB 而不是拆成列
--
-- 契约里 steps[] 的每个字段都有十几个可空项（mask/spotlight/textBox/image…），
-- 拆成关系列会得到三十多张稀疏列 + 一张步骤表 + 若干子表，
-- 而客户端从来只按「整份配置」消费——没有按单个字段筛选的查询需求。
-- 整份 JSONB 让服务端只做「校验 + 存储 + 透传」，字段演进不需要改表。
--
-- ## 为什么 seen 只存 (user_id, guide_key) 一行 + version
--
-- 客户端判断「要不要展示」的依据是 seenVersion < version。
-- 所以每个用户每个 guide 只需记一个「已看到的最高版本」，
-- 而不是每次上报记一行历史——重复上报只更新版本号，天然幂等。
--
-- ## SSoT
--
-- 指导的 key 与内容由管理端写入（当前先由 SQL 种子或 admin 接口）。
-- 本迁移只建表，不灌数据：key 是业务词（timetable_intro 等），
-- 不属于迁移该知道的领域知识。

BEGIN;

CREATE TABLE IF NOT EXISTS guides (
    -- 指导唯一标识（如 timetable_intro）。作为主键，天然按 key 查询。
    guide_key   TEXT        PRIMARY KEY,

    -- 版本号：客户端本地 seenVersion < version 时自动触发（首次或升级）。
    -- ≥ 1，用 CHECK 钉死（0 会让「要不要展示」的判定退化）。
    version     INT         NOT NULL DEFAULT 1
                CHECK (version >= 1),

    -- 总开关：false 时客户端不展示（配置仍可读写，便于灰度/停用）。
    enabled     BOOLEAN     NOT NULL DEFAULT TRUE,

    -- 默认落脚的 SSOT 页面码（可空，由配置里的 targetPage 决定）。
    target_page TEXT,

    -- 全局是否允许跳过。默认 true。
    skippable   BOOLEAN     NOT NULL DEFAULT TRUE,

    -- steps：多步指示列表，整份配置主体。
    -- 用 JSONB 而不是 TEXT：将来要按 stepId 检索/统计时不用再做类型转换。
    steps       JSONB       NOT NULL DEFAULT '[]'::jsonb
                CHECK (jsonb_typeof(steps) = 'array'),

    -- 溯源：谁改的、什么时候。
    updated_by  BIGINT,
    created_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at  TIMESTAMPTZ NOT NULL DEFAULT now()
);

-- 每个用户对每个 guide 的已见版本。
CREATE TABLE IF NOT EXISTS guide_seen (
    user_id     BIGINT      NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    guide_key   TEXT        NOT NULL REFERENCES guides (guide_key) ON DELETE CASCADE,

    -- 该用户已看到的最高版本。客户端按 seenVersion < version 决定是否展示。
    seen_version INT        NOT NULL DEFAULT 0
                CHECK (seen_version >= 0),

    -- 最近一次是「跳过」还是「完成」。只作统计用，不影响展示判定。
    skipped     BOOLEAN     NOT NULL DEFAULT FALSE,

    -- 首次与最近一次上报时刻（接收端时钟，不受客户端时钟影响）。
    first_seen_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    last_seen_at  TIMESTAMPTZ NOT NULL DEFAULT now(),

    PRIMARY KEY (user_id, guide_key)
);

COMMIT;
