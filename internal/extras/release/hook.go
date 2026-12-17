package release

import (
	"context"
	"time"
)

// PublishedEvent 是一次「安装包已成功登记」的窄事件，供装配层派生其它域的写入
// （例如「关于农屿」的版本历史）。
//
// 为什么由发布域定义事件、由装配层注入：README 架构约束禁止业务域之间互相
// import，发布域不能直接调 about。所以这里只声明「发生了什么」，
// 由装配层翻译成 about 的输入——与帖子域 NotifyHook 同一手法
// （internal/content/post/notify_hook.go）。
type PublishedEvent struct {
	AppID       string
	VersionCode int64
	VersionName string
	Changelog   string
	PublishedAt time.Time
}

// PublishedHook 由装配层注入：接收「新版本已发布」的事实。
//
// **必须是非阻塞的**：它在 Upload 成功之后同步调用。实现里若做重 IO
// 会把同步失败传导成上传失败——版本历史是旁路数据，不该成为发布的红线。
// 装配层的实现是「尽力而为 + 失败只记日志」，不返回错误。
type PublishedHook func(ctx context.Context, ev PublishedEvent)

// SetPublishedHook 注入发布成功钩子。允许为 nil（测试 / 未装配 about 时）。
func (s *Service) SetPublishedHook(h PublishedHook) { s.published = h }

// firePublished 调用钩子；nil 安全。
func (s *Service) firePublished(ctx context.Context, ev PublishedEvent) {
	if s.published == nil {
		return
	}
	s.published(ctx, ev)
}
