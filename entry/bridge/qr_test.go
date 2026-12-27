package bridge

import (
	"strings"
	"testing"
	"time"
)

func TestTerminalPair(t *testing.T) {
	out := make(terminal, 2)
	g, err := newGateway(t.TempDir(), out)
	if err != nil {
		t.Fatal(err)
	}
	before := time.Now()
	if err := g.command("pair"); err != nil {
		t.Fatal(err)
	}
	first := g.secret
	display := out.read(t)
	if len(first) != 52 || strings.Contains(display, first) || g.expires.Before(before.Add(5*time.Minute)) {
		t.Fatal("邀请格式、显示或有效期错误")
	}
	lines := strings.Split(strings.TrimSuffix(display, "\n"), "\n")[1:]
	if len(lines) != 37 {
		t.Fatalf("二维码高度 %d", len(lines))
	}
	const white = "\x1b[48;5;231m"
	const black = "\x1b[48;5;16m"
	for i, row := range lines {
		if !strings.HasPrefix(row, white+"        ") || !strings.HasSuffix(row, "        \x1b[0m") {
			t.Fatal("白边或颜色重置缺失")
		}
		if (i < 4 || i >= 33) && strings.Contains(row, black) {
			t.Fatal("白边不足")
		}
		if strings.NewReplacer(white, "", black, "", "\x1b[0m", "").Replace(row) != strings.Repeat(" ", 74) {
			t.Fatal("终端格子尺寸错误")
		}
	}
	if err := g.command("pair"); err != nil || first == g.secret {
		t.Fatal("旧邀请未替换")
	}
}
