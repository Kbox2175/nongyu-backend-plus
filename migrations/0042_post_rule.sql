-- 0042_post_rule.sql：帖子类型的「规则标签」表。
--
-- 需求（2026-12-18 维护者）：给所有反馈贴加上待审核标记，上传后帖子不会出现在 feed。
-- 实现：规则驱动——post_rule 表登记某类型带哪些标签；带 need_review 标签的类型，
-- 发帖后必定 pending（即使机器审核未命中），从而不进公开列表与 feed。
--
-- 为什么单独一张表而不是在代码里写死 feedback：
--   类型由管理员在 post_types 里持续新增，写死板块名会让「哪个类型要审核」
--   变成改代码发版；加/去标签只需 INSERT/DELETE 一行。
--
-- 为什么不是加在 post_type_rule 上：那张表一行 = 一个 detail 字段规则
--   （field/value_type/...），field 会参与 detail 校验；规则标签与 detail 无关，
--   混进去会让 feedback 的 detail 被要求带字段。
--
-- 为什么不是加在 post_types 上：tags 是「规则」不是「展示属性」，
--   独立表与 post_types 的 name/enabled/sort_order 分开，语义更清楚。

BEGIN;

CREATE TABLE IF NOT EXISTS post_rule (
    type_code  TEXT        NOT NULL REFERENCES post_types(code) ON DELETE CASCADE,
    tag        TEXT        NOT NULL CHECK (tag <> ''),
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (type_code, tag)
);

COMMENT ON TABLE post_rule IS
    '帖子类型的规则标签：need_review = 该类型发帖后必定待审核（不进公开列表与 feed，须人工放行）。';

-- 反馈贴一律待审核（2026-12-18 维护者规则）。
INSERT INTO post_rule (type_code, tag) VALUES ('feedback', 'need_review')
ON CONFLICT (type_code, tag) DO NOTHING;

COMMIT;
