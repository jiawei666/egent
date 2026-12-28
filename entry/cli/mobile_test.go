package cli

import (
	"bytes"
	"encoding/json"
	"errors"
	apperrors "github.com/jiawei666/egent/pkg/errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func Test手机访问命令兼容(t *testing.T) {
	home, err := os.MkdirTemp("", "em-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(home)
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	dir := filepath.Join(home, ".egent", "bridge")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	l, err := net.Listen("unix", filepath.Join(dir, "control.sock"))
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	var out bytes.Buffer
	call := func(s string) error {
		out.Reset()
		handled, err := Run(t.Context(), strings.Fields(s), "test", &out, io.Discard)
		if !handled {
			t.Fatal(s)
		}
		return err
	}
	for _, s := range []string{"mobile enable extra", "mobile disable now", "mobile pair --bad", "mobile revoke", "mobile status extra"} {
		if !errors.Is(call(s), apperrors.ErrCLIUsage) {
			t.Fatal(s)
		}
	}
	for s, want := range map[string]string{"mobile pair": "pair", "pair": "pair", "mobile pair --json": "pair-json", "pair-json": "pair-json", "list": "list", "mobile revoke abc": "revoke abc", "revoke abc": "revoke abc"} {
		got := make(chan string, 1)
		go func() {
			c, e := l.Accept()
			if e != nil {
				return
			}
			defer c.Close()
			c.SetDeadline(time.Now().Add(time.Second))
			var args []string
			json.NewDecoder(c).Decode(&args)
			got <- strings.Join(args, " ")
			json.NewEncoder(c).Encode(map[string]string{"Output": "ok"})
		}()
		if err := call(s); err != nil || <-got != want || !strings.HasPrefix(out.String(), "ok") {
			t.Fatal(s, err)
		}
	}
}
