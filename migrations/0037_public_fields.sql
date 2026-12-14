-- 公开资料字段（2026-12-14）。
--
-- 需求：GET /users/:id/nongyu 返回目标用户的公开农屿资料；
--       用户可以逐字段选择哪些资料对外可见。
--
-- ## 为什么存「选择公开的字段名」而不是一堆 boolean
--
-- 逐字段开关若做成 30 个 boolean 列：
--   - 每加一个可公开字段就要改表结构；
--   - 90% 的列永远是 false（学籍档案里的身份证、住址、电话本就不能公开）。
--
-- 存字段名数组（如 {college, major}）：
--   - 加字段只改代码里的白名单，不动表；
--   - 天然表达「只列了这些才公开」，未列的一律不可见（默认全关，隐私优先）。
--
-- ## 敏感字段永远不进白名单
--
-- 白名单在代码里（internal/identity/user/publicfields.go），不是表里。
-- 真名 name、身份证 id_card_*、email、电话、住址、生日、考生号等
-- 任何情况下都不会公开——即便用户想开也不行（属于 PII，本仓既有规则
-- 是公共输出里连真名都不用，展示名一律走 nickname）。
--
-- 默认 '{}'：全部可选字段默认不公开。用户主动开启才公开。

BEGIN;

ALTER TABLE user_profiles
    ADD COLUMN IF NOT EXISTS public_fields TEXT[] NOT NULL DEFAULT '{}';

COMMENT ON COLUMN user_profiles.public_fields IS
    '用户选择对外公开的资料字段名（如 college/major）。只对白名单内的字段生效；空数组=全部不公开。';

COMMIT;
