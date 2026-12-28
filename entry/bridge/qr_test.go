package bridge

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	qrcode "github.com/skip2/go-qrcode"
)

func TestTerminalPair(t *testing.T) {
	out := make(terminal, 2)
	g, err := newGateway(t.TempDir(), out)
	if err != nil {
		t.Fatal(err)
	}
	g.host.LegacyQR = true
	before := time.Now()
	if err := g.command("pair"); err != nil {
		t.Fatal(err)
	}
	first := g.secret
	display := out.read(t)
	if len(first) != 52 || strings.Contains(display, first) || g.expires.Before(before.Add(5*time.Minute)) {
		t.Fatal("邀请格式、显示或有效期错误")
	}
	lines := strings.Split(strings.TrimSuffix(display, "\n"), "\n")
	if len(lines) != 21 || !strings.Contains(lines[0], "扫码") || !strings.Contains(lines[20], "5 分钟") {
		t.Fatalf("紧凑配对卡片布局错误，共 %d 行", len(lines))
	}
	qr, err := qrcode.New("EGENT:1:"+first, qrcode.Medium)
	if err != nil {
		t.Fatal(err)
	}
	bitmap := qr.Bitmap()
	for i, row := range lines[1:20] {
		cells, ok := strings.CutPrefix(row, "  \x1b[38;5;16;48;5;231m")
		if !ok || !strings.HasSuffix(cells, "\x1b[0m") {
			t.Fatal("缺少黑白配色或颜色重置")
		}
		glyphs := []rune(strings.TrimSuffix(cells, "\x1b[0m"))
		if len(glyphs) != 37 {
			t.Fatalf("第 %d 行宽度 %d", i, len(glyphs))
		}
		for x, cell := range glyphs {
			top, bottom := cell == '▀' || cell == '█', cell == '▄' || cell == '█'
			if !strings.ContainsRune(" ▀▄█", cell) || top != bitmap[2*i][x] || bottom != (2*i+1 < len(bitmap) && bitmap[2*i+1][x]) {
				t.Fatalf("第 %d 行第 %d 列未保留原始二维码像素", i, x)
			}
		}
	}
	if err := g.command("pair"); err != nil || first == g.secret {
		t.Fatal("旧邀请未替换")
	}
	out.read(t)
	g.host = Host{Name: "MacBook", Endpoint: "https://mac.example.com"}
	if err := g.command("pair"); err != nil {
		t.Fatal(err)
	}
	want, err := terminalQR(`{"version":2,"name":"MacBook","endpoint":"https://mac.example.com","secret":"` + g.secret + `"}`)
	if err != nil || out.read(t) != want {
		t.Fatal("新版二维码未携带主机地址、名称和一次性密钥")
	}
	t.Run("独立终端控制网关", testControl)
}

func testControl(t *testing.T) {
	home, err := os.MkdirTemp("", "ep-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(home)
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	dir := filepath.Join(home, ".egent", "bridge")
	var out bytes.Buffer
	call := func(args ...string) error {
		out.Reset()
		return Control(context.Background(), args, &out)
	}
	if call("pair") == nil {
		t.Fatal("网关未运行时配对成功")
	}
	g, phone := paired(t)
	g.dir = dir
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	listener, err := listenControl(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	done := make(chan error, 1)
	go func() { done <- g.serveControl(listener) }()
	if duplicate, err := listenControl(dir); err == nil {
		duplicate.Close()
		t.Fatal("重复启动覆盖了控制端点")
	}
	if host, devices, err := Inspect(t.Context()); err != nil || host != g.host || !strings.Contains(devices, phone.id) || strings.Contains(devices, "secret") {
		t.Fatal("查询主机地址失败或泄露密钥", err)
	}
	if err := call("pair-json"); err != nil {
		t.Fatal(err)
	}
	var invitation struct{ Secret string }
	if json.Unmarshal(out.Bytes(), &invitation) != nil || len(invitation.Secret) != 52 {
		t.Fatal("缺少配对数据")
	}
	if err := call("pair"); err != nil || !strings.Contains(out.String(), "扫码") {
		t.Fatal("独立终端没有收到二维码", err)
	}
	g.mu.Lock()
	changed := g.secret != invitation.Secret && len(g.secret) == 52
	g.mu.Unlock()
	if !changed || call("quit", "extra") == nil || call("list") != nil || !strings.Contains(out.String(), phone.id) {
		t.Fatal("邀请替换、参数校验或设备列表错误")
	}
	if call("revoke", phone.id) != nil || call("list") != nil || out.Len() != 0 || call("revoke", phone.id) == nil {
		t.Fatal("撤销设备或错误回传异常")
	}
	if err := call("quit"); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("网关控制服务没有退出")
	}
}
