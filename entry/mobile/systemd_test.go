package mobile

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func Test手机访问用户服务(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("需要 Linux 用户配置目录")
	}
	ctx := t.Context()
	home := filepath.Join(t.TempDir(), "手机 % a")
	if err := os.Mkdir(home, 0700); err != nil {
		t.Fatal(err)
	}
	analyze, _ := exec.LookPath("systemd-analyze")
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", home)
	t.Setenv("PATH", home)
	for name, script := range map[string]string{
		"cloudflared": `echo 'service: http://127.0.0.1:18766'`,
		"systemctl": `[ "$1" = --user ] || exit 2
case "$2" in
daemon-reload) exit 0;;
is-enabled) [ -f "$HOME/on" ] && echo enabled || { echo disabled; exit 1; };;
enable) [ "$3" = --now ] && [ "$4" = egent-mobile.service ] || exit 2
 : > "$HOME/on"; [ -z "$FAIL_START" ];;
start) [ -f "$HOME/on" ] && [ "$3" = egent-mobile.service ];;
disable) [ "$3" = --now ] && [ "$4" = egent-mobile.service ] && [ -z "$FAIL_STOP" ] || exit 3
 /bin/rm -f "$HOME/on";;
*) exit 4;;
esac`,
	} {
		if err := os.WriteFile(filepath.Join(home, name), []byte("#!/bin/sh\n"+script), 0700); err != nil {
			t.Fatal(err)
		}
	}
	path := filepath.Join(home, "systemd", "user", unitName)
	t.Setenv("FAIL_START", "1")
	if Enable(ctx, "test") == nil {
		t.Fatal("启动失败未报告")
	}
	for _, f := range []string{path, filepath.Join(home, "on")} {
		if _, err := os.Stat(f); !errors.Is(err, os.ErrNotExist) {
			t.Fatal("未回滚", f)
		}
	}
	t.Setenv("FAIL_START", "")
	for range 2 {
		if err := Enable(ctx, "test"); err != nil {
			t.Fatal(err)
		}
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, field := range []string{" mobile run", "KillMode=process", "Restart=always", "WantedBy=default.target", "手机 %% a"} {
		if !strings.Contains(string(data), field) {
			t.Fatal(field)
		}
	}
	if analyze != "" {
		cmd := exec.Command(analyze, "verify", path)
		cmd.Env = append(os.Environ(), "PATH=/usr/bin:/bin")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatal(err, string(out))
		}
	}
	t.Setenv("FAIL_STOP", "1")
	if Disable(ctx) == nil {
		t.Fatal("停止失败未报告")
	}
	if enabled, err := Enabled(ctx); err != nil || !enabled {
		t.Fatal(err)
	}
	t.Setenv("FAIL_STOP", "")
	for range 2 {
		if err := Disable(ctx); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(path, []byte("other"), 0600); err != nil {
		t.Fatal(err)
	}
	if Enable(ctx, "test") == nil || Disable(ctx) == nil {
		t.Fatal("不应操作用户自建服务")
	}
}
