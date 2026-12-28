package mobile

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/jiawei666/egent/config"
)

func Test手机访问隧道(t *testing.T) {
	for _, code := range []int{401, 530, 200, 302} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method != "POST" || r.URL.Path != "/egent.v2.SystemService/GetInfo" {
				t.Error("探测请求错误")
			}
			w.WriteHeader(code)
			io.WriteString(w, "Unauthorized\n")
		}))
		err := checkEndpoint(t.Context(), srv.URL)
		srv.Close()
		if (err == nil) != (code == 401) {
			t.Fatal(code, err)
		}
	}
	if runtime.GOOS == "windows" {
		return
	}
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("PATH", home)
	script := `#!/bin/sh
[ "$3" = "$HOME/tunnel.yml" ] || exit 2
if [ "$5" = rule ]; then [ "$6" = https://linux.example.com/ ] || exit 3; fi
case "$4 $5" in
"ingress validate") exit 0;;
"ingress rule") echo 'service: http://127.0.0.1:18766';;
"run ") if [ ! -f "$HOME/once" ]; then : > "$HOME/once"; exit 1; fi
 : > "$HOME/restarted"; exec /bin/sleep 30;;
*) exit 1;;
esac`
	if err := os.WriteFile(filepath.Join(home, "cloudflared"), []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
	defer cancel()
	done := make(chan struct{})
	go func() {
		superviseTunnel(ctx, config.Mobile{Endpoint: "https://linux.example.com", TunnelConfig: filepath.Join(home, "tunnel.yml")})
		close(done)
	}()
	for {
		if _, err := os.Stat(filepath.Join(home, "restarted")); err == nil {
			break
		}
		select {
		case <-ctx.Done():
			t.Fatal("隧道未恢复")
		case <-time.After(20 * time.Millisecond):
		}
	}
	cancel()
	select {
	case <-done:
	case <-time.After(6 * time.Second):
		t.Fatal("未回收隧道")
	}
}
