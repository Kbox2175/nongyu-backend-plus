package chat_test

// WebSocket `sync` 帧的守护测试（2026-12-14 新增）。
//
// sync 是**替代 HTTP 补发**的路径：断线重连后客户端发一个 sync 帧，
// 服务端把断连期间的消息一次性带回。之前要靠 GET /messages?afterSeq=，
// 那条路径要求客户端自己维护「补到哪、失败怎么重试」，且补发与实时
// 走两条通道，顺序无法保证。
//
// 守三条：
//  1. 只返回 seq > sinceSeq 的消息（不多给）
//  2. HasMore 正确（多取一条判断，不是靠猜）
//  3. 非成员拿不到（不泄露他人会话内容）

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/coder/websocket"

	"nongyu-backend-plus/internal/content/chat"
)

// sendWS 向 WS 写一帧 JSON。
//
// 现有测试只读不写（它们测的是服务端主动推送），
// sync 需要客户端主动发帧，所以补这个辅助。
func sendWS(t *testing.T, ws *websocket.Conn, v any) {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatalf("序列化帧失败：%v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if err := ws.Write(ctx, websocket.MessageText, raw); err != nil {
		t.Fatalf("写 WS 帧失败：%v", err)
	}
}

// seedMessages 往会话里写 n 条消息，返回最后一条的 seq。
func seedMessages(t *testing.T, svc *chat.Service, convID, sender int64, n int) int64 {
	t.Helper()
	var last int64
	for i := 0; i < n; i++ {
		msg, err := svc.Send(context.Background(), sender, convID, chat.SendInput{
			Kind: "text", Body: "seed",
		})
		if err != nil {
			t.Fatalf("写消息失败：%v", err)
		}
		last = msg.Seq
	}
	return last
}

// sync 只返回 sinceSeq 之后的消息。
func TestSyncPage_ReturnsAfterSeqOnly(t *testing.T) {
	svc, _, _ := newTestService(t)
	ctx := context.Background()

	conv, err := svc.OpenDirect(ctx, 1, 2)
	if err != nil {
		t.Fatal(err)
	}
	seedMessages(t, svc, conv.ID, 1, 5)

	// 从 seq=3 之后取：应只得到 4、5 两条。
	msgs, hasMore, lastSeq, err := svc.SyncPage(ctx, 2, conv.ID, 3, 100)
	if err != nil {
		t.Fatalf("sync 失败：%v", err)
	}
	if len(msgs) != 2 {
		t.Fatalf("应返回 2 条，实际 %d", len(msgs))
	}
	if msgs[0].Seq != 4 || msgs[1].Seq != 5 {
		t.Fatalf("seq 不对：%d, %d", msgs[0].Seq, msgs[1].Seq)
	}
	if hasMore {
		t.Fatal("已经取到最新，不该有更多")
	}
	if lastSeq != 5 {
		t.Fatalf("lastSeq 应为 5，实际 %d", lastSeq)
	}
}

// 从 0 开始取：应拿到全部。
func TestSyncPage_FromZeroGetsAll(t *testing.T) {
	svc, _, _ := newTestService(t)
	ctx := context.Background()

	conv, _ := svc.OpenDirect(ctx, 1, 2)
	seedMessages(t, svc, conv.ID, 1, 3)

	msgs, hasMore, _, err := svc.SyncPage(ctx, 2, conv.ID, 0, 100)
	if err != nil {
		t.Fatalf("sync 失败：%v", err)
	}
	if len(msgs) != 3 {
		t.Fatalf("应返回 3 条，实际 %d", len(msgs))
	}
	if hasMore {
		t.Fatal("全部取完不该有更多")
	}
}

