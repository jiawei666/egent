package tui

import (
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
)

// setSelectableTranscript 为选择测试写入确定的 transcript 和视口内容。
func setSelectableTranscript(current *model, value string) {
	current.transcript = value
	current.viewport.SetContent(value)
	current.viewport.GotoTop()
}

// screenLineContaining 返回完整界面中包含指定文本的屏幕行号。
func screenLineContaining(t *testing.T, current *model, value string) int {
	t.Helper()
	lines := strings.Split(ansi.Strip(current.viewBase()), "\n")
	for index, line := range lines {
		if strings.Contains(line, value) {
			return index
		}
	}
	t.Fatalf("screen line containing %q not found in %q", value, strings.Join(lines, "\n"))
	return -1
}

// TestMouseDragSelectsAndCopiesPlainText 验证拖选使用无样式文本并自动复制。
func TestMouseDragSelectsAndCopiesPlainText(t *testing.T) {
	current := testModel(t)
	setSelectableTranscript(
		current,
		"\x1b[31malpha beta\x1b[0m\nsecond line\nthird line",
	)
	var copied string
	current.writeClipboard = func(value string) error {
		copied = value
		return nil
	}

	current.Update(tea.MouseMsg{
		Action: tea.MouseActionPress,
		Button: tea.MouseButtonLeft,
		X:      6,
		Y:      0,
	})
	current.Update(tea.MouseMsg{
		Action: tea.MouseActionMotion,
		Button: tea.MouseButtonLeft,
		X:      6,
		Y:      1,
	})
	current.Update(tea.MouseMsg{
		Action: tea.MouseActionRelease,
		Button: tea.MouseButtonNone,
		X:      6,
		Y:      1,
	})

	if copied != "beta\nsecond" {
		t.Fatalf("copied text = %q, want plain selected text", copied)
	}
	if !strings.Contains(current.View(), selectionReverseOn) {
		t.Fatal("selected transcript does not render reverse-video highlight")
	}
	if !strings.Contains(ansi.Strip(current.View()), "alpha beta") {
		t.Fatal("selection highlight changed visible transcript text")
	}
}

// TestMouseSelectionUsesViewportOffset 验证视口滚动后选择当前屏幕显示的历史行。
func TestMouseSelectionUsesViewportOffset(t *testing.T) {
	current := testModel(t)
	current.width = 60
	current.height = 8
	current.relayout()
	lines := make([]string, 30)
	for index := range lines {
		lines[index] = "history line " + string(rune('A'+index))
	}
	setSelectableTranscript(current, strings.Join(lines, "\n"))
	current.viewport.SetYOffset(20)

	var copied string
	current.writeClipboard = func(value string) error {
		copied = value
		return nil
	}

	current.Update(tea.MouseMsg{
		Action: tea.MouseActionPress,
		Button: tea.MouseButtonLeft,
		X:      0,
		Y:      1,
	})
	current.Update(tea.MouseMsg{
		Action: tea.MouseActionMotion,
		Button: tea.MouseButtonLeft,
		X:      len(lines[21]),
		Y:      1,
	})
	current.Update(tea.MouseMsg{
		Action: tea.MouseActionRelease,
		Button: tea.MouseButtonNone,
		X:      len(lines[21]),
		Y:      1,
	})

	if copied != lines[21] {
		t.Fatalf("copied text = %q, want history line %q", copied, lines[21])
	}
}

// TestMouseSelectionCoversComposerAndFooter 验证跨区拖选可以复制对话、
// 输入框和底部栏中的文本。
func TestMouseSelectionCoversComposerAndFooter(t *testing.T) {
	current := testModel(t)
	current.addBlock(&block{
		key:  "selected-transcript",
		kind: blockAssistant,
		text: "selected transcript",
	})
	current.composer.SetValue("draft value")
	current.gitBranch = "feature/selection"
	current.relayout()
	current.viewport.GotoBottom()

	transcriptLine := screenLineContaining(t, current, "selected transcript")
	inputLine := screenLineContaining(t, current, "draft value")
	footerLine := screenLineContaining(t, current, current.gitBranch)
	if !(transcriptLine < inputLine && inputLine < footerLine) {
		t.Fatalf(
			"screen order transcript=%d input=%d footer=%d, want top-to-bottom",
			transcriptLine,
			inputLine,
			footerLine,
		)
	}

	var copied string
	current.writeClipboard = func(value string) error {
		copied = value
		return nil
	}
	current.Update(tea.MouseMsg{
		Action: tea.MouseActionPress,
		Button: tea.MouseButtonLeft,
		X:      0,
		Y:      transcriptLine,
	})
	current.Update(tea.MouseMsg{
		Action: tea.MouseActionMotion,
		Button: tea.MouseButtonLeft,
		X:      current.width,
		Y:      footerLine,
	})
	current.Update(tea.MouseMsg{
		Action: tea.MouseActionRelease,
		Button: tea.MouseButtonNone,
		X:      current.width,
		Y:      footerLine,
	})

	for _, wanted := range []string{
		"selected transcript",
		"draft value",
		current.gitBranch,
	} {
		if !strings.Contains(copied, wanted) {
			t.Fatalf("copied text = %q, want %q", copied, wanted)
		}
	}
}

// TestMouseClickWithoutDragDoesNotCopy 验证普通点击不会复制或保留选择。
func TestMouseClickWithoutDragDoesNotCopy(t *testing.T) {
	current := testModel(t)
	setSelectableTranscript(current, "alpha beta\nsecond line")
	called := false
	current.writeClipboard = func(string) error {
		called = true
		return nil
	}

	current.Update(tea.MouseMsg{
		Action: tea.MouseActionPress,
		Button: tea.MouseButtonLeft,
		X:      2,
		Y:      0,
	})
	current.Update(tea.MouseMsg{
		Action: tea.MouseActionRelease,
		Button: tea.MouseButtonNone,
		X:      2,
		Y:      0,
	})

	if called {
		t.Fatal("click without dragging wrote to the clipboard")
	}
	if _, _, ok := current.selection.bounds(); ok {
		t.Fatal("click without dragging retained a text selection")
	}
}

// TestSelectionHighlightKeepsANSIAndReappliesReverse 验证跨样式选择仍连续高亮，
// 并且不会向复制内容或可见文本混入终端控制序列。
func TestSelectionHighlightKeepsANSIAndReappliesReverse(t *testing.T) {
	line := "  \x1b[31malpha\x1b[0m \x1b[32mbeta\x1b[0m"
	highlighted := highlightSelection(line, 2, 12)
	if ansi.Strip(highlighted) != ansi.Strip(line) {
		t.Fatalf(
			"highlighted text = %q, want visible text %q",
			ansi.Strip(highlighted),
			ansi.Strip(line),
		)
	}
	if count := strings.Count(highlighted, selectionReverseOn); count < 2 {
		t.Fatalf("highlight count = %d, want reverse after each style reset", count)
	}
	if !strings.Contains(highlighted, selectionReverseOff) {
		t.Fatal("highlighted text does not turn reverse mode off")
	}
}

// TestHelpDescribesSelectionCopy 验证帮助面板说明拖选自动复制。
func TestHelpDescribesSelectionCopy(t *testing.T) {
	current := testModel(t)
	current.helpVisible = true
	current.relayout()
	help := ansi.Strip(current.helpView())
	if !strings.Contains(help, textHelpCopy) {
		t.Fatalf("help panel = %q, want selection copy description", help)
	}
}
