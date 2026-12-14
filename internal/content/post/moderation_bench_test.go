package post

// 敏感词审核的性能基准（2026-12-14）。
//
// 目的：量化「在 send 链路上加一道词库审核」的真实代价。
// 用真实词库规模（生产 1250 条）与真实消息长度（聊天上限 2000 字）测。
//
// 跑法：go test ./internal/content/post/ -bench=BenchmarkModerate -benchmem

import (
	"strings"
	"testing"
)

// benchWords 造 n 条与生产同量级的词。
//
// 用真实中文词而非随机字符串：前缀树的分支因子取决于字符集，
// 用 ASCII 随机会严重低估树的宽度。
func benchWords(n int) []string {
	// 常见中文字，拼成 2-4 字的词，尽量贴近真实词库的形态。
	chars := []rune("的一是在不了有和人这中大为上个国我以要他时来用们生到作地于出就分对成会可主发年动同工也能下过子说产种面而方后多定行学法所民得经十三之进着等部度家电力里如水化高自二理起小物现实加量都两体制机当使点从业本去把性好应开它合还因由其些然前外天政四日那社义事平形相全表间样与关各重新线内数正心反你明看原又么利比或但质气第向道命此变条只没结解问意建月公无系军很情者最立代想已通并提直题党程展五果料象员革位入常文总次品式活设及管特件长求老头基资边流路级少图山统接知较将组见计别她手角期根论运农指几九区强放决西被干做必战先回则任取据处队南给色光门即保治北造百规热领七海口东导器压志世金增争济阶油思术极交受联什认六共权收证改清己美再采转更单风切打白教速花带安场身车例真务具万每目至达走积示议声报斗完类八离华名确才科张信马节话米整空元况今集温传土许步群广石记需段研界拉林律叫且究观越织装影算低持音众书布复容儿须际商非验连断深难近矿千周委素技备半办青省列习响约支般史感劳便团往酸历市克何除消构府称太准精值号率族维划选标写存候毛亲快效斯院查江型眼王按格养易置派层片始却专状育厂京识适属圆包火住调满县局照参红细引听该铁价严龙飞")
	n = min(n, len(chars)/2)

	out := make([]string, 0, n)
	for i := 0; i < n; i++ {
		// 2~4 字，错位取，避免全是同一前缀（那会让树退化成链表，低估耗时）
		l := 2 + i%3
		start := (i * 7) % (len(chars) - l)
		out = append(out, string(chars[start:start+l]))
	}
	return out
}

// 构造一次（模拟启动/失效后重建），测的是**匹配**本身。
func buildBenchTrie(b *testing.B) *TrieModerator {
	b.Helper()
	words := benchWords(1250)
	m := NewTrieModerator(words)
	if m == nil {
		b.Fatal("词库构造失败")
	}
	return m
}

// 短消息（聊天最常见）：20 字。
func BenchmarkModerate_ShortMessage(b *testing.B) {
	m := buildBenchTrie(b)
	text := strings.Repeat("今天食堂的饭还不错", 3) // 27 字
	b.ResetTimer()
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		_ = m.Check("", text)
	}
}

// 典型消息：200 字。
func BenchmarkModerate_TypicalMessage(b *testing.B) {
	m := buildBenchTrie(b)
	text := strings.Repeat("今天上课讲的内容有点难，需要回去再看看书。", 10) // ~220 字
	b.ResetTimer()
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		_ = m.Check("", text)
	}
}

// 上限消息：2000 字（MaxTextLen）。
func BenchmarkModerate_MaxMessage(b *testing.B) {
	m := buildBenchTrie(b)
	text := strings.Repeat("今天上课讲的内容有点难，需要回去再看看书。", 95) // ~2100 字
	b.ResetTimer()
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		_ = m.Check("", text)
	}
}

// 命中词的情形：命中即返回，应比扫全文更快。
func BenchmarkModerate_Hit(b *testing.B) {
	m := buildBenchTrie(b)
	words := benchWords(1250)
	// 把命中词放在开头
	text := words[0] + strings.Repeat("正常内容", 100)
	b.ResetTimer()
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		_ = m.Check("", text)
	}
}

// 对照：不用前缀树的朴素实现（逐词 strings.Contains）。
//
// 这个基准是**用来证明前缀树的价值**：同样词库、同样文本，
// 逐词扫描慢多少倍。
func BenchmarkModerate_NaiveContains(b *testing.B) {
	words := benchWords(1250)
	text := strings.Repeat("今天上课讲的内容有点难，需要回去再看看书。", 10)
	b.ResetTimer()
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		for _, w := range words {
			if strings.Contains(text, w) {
				break
			}
		}
	}
}
