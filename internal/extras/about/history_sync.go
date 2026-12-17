package about

import (
	"context"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// 发布域 → 版本历史的自动同步。
//
// 背景：发布域（release）登记一个新版本时，关于页的「版本历史」应该同时
// 出现这一条——否则管理员要在两处各录一遍，漏一处就出现「能更新但看不到
// 说明」。这里规定的是「由发布事实推导出一条历史条目」的纯规则 +
// 一个幂等写入入口；触发点由装配层注入（release 域不 import 本域，
// 两域只通过装配层协作）。

// ReleaseHistoryInput 是一次应用发布的事实（release 域在装配层翻译成这个形状）。
type ReleaseHistoryInput struct {
	VersionCode int64
	VersionName string
	// Changelog 是发布说明正文（可多行）。
	Changelog string
	// ReleasedAt 是发布时间（取 release 记录的 CreatedAt）。
	ReleasedAt time.Time
}

// versionLeadPattern 匹配版本名开头的「主.次」数字段（如 0.0.65test → 0.0）。
//
// 只取开头这一段：版本名是自由文本（0.0.65test 这类真实存在），后面跟什么
// 都不解析；匹配不到就退化为未分组，绝不猜。
var versionLeadPattern = regexp.MustCompile(`^(\d+)\.(\d+)`)

// HistoryRecordFromRelease 由发布事实推导一条版本历史条目（纯函数，可单测）。
//
// 字段映射（自动推导，管理员后续可用 PATCH /admin/about/history/:id 修正）：
//   - majorTitle：版本名开头的「主.次」→ "v{主}.{次} 系列"；解析不出 → "未分组"；
//   - majorSort：取「次」号（与仓库既有种子一致：0.0 系列 → 0，0.5 系列 → 5）；
//   - versionCode / versionName：原样；
//   - title：changelog 第一行（去掉 markdown 标题前缀与 BOM 后 trim）；
//     changelog 为空 → "v{versionName}"；
//   - notes：changelog 其余非空行（逐条，去掉 markdown 标题前缀）；只有一行 → 空数组；
//   - releasedAt：发布时间格式化为 YYYY-MM-DD（与历史表约定一致，原样透传字符串）；
//   - sortOrder：0。
func HistoryRecordFromRelease(in ReleaseHistoryInput) HistoryRecord {
	majorTitle := "未分组"
	majorSort := 0
	if m := versionLeadPattern.FindStringSubmatch(strings.TrimSpace(in.VersionName)); m != nil {
		major, _ := strconv.Atoi(m[1])
		minor, _ := strconv.Atoi(m[2])
		majorTitle = fmt.Sprintf("v%d.%d 系列", major, minor)
		majorSort = minor
	}

	lines := splitNonEmptyLines(stripHeadingMarks(in.Changelog))
	title := "v" + strings.TrimSpace(in.VersionName)
	notes := []string{}
	if len(lines) > 0 {
		title = lines[0]
		notes = lines[1:]
	}

	releasedAt := ""
	if !in.ReleasedAt.IsZero() {
		releasedAt = in.ReleasedAt.Format("2006-01-02")
	}

	return HistoryRecord{
		MajorTitle:  majorTitle,
		MajorSort:   majorSort,
		VersionCode: in.VersionCode,
		VersionName: in.VersionName,
		Title:       title,
		Notes:       notes,
		ReleasedAt:  releasedAt,
		SortOrder:   0,
	}
}

// splitNonEmptyLines 把多行文本拆成非空行（每行 trim）。
func splitNonEmptyLines(s string) []string {
	out := make([]string, 0, 4)
	for _, line := range strings.Split(s, "\n") {
		if t := strings.TrimSpace(line); t != "" {
			out = append(out, t)
		}
	}
	return out
}

// stripHeadingMarks 去掉每行开头的 markdown 标题前缀（## / ### 等）与 UTF-8 BOM。
//
// 发布说明（GitHub Release body）常写成 markdown，首行带 "## 标题"、
// 中间带 "### 小节"。历史页展示的是纯文本卡片，`#` 会原样显示成字符；
// 去掉前缀让 title/notes 直接可读，也比在客户端做 markdown 渲染更简单。
func stripHeadingMarks(s string) string {
	s = strings.TrimPrefix(s, "\ufeff")
	lines := strings.Split(s, "\n")
	for i, line := range lines {
		lines[i] = stripOneHeading(line)
	}
	return strings.Join(lines, "\n")
}

// stripOneHeading 去掉行首的 UTF-8 BOM 与若干 '#'（及紧随的空格）。
func stripOneHeading(line string) string {
	line = strings.TrimPrefix(line, "\ufeff")
	trimmed := strings.TrimLeft(line, "#")
	if trimmed == line {
		// 没有前导 #：原样返回（保留行首缩进由调用方 TrimSpace 处理）。
		return line
	}
	return strings.TrimSpace(trimmed)
}

// SyncHistoryFromRelease 把一次成功的发布同步成一条版本历史条目。
//
// 幂等：同一 versionCode 已存在任一条历史（管理端手写或先前同步过）则跳过，
// **不覆盖**已有内容——管理员可能已经润色过这条记录。
func (s *Service) SyncHistoryFromRelease(ctx context.Context, in ReleaseHistoryInput) error {
	rows, err := s.repo.HistoryItems(ctx)
	if err != nil {
		return fmt.Errorf("about: 检查版本历史是否已存在失败：%w", err)
	}
	for _, r := range rows {
		if r.VersionCode == in.VersionCode {
			return nil
		}
	}
	rec := HistoryRecordFromRelease(in)
	if err := s.repo.CreateHistoryItem(ctx, &rec); err != nil {
		return fmt.Errorf("about: 同步版本历史失败：%w", err)
	}
	return nil
}
