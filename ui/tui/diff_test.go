package tui

import (
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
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

// TestRenderDiffRowUsesFullWidthBackground 验证新增和删除行铺满红色或绿色
// 底色，并且换行后的每一段都保持色块。
func TestRenderDiffRowUsesFullWidthBackground(t *testing.T) {
	forceTrueColor(t)
	current := testModel(t)
	width := 72

	added := current.renderDiffRow(diffRow{
		kind:    diffAddedKind,
		newLine: 12,
		text:    strings.Repeat("added ", width),
	}, width)
	removed := current.renderDiffRow(diffRow{
		kind:    diffRemovedKind,
		oldLine: 8,
		text:    strings.Repeat("removed ", width),
	}, width)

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

	for _, line := range strings.Split(added+"\n"+removed, "\n") {
		if got := ansi.StringWidth(line); got != width {
			t.Fatalf("diff line width = %d, want %d: %q", got, width, line)
		}
	}
}
