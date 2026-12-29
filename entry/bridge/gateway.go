package bridge

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"
)

const (
	clientHeader  = "Egent-Client-Id"
	controlHeader = "Egent-Session-Control"
	watch         = "/egent.v2.EventService/WatchEvents"
	fileLimit     = 32 << 20
)

func rpcAllowed(path string) bool {
	switch path {
	case "/egent.v2.SystemService/GetInfo",
		"/egent.v2.SystemService/ListModels", "/egent.v2.SystemService/SelectModel",
		"/egent.v2.SessionService/ListSessions", "/egent.v2.SessionService/CreateSession",
		"/egent.v2.SessionService/GetSession", "/egent.v2.SessionService/HoldSession",
		"/egent.v2.ConversationService/ListMessages", "/egent.v2.SessionService/ListSubagents",
		"/egent.v2.TurnService/GetTurnPlan", "/egent.v2.GoalService/GetGoal",
		"/egent.v2.ModelContextService/GetModelContext",
		"/egent.v2.TurnService/StartTurn", "/egent.v2.TurnService/GetTurn",
		"/egent.v2.TurnService/ListTurns", "/egent.v2.TurnService/InjectInput",
		"/egent.v2.TurnService/CancelTurn", watch:
		return true
	}
	return false
}

type gateway struct {
	host                  Host
	dir, upstream         string
	output                io.Writer
	mu                    sync.Mutex
	devices               map[string]*device
	secret                string
	expires               time.Time
	minute                int64
	calls, pairs, uploads int
	active                chan struct{}
	files                 chan struct{}
}

func newGateway(dir string, output io.Writer) (*gateway, error) {
	g := &gateway{dir: dir, upstream: "http://127.0.0.1:8765", output: output, active: make(chan struct{}, 32), files: make(chan struct{}, 2)}
	return g, g.load()
}

// 隧道共用回环地址，限流不依赖客户端可伪造的转发头。
func (g *gateway) allow(path string) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	minute := time.Now().Unix() / 60
	if minute != g.minute {
		g.minute = minute
		g.calls, g.pairs, g.uploads = 0, 0, 0
	}
	switch path {
	case "/pair":
		g.pairs++
		return g.pairs <= 10
	case "/files":
		g.uploads++
		return g.uploads <= 12
	default:
		g.calls++
		return g.calls <= 600
	}
}

func fail(w http.ResponseWriter, status int) { http.Error(w, http.StatusText(status), status) }
func respond(w http.ResponseWriter, key, value string) {
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]string{key: value})
}

func (g *gateway) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store, no-transform")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	path := r.URL.Path
	if r.Method != "POST" || r.RequestURI != path || (!rpcAllowed(path) && path != "/pair" && path != "/files") {
		fail(w, 404)
		return
	}
	if !g.allow(path) {
		fail(w, 429)
		return
	}
	slots := g.active
	limit := int64(2 << 20)
	media := "application/json"
	switch path {
	case "/pair":
		limit = 4096
	case "/files":
		limit = fileLimit
		media = "application/octet-stream"
		slots = g.files
	case "/egent.v2.TurnService/StartTurn", "/egent.v2.TurnService/InjectInput":
		// 32 MiB PDF 以 base64 放入 JSON。未知长度时也先占用大请求名额。
		if r.ContentLength < 0 || r.ContentLength > limit {
			limit = 44 << 20
			slots = g.files
		}
	case watch:
		media = "application/connect+json"
	}
	select {
	case slots <- struct{}{}:
		defer func() { <-slots }()
	default:
		fail(w, 429)
		return
	}
	h := r.Header
	for _, k := range []string{"Content-Type", "X-Device-ID", clientHeader, "X-Timestamp", "X-Nonce", controlHeader, "X-Signature", "X-Filename"} {
		if len(h.Values(k)) > 1 {
			fail(w, 400)
			return
		}
	}
	if h.Get("Content-Type") != media || h.Get("Content-Encoding") != "" || h.Get("Connect-Content-Encoding") != "" {
		fail(w, 415)
		return
	}
	if r.ContentLength > limit {
		fail(w, 413)
		return
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, limit))
	if err != nil {
		fail(w, 413)
		return
	}
	if path == "/pair" {
		g.pair(w, r, body)
		return
	}
	c := credentials{h.Get("X-Device-ID"), h.Get(clientHeader), h.Get("X-Timestamp"), h.Get("X-Nonce"), h.Get(controlHeader), h.Get("X-Signature")}
	d, status := g.authenticate(c, path, body, h.Get("X-Filename"))
	if status != 0 {
		fail(w, status)
		return
	}
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	stop := context.AfterFunc(d.ctx, cancel)
	defer stop()
	if d.ctx.Err() != nil {
		fail(w, 401)
		return
	}
	if path == "/files" {
		g.upload(w, h.Get("X-Filename"), body)
		return
	}
	g.proxy(w, ctx, c, path, media, body)
}

