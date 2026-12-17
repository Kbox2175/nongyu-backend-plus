package about_test

// 发布事实 → 版本历史的自动同步（about/history_sync.go）守护测试。

import (
	"context"
	"strings"
	"testing"
	"time"

	"nongyu-backend-plus/internal/extras/about"
	aboutstore "nongyu-backend-plus/internal/extras/about/store"
)

func TestHistoryRecordFromRelease_MapsFields(t *testing.T) {
	rec := about.HistoryRecordFromRelease(about.ReleaseHistoryInput{
		VersionCode: 87,
		VersionName: "0.0.79test",
		Changelog:   "课表美化、外发光白光与文字渐白\n日程节次与多选周次\n设置子窗体修复",
		ReleasedAt:  time.Date(2026, 12, 17, 14, 0, 0, 0, time.UTC),
	})
	if rec.MajorTitle != "v0.0 系列" {
		t.Fatalf("majorTitle 应为 v0.0 系列，实际 %q", rec.MajorTitle)
	}
	if rec.MajorSort != 0 {
		t.Fatalf("majorSort 应为 0，实际 %d", rec.MajorSort)
	}
	if rec.Title != "课表美化、外发光白光与文字渐白" {
		t.Fatalf("title 应取 changelog 第一行，实际 %q", rec.Title)
	}
	if len(rec.Notes) != 2 || rec.Notes[0] != "日程节次与多选周次" || rec.Notes[1] != "设置子窗体修复" {
		t.Fatalf("notes 应为其余行，实际 %#v", rec.Notes)
	}
	if rec.ReleasedAt != "2026-12-17" {
		t.Fatalf("releasedAt 应为 YYYY-MM-DD，实际 %q", rec.ReleasedAt)
	}
}

func TestHistoryRecordFromRelease_EmptyChangelogFallsBack(t *testing.T) {
	rec := about.HistoryRecordFromRelease(about.ReleaseHistoryInput{
		VersionCode: 1, VersionName: "0.1.2test",
	})
	if rec.Title != "v0.1.2test" {
		t.Fatalf("changelog 为空时 title 应回退为 v<versionName>，实际 %q", rec.Title)
	}
	if len(rec.Notes) != 0 {
		t.Fatalf("notes 应为空数组，实际 %#v", rec.Notes)
	}
	if rec.MajorTitle != "v0.1 系列" || rec.MajorSort != 1 {
		t.Fatalf("0.1.2test 应归 v0.1 系列 / sort 1，实际 %q / %d", rec.MajorTitle, rec.MajorSort)
	}
}

func TestHistoryRecordFromRelease_UnparseableVersionName(t *testing.T) {
	rec := about.HistoryRecordFromRelease(about.ReleaseHistoryInput{
		VersionCode: 5, VersionName: "nightly",
	})
	if rec.MajorTitle != "未分组" {
		t.Fatalf("无法解析的版本名应归未分组，实际 %q", rec.MajorTitle)
	}
}

func TestHistoryRecordFromRelease_StripsMarkdownHeadings(t *testing.T) {
	rec := about.HistoryRecordFromRelease(about.ReleaseHistoryInput{
		VersionCode: 60, VersionName: "0.0.52test",
		Changelog: "## 重做卡片命中模型\n\n- 第一条\n### 实现\n- 第二条",
	})
	if rec.Title != "重做卡片命中模型" {
		t.Fatalf("title 应去掉 '## ' 前缀，实际 %q", rec.Title)
	}
	if len(rec.Notes) != 3 {
		t.Fatalf("notes 应有 3 条（跳过空行、去掉 '### '），实际 %#v", rec.Notes)
	}
	if rec.Notes[0] != "- 第一条" || rec.Notes[1] != "实现" || rec.Notes[2] != "- 第二条" {
		t.Fatalf("notes 去前缀后不符：%#v", rec.Notes)
	}
}

func TestSyncHistoryFromRelease_IsIdempotent(t *testing.T) {
	repo := aboutstore.NewAboutMemoryRepo()
	svc := about.New(about.Options{Repo: repo})
	ctx := context.Background()
	in := about.ReleaseHistoryInput{
		VersionCode: 87, VersionName: "0.0.79test",
		Changelog:  "课表美化\n日程节次",
		ReleasedAt: time.Date(2026, 12, 17, 0, 0, 0, 0, time.UTC),
	}
	if err := svc.SyncHistoryFromRelease(ctx, in); err != nil {
		t.Fatalf("首次同步应成功：%v", err)
	}
	// 再同步一次（同 versionCode）不能新增第二条。
	if err := svc.SyncHistoryFromRelease(ctx, in); err != nil {
		t.Fatalf("重复同步不应报错：%v", err)
	}
	groups, err := svc.History(ctx, 87)
	if err != nil {
		t.Fatalf("History: %v", err)
	}
	total := 0
	for _, g := range groups {
		total += len(g.Items)
	}
	if total != 1 {
		t.Fatalf("同 versionCode 只能有一条历史，实际 %d", total)
	}
}

func TestSyncHistoryFromRelease_DoesNotOverwriteExisting(t *testing.T) {
	repo := aboutstore.NewAboutMemoryRepo()
	repo.Seed([]about.HistoryRecord{{
		MajorTitle: "v0.0 系列", VersionCode: 87, VersionName: "0.0.79test",
		Title: "管理员手写的标题", Notes: []string{"手写备注"},
	}}, nil, nil, nil)
	svc := about.New(about.Options{Repo: repo})
	ctx := context.Background()
	if err := svc.SyncHistoryFromRelease(ctx, about.ReleaseHistoryInput{
		VersionCode: 87, VersionName: "0.0.79test", Changelog: "自动推导的标题",
	}); err != nil {
		t.Fatalf("同步：%v", err)
	}
	rows, _ := repo.HistoryItems(ctx)
	for _, r := range rows {
		if r.VersionCode == 87 && !strings.Contains(r.Title, "管理员手写") {
			t.Fatalf("已存在的手写条目不得被覆盖，实际 title=%q", r.Title)
		}
	}
}
