package tui

import (
	"strconv"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
	"github.com/jiawei666/egent/domain"
)

// TestParseUnifiedDiffSkipsHunkHeaders 验证 hunk 头只用于定位行号，
// 不会进入最终 diff 显示。
func TestParseUnifiedDiffSkipsHunkHeaders(t *testing.T) {
	rows := parseUnifiedDiff(strings.Join([]string{
		"--- a/main.go",
		"+++ b/main.go",
		"@@ -1,3 +1,3 @@",
		"-old",
		"+new",
		" same",
	}, "\n"))

	if len(rows) != 3 {
		t.Fatalf("parsed rows = %d, want 3", len(rows))
	}
	for _, row := range rows {
		if strings.Contains(row.text, "@@") {
			t.Fatalf("diff row = %#v, want no hunk header", row)
		}
	}
	if rows[0].kind != diffRemovedKind || rows[0].oldLine != 1 {
		t.Fatalf("removed row = %#v, want old line 1", rows[0])
	}
	if rows[1].kind != diffAddedKind || rows[1].newLine != 1 {
		t.Fatalf("added row = %#v, want new line 1", rows[1])
	}
	if rows[2].kind != diffContextKind ||
		rows[2].oldLine != 2 ||
		rows[2].newLine != 2 {
		t.Fatalf("context row = %#v, want old and new line 2", rows[2])
	}
}

// TestSelectDiffPreviewSkipsLeadingContext 验证长 diff 的预览会折叠开头的
// 上下文行，并从第一处变更开始显示。
func TestSelectDiffPreviewSkipsLeadingContext(t *testing.T) {
	rows := make([]diffRow, 0, 10)
	for index := 0; index < 6; index++ {
		rows = append(rows, diffRow{kind: diffContextKind, text: "context"})
	}
	rows = append(rows, diffRow{kind: diffAddedKind, text: "added"})
	for index := 0; index < 3; index++ {
		rows = append(rows, diffRow{kind: diffContextKind, text: "tail"})
	}

	preview := selectDiffPreview(rows, 2)
	if preview.leadingContext != 6 {
		t.Fatalf("leading context = %d, want 6", preview.leadingContext)
	}
	if len(preview.rows) != 2 || preview.rows[0].kind != diffAddedKind {
		t.Fatalf("preview rows = %#v, want the added row first", preview.rows)
	}
	if preview.hidden != 2 {
		t.Fatalf("hidden rows = %d, want 2", preview.hidden)
	}
}

// TestRenderFileChangeCollapsesLeadingContext 验证 diff 预览会先折叠开头的
// 上下文行，再显示变更行。
func TestRenderFileChangeCollapsesLeadingContext(t *testing.T) {
	forceTrueColor(t)
	current := testModel(t)
	lines := []string{
		"@@ -78,3 +78,9 @@",
		" \t}",
		" \t}",
		" ",
	}
	for index := 0; index < 6; index++ {
		lines = append(lines, "+\tnewLine()")
	}
	change := domain.FileChange{
		Path:        "main.go",
		Kind:        domain.FileChangeUpdated,
		UnifiedDiff: strings.Join(lines, "\n"),
		AddedLines:  6,
	}

	renderedLines, _ := current.renderFileChange(change, 100, "", 3)
	rendered := ansi.Strip(strings.Join(renderedLines, "\n"))
	if !strings.Contains(rendered, "3 context lines") {
		t.Fatalf("rendered diff = %q, want collapsed leading context", rendered)
	}
	if !strings.Contains(rendered, "newLine()") {
		t.Fatalf("rendered diff = %q, want the first added row", rendered)
	}
	if !strings.Contains(rendered, "more lines") {
		t.Fatalf("rendered diff = %q, want hidden line hint", rendered)
	}
	if strings.Contains(rendered, "ctrl+o") {
		t.Fatalf("rendered diff = %q, want no removed ctrl+o shortcut", rendered)
	}
}