// **关键**：HasMore 用「多取一条」判断，不是靠猜。
func TestSyncPage_HasMoreIsAccurate(t *testing.T) {
	svc, _, _ := newTestService(t)
	ctx := context.Background()

	conv, _ := svc.OpenDirect(ctx, 1, 2)
	seedMessages(t, svc, conv.ID, 1, 5)

	// 限 2 条：还剩 3 条 → HasMore 应为真。
	msgs, hasMore, _, err := svc.SyncPage(ctx, 2, conv.ID, 0, 2)
	if err != nil {
		t.Fatalf("sync 失败：%v", err)
	}
	if len(msgs) != 2 {
		t.Fatalf("应返回 2 条，实际 %d", len(msgs))
	}
	if !hasMore {
		t.Fatal("还剩 3 条，HasMore 应为真")
	}

	// 继续从 2 往后取 2 条：还剩 1 条 → HasMore 仍为真。
	msgs, hasMore, _, _ = svc.SyncPage(ctx, 2, conv.ID, 2, 2)
	if len(msgs) != 2 || !hasMore {
		t.Fatalf("第二轮应返回 2 条且有更多，实际 %d 条 hasMore=%v", len(msgs), hasMore)
	}

	// 最后一条：HasMore 为假。
	msgs, hasMore, _, _ = svc.SyncPage(ctx, 2, conv.ID, 4, 2)
	if len(msgs) != 1 || hasMore {
		t.Fatalf("最后一轮应返回 1 条且无更多，实际 %d 条 hasMore=%v", len(msgs), hasMore)
	}
}

// 刚好取满时 HasMore 为假（不多报一轮空翻页）。
func TestSyncPage_ExactFitHasNoMore(t *testing.T) {
	svc, _, _ := newTestService(t)
	ctx := context.Background()

	conv, _ := svc.OpenDirect(ctx, 1, 2)
	seedMessages(t, svc, conv.ID, 1, 3)

	msgs, hasMore, _, err := svc.SyncPage(ctx, 2, conv.ID, 0, 3)
	if err != nil {
		t.Fatalf("sync 失败：%v", err)
	}
	if len(msgs) != 3 {
		t.Fatalf("应返回 3 条，实际 %d", len(msgs))
	}
	if hasMore {
		t.Fatal("刚好取满不该报「有更多」")
	}
}

// 非成员拿不到别人的会话。
func TestSyncPage_NonMemberDenied(t *testing.T) {
	svc, _, _ := newTestService(t)
	ctx := context.Background()

	conv, _ := svc.OpenDirect(ctx, 1, 2)
	seedMessages(t, svc, conv.ID, 1, 2)

	// 3 号不是这个单聊的成员。
	if _, _, _, err := svc.SyncPage(ctx, 3, conv.ID, 0, 100); err == nil {
		t.Fatal("非成员不该能 sync")
	}
}

// 负的 sinceSeq 按 0 处理（容错）。
func TestSyncPage_NegativeSinceTreatedAsZero(t *testing.T) {
	svc, _, _ := newTestService(t)
	ctx := context.Background()

	conv, _ := svc.OpenDirect(ctx, 1, 2)
	seedMessages(t, svc, conv.ID, 1, 2)

	msgs, _, _, err := svc.SyncPage(ctx, 2, conv.ID, -5, 100)
	if err != nil {
		t.Fatalf("sync 失败：%v", err)
	}
	if len(msgs) != 2 {
		t.Fatalf("负值应按 0 处理，应返回 2 条，实际 %d", len(msgs))
	}
}

// 通过 WS 帧触发 sync（端到端）。
func TestWSSync_EndToEnd(t *testing.T) {
	svc, bus, _ := newTestService(t)
	ctx := context.Background()

	conv, err := svc.OpenDirect(ctx, 1, 2)
	if err != nil {
		t.Fatal(err)
	}
	seedMessages(t, svc, conv.ID, 1, 3)

	hub := chat.NewHub(bus, chat.HubConfig{MaxConnsPerUser: 5, SendQueue: 8})
	runCtx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() { _ = hub.Run(runCtx) }()
	waitSubscribers(t, bus, 1)

	srv := startWSServer(t, svc, hub)
	ws := dialWS(t, srv, 2)

	// 发 sync 帧，从 seq=1 之后补。
	sendWS(t, ws, map[string]any{
		"type": "sync", "conversationId": conv.ID, "sinceSeq": 1,
	})

	ev := readEvent(t, ws)
	if ev["type"] != chat.EventSync {
		t.Fatalf("应收到 sync 事件，实际 %v", ev["type"])
	}
	msgs, ok := ev["messages"].([]any)
	if !ok {
		t.Fatalf("messages 应为数组，实际 %T", ev["messages"])
	}
	if len(msgs) != 2 {
		t.Fatalf("应补发 2 条（seq 2、3），实际 %d", len(msgs))
	}
	if ev["hasMore"] != false {
		t.Fatalf("不该有更多，实际 %v", ev["hasMore"])
	}
}
