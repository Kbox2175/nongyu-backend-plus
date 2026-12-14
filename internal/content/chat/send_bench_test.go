package chat_test

// send 链路本身的性能基准，用于和敏感词审核的耗时做对比。
//
// 跑法：go test ./internal/content/chat/ -bench=BenchmarkSend -benchmem
//
// 注意：这里用**内存仓储**，所以测到的是「Service 层逻辑」的耗时，
// 不含 Postgres 往返（真实环境 send 的绝大部分时间在 DB）。
// 这个基准的用途是给审核耗时一个参照系：审核相对于 Service 逻辑有多重。

import (
	"context"
	"strings"
	"testing"
	"time"

	"nongyu-backend-plus/internal/content/chat"
	"nongyu-backend-plus/internal/content/chat/store"
	"nongyu-backend-plus/internal/platform"
)

// benchClock 是固定时钟（避免时间抖动影响基准）。
type benchClock struct{}

func (benchClock) Now() time.Time {
	return time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC)
}

// newBenchSvc 构造基准用的 Service（内存仓储 + 允许所有人聊天）。
func newBenchSvc(b *testing.B) *chat.Service {
	b.Helper()
	repo := store.NewChatMemoryRepo(benchClock{}.Now)
	bus := chat.NewMemoryBus()
	objs := platform.NewMemoryObjectStore()
	svc := chat.New(chat.Options{
		Repo:        repo,
		Clock:       benchClock{},
		CanChat:     func(context.Context, int64, int64) (bool, error) { return true, nil },
		ObjectStore: objs,
		Bus:         bus,
	})
	return svc
}

// 短消息：约 18 字。
func BenchmarkSend_ShortMessage(b *testing.B) {
	svc := newBenchSvc(b)
	ctx := context.Background()
	view, err := svc.OpenDirect(ctx, 1, 2)
	if err != nil {
		b.Fatalf("建单聊失败：%v", err)
	}
	body := strings.Repeat("今天食堂不错", 3)
	b.ResetTimer()
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		if _, err := svc.Send(ctx, 1, view.ID, chat.SendInput{Kind: "text", Body: body}); err != nil {
			b.Fatalf("send 失败：%v", err)
		}
	}
}

// 上限消息：约 2100 字。
func BenchmarkSend_MaxMessage(b *testing.B) {
	svc := newBenchSvc(b)
	ctx := context.Background()
	view, err := svc.OpenDirect(ctx, 1, 2)
	if err != nil {
		b.Fatalf("建单聊失败：%v", err)
	}
	body := strings.Repeat("今天上课讲的内容有点难，需要回去再看看书。", 95)
	b.ResetTimer()
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		if _, err := svc.Send(ctx, 1, view.ID, chat.SendInput{Kind: "text", Body: body}); err != nil {
			b.Fatalf("send 失败：%v", err)
		}
	}
}
