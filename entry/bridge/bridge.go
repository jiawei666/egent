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
	"strings"
	"time"
)

// Host 是网关启动时确定的主机信息，不包含隧道凭据或本机路径。
type Host struct {
	Name     string `json:"name"`
	Endpoint string `json:"endpoint"`
	LegacyQR bool   `json:"-"`
}

type invitation struct {
	Version int `json:"version"`
	Host
	Secret string `json:"secret"`
}

func (g *gateway) invite(out io.Writer, asJSON bool) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	secret := base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(randomBytes(32))
	payload, err := json.Marshal(invitation{Version: 2, Host: g.host, Secret: secret})
	if err != nil {
		return err
	}
	if asJSON {
		if _, err := fmt.Fprintln(out, string(payload)); err != nil {
			return err
		}
	} else {
		if g.host.LegacyQR {
			payload = []byte("EGENT:1:" + secret)
		}
		qr, err := terminalQR(string(payload))
		if err != nil {
			return err
		}
		if _, err := io.WriteString(out, qr); err != nil {
			return err
		}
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
	return g.execute(strings.Fields(line), g.output)
}

func (g *gateway) execute(args []string, out io.Writer) error {
	switch {
	case len(args) == 1 && (args[0] == "pair" || args[0] == "pair-json"):
		return g.invite(out, args[0] == "pair-json")
	case len(args) == 2 && args[0] == "revoke":
		return g.revoke(args[1])
	case len(args) == 1 && args[0] == "list":
		g.mu.Lock()
		defer g.mu.Unlock()
		for id, d := range g.devices {
			fmt.Fprintf(out, "%s %q\n", id, d.Name)
		}
		return nil
	}
	return errors.New("命令：pair、pair-json、list、revoke <设备 ID>、quit")
}

func (g *gateway) console(input io.Reader) error {
	scanner := bufio.NewScanner(input)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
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
func Run(ctx context.Context, host Host, port, kernelPort int, input io.Reader, output io.Writer, showCode bool) error {
	return run(ctx, host, port, kernelPort, input, output, showCode, nil)
}

// RunManaged 不读终端、不生成邀请，两个监听器都就绪后才允许启动隧道。
func RunManaged(ctx context.Context, host Host, port, kernelPort int, ready chan<- struct{}) error {
	return run(ctx, host, port, kernelPort, nil, io.Discard, false, ready)
}

func run(ctx context.Context, host Host, port, kernelPort int, input io.Reader, output io.Writer, showCode bool, ready chan<- struct{}) error {
	if kernelPort < 1 || kernelPort > 65535 || port < 0 || port > 65535 {
		return errors.New("无效端口")
	}
	dir, err := bridgeDir()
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
	g.host = host
	g.upstream = fmt.Sprintf("http://127.0.0.1:%d", kernelPort)
	if listener.Addr().(*net.TCPAddr).Port == kernelPort {
		return errors.New("网关与内核不能共用端口")
	}
	server := &http.Server{Handler: g, ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 60 * time.Second, IdleTimeout: 90 * time.Second, MaxHeaderBytes: 16 << 10}
	defer server.Close()
	done := make(chan error, 3)
	control, err := listenControl(dir)
	if err != nil {
		return err
	}
	defer control.Close()
	fmt.Fprintf(output, "%s → 127.0.0.1:%d。另开终端执行 egent pair、egent list、egent revoke <设备 ID> 或 egent quit。\n", listener.Addr(), kernelPort)
	if showCode {
		if err := g.invite(output, false); err != nil {
			return err
		}
	}
	go func() { done <- g.serveControl(control) }()
	go func() { done <- server.Serve(listener) }()
	if input != nil {
		go func() { done <- g.console(input) }()
	}
	if ready != nil {
		close(ready)
	}
	select {
	case err := <-done:
		return err
	case <-ctx.Done():
		return ctx.Err()
	}
}
