package tui

import (
	"fmt"
	"strings"
	"testing"
)

// BenchmarkComposerFrame 测量不同输入长度下输入卡片的重建耗时。
//
// 粘贴长文本时终端把内容拆成多段送进来，每一段都会重建一次固定栏，所以这里
// 的数字直接决定粘贴会不会卡。改回「逐字符重测累积行宽和词宽」时 100 KB 会
// 从约 9 ms 涨到约 89 ms（16 万次分配），粘贴期间累积成秒级停顿。
func BenchmarkComposerFrame(b *testing.B) {
	for _, size := range []int{1024, 10 * 1024, 100 * 1024} {
		b.Run(fmt.Sprintf("bytes=%d", size), func(b *testing.B) {
			current := benchModel(b)
			current.composer.SetWidth(120)
			current.composer.SetValue(strings.Repeat("paste word ", size/10))
			b.ResetTimer()
			b.ReportAllocs()
			for range b.N {
				_ = current.composerFrame()
			}
		})
	}
}

// BenchmarkComposerWrapWideRunes 测量以宽字符和组合序列为主的输入。
//
// 这些字符的显示宽度必须逐个 cluster 计算，是换行算法里最难省掉的一段。
func BenchmarkComposerWrapWideRunes(b *testing.B) {
	value := strings.Repeat("中文内容 emoji 👨\u200d👩\u200d👧 heart ❤️ ", 2000)
	for _, width := range []int{20, 44, 120} {
		b.Run(fmt.Sprintf("width=%d", width), func(b *testing.B) {
			b.ReportAllocs()
			for range b.N {
				_ = composerVisualLines(value, width)
			}
		})
	}
}
