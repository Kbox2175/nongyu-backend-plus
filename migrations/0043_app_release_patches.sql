-- 0043_app_release_patches.sql：应用发布增量补丁（APK 二进制差分）。
--
-- 方案：近期 K 个版本直达补丁 + 全量兜底。
-- 每条记录对应一个 (app_id, from_version_code -> to_version_code) 的有向补丁包，
-- 补丁包体存对象存储，库里只存元数据与校验摘要（patch sha256 + 合成后 target apk sha256）。

BEGIN;

CREATE TABLE IF NOT EXISTS app_release_patches (
    id                BIGSERIAL   PRIMARY KEY,
    app_id            TEXT        NOT NULL,
    from_version_code BIGINT      NOT NULL CHECK (from_version_code > 0),
    to_version_code   BIGINT      NOT NULL CHECK (to_version_code > from_version_code),
    algorithm         TEXT        NOT NULL DEFAULT 'hdiffpatch',
    object_key        TEXT        NOT NULL,
    patch_sha256      TEXT        NOT NULL,
    patch_size        BIGINT      NOT NULL CHECK (patch_size > 0),
    target_apk_sha256 TEXT        NOT NULL,
    created_at        TIMESTAMPTZ NOT NULL DEFAULT now(),

    CONSTRAINT app_release_patches_ref_unique UNIQUE (app_id, from_version_code, to_version_code)
);

CREATE INDEX IF NOT EXISTS app_release_patches_to_idx
    ON app_release_patches (app_id, to_version_code);

COMMIT;
