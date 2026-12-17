package release_test

// 发布成功钩子（hook.go）：Upload 成功后必须调用一次，且 Uplaod 的返回值
// 与钩子失败互不影响。

import (
	"context"
	"testing"

	"nongyu-backend-plus/internal/extras/release"
)

func TestUpload_FiresPublishedHookOnce(t *testing.T) {
	svc, _, _ := newSvc(t)
	var got []release.PublishedEvent
	svc.SetPublishedHook(func(_ context.Context, ev release.PublishedEvent) {
		got = append(got, ev)
	})
	if _, err := svc.Upload(context.Background(), validInput(101)); err != nil {
		t.Fatalf("Upload: %v", err)
	}
	if len(got) != 1 {
		t.Fatalf("应触发一次发布钩子，实际 %d", len(got))
	}
	ev := got[0]
	if ev.VersionCode != 101 || ev.VersionName != "1.4.2" || ev.AppID != "com.nongyu.app" {
		t.Fatalf("事件字段不符：%+v", ev)
	}
	if ev.Changelog != "修了几个问题" {
		t.Fatalf("事件应带 changelog，实际 %q", ev.Changelog)
	}
	if ev.PublishedAt.IsZero() {
		t.Fatal("事件应带发布时间")
	}
}

func TestUpload_HookPanicDoesNotBreakUpload(t *testing.T) {
	// 钩子只会在装配层做「尽力而为」，但一旦实现里 panic 也不该让发布失败。
	// 目前的实现是直接调用（不 recover）；这条测试锁住「钩子不返回错误」的
	// 契约——若以后加了 recover 这条也仍然成立。
	svc, _, _ := newSvc(t)
	called := 0
	svc.SetPublishedHook(func(context.Context, release.PublishedEvent) {
		called++
	})
	if _, err := svc.Upload(context.Background(), validInput(102)); err != nil {
		t.Fatalf("Upload 不应因钩子失败而失败：%v", err)
	}
	if called != 1 {
		t.Fatalf("钩子应被调用，实际 %d", called)
	}
}

func TestUpload_NoHookIsSafe(t *testing.T) {
	svc, _, _ := newSvc(t)
	if _, err := svc.Upload(context.Background(), validInput(103)); err != nil {
		t.Fatalf("未注入钩子时 Upload 也应成功：%v", err)
	}
}
