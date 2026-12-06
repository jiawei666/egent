package tui

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
	"github.com/jiawei666/egent/domain"
)

// benchModel 构造一份带固定工作目录的界面模型，供基准用例复用。
func benchModel(b *testing.B) *model {
	b.Helper()
	current := newModel(context.Background(), nil, domain.Session{ID: "bench"}, nil, Options{
		AgentType:        domain.AgentTypeMain,
		ModelName:        "bench",
		ContextWindow:    128000,
		WorkingDirectory: "/tmp",
	})
	current.width = 120
	current.height = 40
	current.ready = true
	return current
}

// BenchmarkTranscriptView 测量不同历史长度下整帧渲染的耗时。
func BenchmarkTranscriptView(b *testing.B) {
	body := strings.Repeat("这是助手正文，模拟一段中等长度的回复内容。", 12)
	for _, turns := range []int{20, 100, 200, 400} {
		b.Run(fmt.Sprintf("turns=%d", turns), func(b *testing.B) {
			current := benchModel(b)
			for i := 0; i < turns; i++ {
				current.addBlock(&block{
					key:      fmt.Sprintf("user-%d", i),
					kind:     blockUser,
					text:     fmt.Sprintf("第 %d 轮的用户请求", i),
					revision: 1,
				})
				current.addBlock(&block{
					key:      fmt.Sprintf("assistant-%d", i),
					kind:     blockAssistant,
					text:     body,
					final:    true,
					revision: 1,
				})
			}
			b.ResetTimer()
			b.ReportAllocs()
			for i := 0; i < b.N; i++ {
				_ = current.transcriptView()
			}
		})
	}
}

// TestAddBlockKeepsRecentWindow 验证界面块数不超过展示上限。
func TestAddBlockKeepsRecentWindow(t *testing.T) {
	current := testModel(t)
	total := maxTranscriptBlocks + 25
	for i := 0; i < total; i++ {
		current.addBlock(&block{
			key:      fmt.Sprintf("notice:%d", i),
			kind:     blockNotice,
			text:     fmt.Sprintf("第 %d 条", i),
			revision: 1,
		})
	}

	if len(current.blocks) != maxTranscriptBlocks {
		t.Fatalf("blocks = %d, want %d", len(current.blocks), maxTranscriptBlocks)
	}
	if got := current.blocks[0].key; got != fmt.Sprintf("notice:%d", total-maxTranscriptBlocks) {
		t.Fatalf("oldest block = %q, want the first one inside the window", got)
	}
	if got := current.blocks[len(current.blocks)-1].key; got != fmt.Sprintf("notice:%d", total-1) {
		t.Fatalf("newest block = %q, want the last one added", got)
	}
	if current.findBlock("notice:0") != nil {
		t.Fatalf("dropped block is still indexed")
	}
	view := current.transcriptView()
	if strings.Contains(view, "第 0 条") {
		t.Fatalf("transcript still renders dropped blocks")
	}
}

// TestAddBlockAtWindowLimitRebuildsTranscript 验证块数到达展示上限后追加的块
// 仍然会立刻出现在 transcript 里。
//
// 上限内追加一块会同时丢弃一块：指纹只看当前块数和 revision 之和时，两个
// revision 为 1 的块一进一出正好抵消，指纹不变就不会重建，刚确认插入的插话
// 要等到下一次 revision 变化才补上，中间看起来像是凭空消失了。
func TestAddBlockAtWindowLimitRebuildsTranscript(t *testing.T) {
	forceTrueColor(t)
	current := testModel(t)
	for i := 0; i < maxTranscriptBlocks; i++ {
		current.addBlock(&block{
			key:      fmt.Sprintf("notice:%d", i),
			kind:     blockNotice,
			text:     fmt.Sprintf("第 %d 条", i),
			revision: 1,
		})
	}
	current.relayout()

	before := current.contentSignature()
	current.addUserBlock("迟到的插话", "")
	if after := current.contentSignature(); after == before {
		t.Fatalf("signature unchanged after appending a block at the window limit")
	}
	current.relayout()
	if !strings.Contains(ansi.Strip(current.frameView()), "迟到的插话") {
		t.Fatalf("transcript did not pick up the block appended at the window limit")
	}
}

// TestRestoreHistoryCapsBlocks 验证 /resume 的历史同样裁到展示上限。
func TestRestoreHistoryCapsBlocks(t *testing.T) {
	current := testModel(t)
	messages := make([]domain.Message, 0, maxTranscriptBlocks+50)
	for i := 0; i < maxTranscriptBlocks+50; i++ {
		messages = append(messages, domain.Message{
			Role:  domain.RoleAssistant,
			Parts: []domain.ContentPart{domain.TextPart{Text: fmt.Sprintf("回复 %d", i)}},
		})
	}

	current.restoreHistory(messages)

	if len(current.blocks) != maxTranscriptBlocks {
		t.Fatalf("blocks = %d, want %d", len(current.blocks), maxTranscriptBlocks)
	}
	view := ansi.Strip(current.transcriptView())
	if strings.Contains(view, "回复 0\n") {
		t.Fatalf("transcript still renders the oldest restored block")
	}
	if !strings.Contains(view, fmt.Sprintf("回复 %d", maxTranscriptBlocks+49)) {
		t.Fatalf("transcript lost the newest restored block")
	}
}