func validName(name string) bool {
	return utf8.ValidString(name) && len(name) <= 200 && strings.TrimSpace(name) != "" && strings.IndexFunc(name, func(r rune) bool { return unicode.IsControl(r) || unicode.Is(unicode.Cf, r) }) < 0
}

func (g *gateway) upload(w http.ResponseWriter, encoded string, body []byte) {
	raw, err := base64.StdEncoding.Strict().DecodeString(encoded)
	name := string(raw)
	if err != nil || !validName(name) || strings.ContainsAny(name, `/\:`) || name == "." || name == ".." {
		fail(w, 400)
		return
	}
	root := filepath.Join(g.dir, "uploads")
	if err := os.MkdirAll(root, 0700); err != nil {
		fail(w, 500)
		return
	}
	dir, err := os.MkdirTemp(root, "file-*")
	if err != nil {
		fail(w, 500)
		return
	}
	if err := protectUpload(dir); err != nil {
		os.Remove(dir)
		fail(w, 500)
		return
	}
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, body, 0600); err != nil {
		os.Remove(path)
		os.Remove(dir)
		fail(w, 500)
		return
	}
	respond(w, "path", path)
}

// RoundTrip 不跟随重定向，也不经过环境代理。仅转发重新构造的协议头。
var transport = &http.Transport{DisableCompression: true, ResponseHeaderTimeout: 60 * time.Second, IdleConnTimeout: 90 * time.Second}

func (g *gateway) proxy(w http.ResponseWriter, ctx context.Context, c credentials, path, media string, body []byte) {
	req, err := http.NewRequestWithContext(ctx, "POST", g.upstream+path, bytes.NewReader(body))
	if err != nil {
		fail(w, 502)
		return
	}
	req.Header.Set("Content-Type", media)
	req.Header.Set("Connect-Protocol-Version", "1")
	req.Header.Set(clientHeader, c.client)
	if c.control != "" {
		req.Header.Set(controlHeader, c.control)
	}
	resp, err := transport.RoundTrip(req)
	if err != nil {
		fail(w, 502)
		return
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode/100 == 3 {
		fail(w, 502)
		return
	}
	for _, k := range []string{"Content-Type", controlHeader, "Retry-After"} {
		if v := resp.Header.Get(k); v != "" {
			w.Header().Set(k, v)
		}
	}
	// 已配对客户端在连接时刷新主机名。用 Base64 保留非 ASCII 名称。
	if path == "/egent.v2.SessionService/ListSessions" && resp.StatusCode == http.StatusOK && g.host.Name != "" {
		w.Header().Set("Egent-Host-Name", base64.StdEncoding.EncodeToString([]byte(g.host.Name)))
	}
	w.Header().Set("X-Accel-Buffering", "no")
	w.WriteHeader(resp.StatusCode)
	controller := http.NewResponseController(w)
	if path == watch {
		if controller.Flush() != nil {
			return
		}
	}
	buf := make([]byte, 32<<10)
	for {
		n, err := resp.Body.Read(buf)
		if ctx.Err() != nil {
			return
		}
		if n > 0 {
			controller.SetWriteDeadline(time.Now().Add(30 * time.Second))
			if _, e := w.Write(buf[:n]); e != nil {
				return
			}
			if path == watch && controller.Flush() != nil {
				return
			}
			controller.SetWriteDeadline(time.Time{})
		}
		if err == io.EOF {
			return
		}
		if err != nil {
			panic(http.ErrAbortHandler)
		}
	}
}
