package store_test

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"nongyu-backend-plus/internal/extras/release"
	"nongyu-backend-plus/internal/extras/release/store"
	"nongyu-backend-plus/internal/platform/pg"
)

const testSchemaName = "nongyu-backend-plus/internal/extras/release"

func TestMain(m *testing.M) {
	dsn := os.Getenv("DATABASE_URL")
	if dsn != "" {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		if isolated, err := pg.EnsureTestSchema(ctx, dsn, testSchemaName); err == nil {
			_ = os.Setenv("DATABASE_URL", isolated)
		}
		cancel()
	}
	os.Exit(m.Run())
}

func TestPGPatchLifecycle(t *testing.T) {
	dsn := os.Getenv("DATABASE_URL")
	if dsn == "" {
		t.Skip("未设置 DATABASE_URL，跳过 Postgres 补丁集成测试")
	}
	ctx := context.Background()
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatalf("连接 Postgres 失败：%v", err)
	}
	t.Cleanup(pool.Close)

	if err := pg.Migrate(ctx, dsn); err != nil {
		t.Fatalf("执行迁移失败：%v", err)
	}
	if _, err := pool.Exec(ctx, "TRUNCATE TABLE app_release_patches, app_releases RESTART IDENTITY"); err != nil {
		t.Fatalf("清理表失败：%v", err)
	}

	now := time.Date(2026, 12, 18, 10, 0, 0, 0, time.UTC)
	repo := store.NewReleasePGRepo(pool, func() time.Time { return now })
	appID := "com.nongyu.appplus"

	for _, code := range []int64{10, 11, 12} {
		if err := repo.Create(ctx, &release.Release{
			AppID: appID, VersionCode: code, VersionName: "1.0",
			ObjectKey: "releases/k", SHA256: "abc", Size: 1000,
		}); err != nil {
			t.Fatalf("Create v%d 失败：%v", code, err)
		}
	}

	recent, err := repo.ListRecentBefore(ctx, appID, 12, 1)
	if err != nil || len(recent) != 1 || recent[0].VersionCode != 11 {
		t.Fatalf("ListRecentBefore 应返回 [11]，got=%v err=%v", recent, err)
	}

	p := &release.ReleasePatch{
		AppID: appID, FromVersionCode: 11, ToVersionCode: 12,
		Algorithm: release.PatchAlgorithmHDiffPatch, ObjectKey: "releases/p1",
		PatchSHA256: "psha", PatchSize: 200, TargetAPKSHA256: "abc",
	}
	if err := repo.CreatePatch(ctx, p); err != nil {
		t.Fatalf("CreatePatch 失败：%v", err)
	}
	if err := repo.CreatePatch(ctx, p); err != release.ErrPatchExists {
		t.Fatalf("重复 CreatePatch 应返回 ErrPatchExists，got=%v", err)
	}

	got, err := repo.GetPatch(ctx, appID, 11, 12)
	if err != nil || got.PatchSHA256 != "psha" || got.PatchSize != 200 {
		t.Fatalf("GetPatch 不符：got=%+v err=%v", got, err)
	}

	deleted, err := repo.DeletePatchesForVersion(ctx, appID, 12)
	if err != nil || len(deleted) != 1 {
		t.Fatalf("DeletePatchesForVersion 应删 1 条，got=%d err=%v", len(deleted), err)
	}
	if _, err := repo.GetPatch(ctx, appID, 11, 12); err != release.ErrPatchNotFound {
		t.Fatalf("删除后应返回 ErrPatchNotFound，got=%v", err)
	}
}