// TestContextDiffRowHasNoBackground 验证未变化的上下文行不铺底色。
func TestContextDiffRowHasNoBackground(t *testing.T) {
	forceTrueColor(t)
	current := testModel(t)
	rows := current.renderDiffRow(diffRow{
		kind:    diffContextKind,
		oldLine: 1,
		newLine: 1,
		text:    "context",
	}, 3, 72, "")
	row := strings.Join(rows, "\n")
	if strings.Contains(row, "48;2;") {
		t.Fatalf("context diff row = %q, want no background", row)
	}
}

// TestDiffPaletteUsesVisibleRedAndGreen 验证增删行使用明显的红绿底色，
// 而不是接近黑色的中性背景。
func TestDiffPaletteUsesVisibleRedAndGreen(t *testing.T) {
	colors := currentPalette()
	addedRed, addedGreen, addedBlue := diffRGB(t, colors.diffAddSurface)
	removedRed, removedGreen, removedBlue := diffRGB(t, colors.diffRemoveSurface)

	if addedGreen <= addedRed || addedGreen <= addedBlue {
		t.Fatalf(
			"added background = %s, want a green-dominant color",
			colors.diffAddSurface,
		)
	}
	if removedRed <= removedGreen || removedRed <= removedBlue {
		t.Fatalf(
			"removed background = %s, want a red-dominant color",
			colors.diffRemoveSurface,
		)
	}
	if colors.diffAddSurface == colors.diffRemoveSurface {
		t.Fatalf(
			"diff backgrounds = %s, want distinct colors",
			colors.diffAddSurface,
		)
	}
}

// diffRGB 把十六进制颜色解析为 RGB 三个通道。
func diffRGB(t *testing.T, value string) (int, int, int) {
	t.Helper()
	encoded, err := strconv.ParseUint(strings.TrimPrefix(value, "#"), 16, 24)
	if err != nil {
		t.Fatalf("parse color %q: %v", value, err)
	}
	return int(encoded >> 16), int(encoded>>8) & 0xff, int(encoded) & 0xff
}

// TestRenderDiffRowUsesFullWidthBackground 验证新增和删除行铺满红色或绿色
// 底色，并且换行后的每一段都保持色块。
func TestRenderDiffRowUsesFullWidthBackground(t *testing.T) {
	forceTrueColor(t)
	current := testModel(t)
	width := 72

	addedRows := current.renderDiffRow(diffRow{
		kind:    diffAddedKind,
		newLine: 12,
		text:    strings.Repeat("added ", width),
	}, 3, width, "")
	removedRows := current.renderDiffRow(diffRow{
		kind:    diffRemovedKind,
		oldLine: 8,
		text:    strings.Repeat("removed ", width),
	}, 3, width, "")
	added := strings.Join(addedRows, "\n")
	removed := strings.Join(removedRows, "\n")

	addedStyle := lastSGRBefore(current.theme.diffAdd.Render("x"), "x")
	removedStyle := lastSGRBefore(current.theme.diffRemove.Render("x"), "x")
	if addedStyle == "" || removedStyle == "" || addedStyle == removedStyle {
		t.Fatalf(
			"diff styles = %q and %q, want distinct background styles",
			addedStyle,
			removedStyle,
		)
	}
	if !strings.Contains(added, addedStyle) {
		t.Fatalf("added diff = %q, want green background %q", added, addedStyle)
	}
	if !strings.Contains(removed, removedStyle) {
		t.Fatalf("removed diff = %q, want red background %q", removed, removedStyle)
	}

	// 色块不铺到终端最右，右侧固定留出 diffRightGap 列。
	want := min(width, textMetaColumn) - diffRightGap
	for _, line := range strings.Split(added+"\n"+removed, "\n") {
		if got := ansi.StringWidth(line); got != want {
			t.Fatalf("diff line width = %d, want %d: %q", got, want, line)
		}
	}
}
