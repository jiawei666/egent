// Package bridge 在回环端口提供配对、验签和受限的内核协议转发。
package bridge

import (
	"bufio"
	"context"
	"crypto/subtle"
	"encoding/base32"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const endpoint = "https://egent-api.yuanjiawei.me"

func (g *gateway) invite(asJSON bool) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	secret := base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(randomBytes(32))
	if asJSON {
		payload, _ := json.Marshal(map[string]string{"endpoint": endpoint, "secret": secret})
		fmt.Fprintln(g.output, string(payload))
	} else {
		qr, err := terminalQR(secret)
		if err != nil {
			return err
		}
		fmt.Fprint(g.output, "用 Egent 扫码即连接 · 5 分钟内有效 · 请勿分享\n", qr)
	}
	g.secret = secret
	g.expires = time.Now().Add(5 * time.Minute)
	return nil
}

func (g *gateway) pair(w http.ResponseWriter, r *http.Request, body []byte) {
	var request struct {
		Secret    string `json:"secret"`
		PublicKey []byte `json:"publicKey"`
		Name      string `json:"name"`
	}
	if json.Unmarshal(body, &request) != nil || !validName(request.Name) {
		fail(w, 400)
		return
	}
	d := &device{Name: request.Name, PublicKey: request.PublicKey}
	if d.init() != nil {
		fail(w, 400)
		return
	}
	g.mu.Lock()
	if g.secret == "" || !time.Now().Before(g.expires) || subtle.ConstantTimeCompare([]byte(request.Secret), []byte(g.secret)) != 1 || r.Context().Err() != nil {
		g.mu.Unlock()
		fail(w, 403)
		return
	}
	id := newID()
	g.devices[id] = d
	if err := g.saveLocked(); err != nil {
		delete(g.devices, id)
		g.mu.Unlock()
		fail(w, 500)
		return
	}
	g.secret = ""
	g.mu.Unlock()
	fmt.Fprintf(g.output, "已配对 %q %s\n", d.Name, id)
	respond(w, "deviceID", id)
}

func (g *gateway) command(line string) error {
	args := strings.Fields(line)
	if len(args) == 0 {
		return nil
	}
	switch {
	case len(args) == 1 && (args[0] == "pair" || args[0] == "pair-json"):
		return g.invite(args[0] == "pair-json")
	case len(args) == 2 && args[0] == "revoke":
		return g.revoke(args[1])
	case len(args) == 1 && args[0] == "list":
		g.mu.Lock()
		defer g.mu.Unlock()
		for id, d := range g.devices {
			fmt.Fprintf(g.output, "%s %q\n", id, d.Name)
		}
		return nil
	}
	return errors.New("命令：pair、pair-json、list、revoke <设备 ID>、quit")
}

func (g *gateway) console(input io.Reader) error {
	scanner := bufio.NewScanner(input)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "quit" {
			return nil
		}
		if err := g.command(line); err != nil {
			fmt.Fprintln(g.output, err)
		}
	}
	return scanner.Err()
}

// Run 在前台运行网关。使用已有内核，退出时仅关闭手机通道。
func Run(ctx context.Context, port, kernelPort int, input io.Reader, output io.Writer, showCode bool) error {
	if kernelPort < 1 || kernelPort > 65535 || port < 0 || port > 65535 {
		return errors.New("无效端口")
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	dir, err := filepath.Abs(filepath.Join(home, ".egent", "bridge"))
	if err != nil {
		return err
	}
	listener, err := net.Listen("tcp4", fmt.Sprintf("127.0.0.1:%d", port))
	if err != nil {
		return err
	}
	defer listener.Close()
	g, err := newGateway(dir, output)
	if err != nil {
		return err
	}
	g.upstream = fmt.Sprintf("http://127.0.0.1:%d", kernelPort)
	if listener.Addr().(*net.TCPAddr).Port == kernelPort {
		return errors.New("网关与内核不能共用端口")
	}
	server := &http.Server{Handler: g, ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 60 * time.Second, IdleTimeout: 90 * time.Second, MaxHeaderBytes: 16 << 10}
	defer server.Close()
	done := make(chan error, 2)
	fmt.Fprintf(output, "%s → 127.0.0.1:%d。输入 pair 刷新二维码、list 列出设备、revoke <设备 ID> 撤销、quit 退出。\n", listener.Addr(), kernelPort)
	if showCode {
		if err := g.invite(false); err != nil {
			return err
		}
	}
	go func() { done <- server.Serve(listener) }()
	go func() { done <- g.console(input) }()
	select {
	case err := <-done:
		return err
	case <-ctx.Done():
		return ctx.Err()
	}
}
