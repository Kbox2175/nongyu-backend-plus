-- 用户搜索与群搜索（2026-12-14）。
--
-- 需求：能按昵称/群名搜索用户与群；加「可被搜索」开关（默认开启）。
--
-- 命名：`searchable` 而非 `discoverable`——用户看到的就是「能不能被搜到」，
-- 用哪个词在接口与错误文案里要一致，别两套叫法让人猜。
--
-- 默认 true：
--   - 本系统里用户之间本来就能互相加好友、群本来就能被拉，被「搜到」
--     不算新增暴露面；
--   - 默认 false 会让功能开箱即用不了，得逐个去开。
--
-- 不加新 id：群没有「群号」字段，搜索时直接用 chat_conversations.id 匹配
-- 纯数字查询。群 id 与用户 id 可能撞号（用户 570 与群 570 同时存在），
-- 所以搜索结果必须带 type 区分。

BEGIN;

-- 用户：可被搜索
ALTER TABLE user_profiles
    ADD COLUMN IF NOT EXISTS searchable BOOLEAN NOT NULL DEFAULT true;

-- 群：可被搜索
ALTER TABLE chat_conversations
    ADD COLUMN IF NOT EXISTS searchable BOOLEAN NOT NULL DEFAULT true;

COMMENT ON COLUMN user_profiles.searchable IS
    '是否可被搜索结果命中。默认 true；用户可在「设置」里关闭。';
COMMENT ON COLUMN chat_conversations.searchable IS
    '群是否可被搜索。默认 true；群主/管理员可关闭。';

-- 昵称/群名搜索走 ILIKE，低选择性；给个普通索引帮不上多少忙，
-- 但不加索引的 pg_trgm 扩展在部署环境未必启用，所以不做索引——
-- 用户表几千到几万行，顺序扫描完全够用。量真的上来了再考虑 pg_trgm。

COMMIT;
