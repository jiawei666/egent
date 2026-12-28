package mobile

import (
	"errors"
	"fmt"
	"html"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// Test移动服务登录项 用临时主目录和独立 PATH 隔离真实登录项和隧道。
func Test移动服务登录项(t *testing.T) {
	if runtime.GOOS != "darwin" {
		return
	}
	home := filepath.Join(t.TempDir(), "a & b")
	if err := os.Mkdir(home, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	t.Setenv("EGENT_MOBILE_ENDPOINT", "https://mac.example.com")
	t.Setenv("EGENT_MOBILE_TUNNEL_CONFIG", filepath.Join(home, "custom.yml"))
	t.Setenv("PATH", home)
	t.Setenv("DOMAIN", fmt.Sprintf("gui/%d", os.Getuid()))
	const label = "me.yuanjiawei.egent.mobile"
	path := filepath.Join(home, "Library", "LaunchAgents", label+".plist")
	t.Setenv("PLIST", path)
	t.Setenv("TARGET", os.Getenv("DOMAIN")+"/"+label)
	for name, script := range map[string]string{
		"launchctl": `
case "$1" in
print) [ "$2" = "$TARGET" ] || exit 2
       [ -z "$PRINT_ERROR" ] || exit 1
       [ -f "$HOME/loaded" ] || exit 113 ;;
bootstrap) [ "$2" = "$DOMAIN" ] && [ "$3" = "$PLIST" ] && [ -f "$3" ] || exit 2
           [ ! -f "$HOME/loaded" ] && [ -z "$BOOT_ERROR" ] || exit 3
           : > "$HOME/loaded" ;;
bootout) [ "$2" = "$TARGET" ] && [ -f "$HOME/loaded" ] && [ -z "$STOP_ERROR" ] || exit 4
         /bin/rm "$HOME/loaded" ;;
*) exit 5 ;;
esac`,
		"cloudflared": `
[ "$1" = tunnel ] && [ "$2" = --config ] && [ "$3" = "$HOME/custom.yml" ] && [ "$4" = ingress ] || exit 2
case "$5" in
validate) [ -z "$INVALID" ] || { echo invalid-config >&2; exit 1; } ;;
rule) [ "$6" = https://mac.example.com/ ] || exit 3
      echo 'Matched rule #0'; echo "  service: http://127.0.0.1:18766$SUFFIX  " ;;
*) exit 4 ;;
esac`,
	} {
		if err := os.WriteFile(filepath.Join(home, name), []byte("#!/bin/sh\n"+script), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	ctx := t.Context()
	for _, key := range []string{"PRINT_ERROR", "INVALID", "SUFFIX", "BOOT_ERROR"} {
		t.Setenv(key, "1")
		if err := Enable(ctx, "test"); err == nil {
			t.Fatalf("%s 时不应该启用成功", key)
		}
		if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("%s 后不应留下登录项: %v", key, err)
		}
		t.Setenv(key, "")
	}
	for range 2 {
		if err := Enable(ctx, "test"); err != nil {
			t.Fatal(err)
		}
	}
	if loaded, err := Enabled(ctx); err != nil || !loaded {
		t.Fatalf("启用后状态 = %v, %v", loaded, err)
	}
	if out, err := exec.Command("/usr/bin/plutil", "-lint", path).CombinedOutput(); err != nil {
		t.Fatalf("登录项格式错误: %v %s", err, out)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	logPath := filepath.Join(home, "Library", "Logs", label, "stderr.log")
	for _, part := range []string{label, html.EscapeString(exe), "<string>mobile</string><string>run</string>",
		"<key>WorkingDirectory</key><string>" + html.EscapeString(home), "<key>PATH</key><string>" + html.EscapeString(home),
		"<key>EGENT_SERVE_ADDR</key><string>127.0.0.1:8765</string>", "<key>KeepAlive</key><true/>", "ThrottleInterval", html.EscapeString(logPath)} {
		if !strings.Contains(string(data), part) {
			t.Errorf("登录项缺少 %q", part)
		}
	}
	for _, file := range []string{path, logPath} {
		if info, err := os.Stat(file); err != nil || info.Mode().Perm() != 0o600 {
			t.Fatalf("私有文件权限错误: %v %v", info, err)
		}
	}
	t.Setenv("STOP_ERROR", "1")
	if err := Disable(ctx); err == nil {
		t.Fatal("卸载失败时应报告错误")
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatal(err)
	}
	t.Setenv("STOP_ERROR", "")
	for range 2 {
		if err := Disable(ctx); err != nil {
			t.Fatal(err)
		}
	}
	if loaded, err := Enabled(ctx); err != nil || loaded {
		t.Fatalf("停用后状态 = %v, %v", loaded, err)
	}
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("停用后不应留下登录项: %v", err)
	}
}
