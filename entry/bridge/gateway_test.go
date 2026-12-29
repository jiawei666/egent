package bridge

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const info = "/egent.v2.SystemService/GetInfo"
const hold = "/egent.v2.SessionService/HoldSession"

type terminal chan string

func (out terminal) Write(b []byte) (int, error) { out <- string(b); return len(b), nil }
func (out terminal) read(t *testing.T) string {
	t.Helper()
	select {
	case s := <-out:
		return s
	case <-time.After(2 * time.Second):
		t.Fatal("控制台超时")
	}
	return ""
}

type phone struct {
	key        *ecdsa.PrivateKey
	id, client string
}

func paired(t *testing.T) (*gateway, phone) {
	t.Helper()
	out := make(terminal, 4)
	g, err := newGateway(t.TempDir(), out)
	if err != nil {
		t.Fatal(err)
	}
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	pub := elliptic.Marshal(key.Curve, key.X, key.Y)
	g.host = Host{Name: "主机 A", Endpoint: "https://mac.example.com"}
	if err := g.command("pair-json"); err != nil {
		t.Fatal(err)
	}
	data := strings.Split(strings.TrimSpace(out.read(t)), "\n")
	var invite invitation
	if len(data) == 0 || json.Unmarshal([]byte(data[len(data)-1]), &invite) != nil || invite.Version != 2 || invite.Host != g.host || invite.Secret == "" {
		t.Fatal("配对信息无效")
	}
	payload, _ := json.Marshal(map[string]any{"publicKey": pub, "secret": invite.Secret, "name": "iPhone"})
	issue := func() *httptest.ResponseRecorder {
		req := httptest.NewRequest("POST", "/pair", bytes.NewReader(payload))
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		g.ServeHTTP(rec, req)
		return rec
	}
	done := make(chan *httptest.ResponseRecorder, 2)
	for range 2 {
		go func() { done <- issue() }()
	}
	var rec *httptest.ResponseRecorder
	for range 2 {
		select {
		case response := <-done:
			if response.Code == 200 && rec == nil {
				rec = response
			} else if response.Code != 403 {
				t.Fatal("重复绑定")
			}
		case <-time.After(2 * time.Second):
			t.Fatal("扫码后未直接连接")
		}
	}
	if rec == nil {
		t.Fatal("没有设备配对成功")
	}
	var result map[string]string
	if rec.Code != 200 || json.Unmarshal(rec.Body.Bytes(), &result) != nil || !uuid.MatchString(result["deviceID"]) || issue().Code != 403 {
		t.Fatal(rec)
	}
	return g, phone{key, result["deviceID"], newID()}
}

func (p phone) request(t *testing.T, path, control, body string) *http.Request {
	t.Helper()
	return p.requestAt(t, path, control, body, time.Now().Unix())
}

func (p phone) requestAt(t *testing.T, path, control, body string, seconds int64, filename ...string) *http.Request {
	t.Helper()
	r := httptest.NewRequest("POST", path, strings.NewReader(body))
	media := "application/json"
	if path == watch {
		media = "application/connect+json"
	} else if path == "/files" {
		media = "application/octet-stream"
	}
	ts := fmt.Sprint(seconds)
	nonce := strings.ToUpper(newID())
	canonical := fmt.Sprintf("%s\n%s\n%s\n%s\n%s\n%s\n%x", p.id, p.client, ts, nonce, control, path, sha256.Sum256([]byte(body)))
	if path == "/files" {
		encoded := base64.StdEncoding.EncodeToString([]byte(filename[0]))
		r.Header.Set("X-Filename", encoded)
		canonical += "\n" + encoded
	}
	sum := sha256.Sum256([]byte(canonical))
	sig, err := ecdsa.SignASN1(rand.Reader, p.key, sum[:])
	if err != nil {
		t.Fatal(err)
	}
	for k, v := range map[string]string{"Content-Type": media, "X-Device-ID": p.id, "Egent-Client-Id": p.client, "X-Timestamp": ts, "X-Nonce": nonce, "X-Signature": base64.StdEncoding.EncodeToString(sig)} {
		r.Header.Set(k, v)
	}
	if control != "" {
		r.Header.Set("Egent-Session-Control", control)
	}
	return r
}
func check(t *testing.T, g *gateway, r *http.Request, status int) *httptest.ResponseRecorder {
	t.Helper()
	w := httptest.NewRecorder()
	g.ServeHTTP(w, r)
	if w.Code != status {
		t.Fatalf("%s: got %d want %d", r.URL.Path, w.Code, status)
	}
	return w
}

func checkHostNameOnConnect(t *testing.T) {
	g, p := paired(t)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, "{}")
	}))
	defer server.Close()
	g.upstream = server.URL
	const path = "/egent.v2.SessionService/ListSessions"
	g.host.Name = "办公 Mac"
	if got := check(t, g, p.request(t, path, "", "{}"), 200).Header().Get("Egent-Host-Name"); got != base64.StdEncoding.EncodeToString([]byte(g.host.Name)) {
		t.Fatalf("主机名错误 %q", got)
	}
	req := p.request(t, path, "", "{}")
	req.Header.Del("X-Signature")
	if check(t, g, req, 401).Header().Get("Egent-Host-Name") != "" {
		t.Fatal("未认证响应泄露主机名")
	}
}

func TestRPC(t *testing.T) {
	t.Run("已认证连接同步主机名", checkHostNameOnConnect)
	g, p := paired(t)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Signature") != "" || r.Header.Get("Authorization") != "" || r.Header.Get(clientHeader) != p.client || r.Header.Get("Connect-Protocol-Version") != "1" {
			t.Error(r.Header)
		}
		switch r.URL.Path {
		case info:
			if r.Header.Get(controlHeader) != "heartbeat" {
				t.Error("心跳头丢失")
			}
			w.Header().Set(controlHeader, "held")
			w.Header().Set("Set-Cookie", "secret")
			io.WriteString(w, "{}")
		case hold:
			if r.Header.Get(controlHeader) != "takeover" {
				t.Error("接管头丢失")
			}
			w.WriteHeader(400)
			io.WriteString(w, `{"code":"failed_precondition"}`)
		case "/egent.v2.SystemService/ListModels", "/egent.v2.SystemService/SelectModel",
			"/egent.v2.TurnService/GetTurnPlan", "/egent.v2.GoalService/GetGoal",
			"/egent.v2.SessionService/ListSubagents", "/egent.v2.ModelContextService/GetModelContext":
			io.WriteString(w, "{}")
		case "/egent.v2.SessionService/ListSessions":
			http.Redirect(w, r, "/unexpected", 307)
		default:
			t.Error(r.URL.Path)
		}
	}))
	defer server.Close()
	g.upstream = server.URL
	req := p.request(t, info, "heartbeat", "{}")
	req.Header.Set("Authorization", "secret")
	response := check(t, g, req, 200)
	if response.Header().Get(controlHeader) != "held" || response.Header().Get("Set-Cookie") != "" {
		t.Fatal(response.Header())
	}
	reloaded, err := newGateway(g.dir, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	reloaded.upstream = server.URL
	req.Body = io.NopCloser(strings.NewReader("{}"))
	check(t, reloaded, req, 401)
	if check(t, reloaded, p.request(t, hold, "takeover", "{}"), 400).Body.String() != `{"code":"failed_precondition"}` {
		t.Fatal("错误被重写")
	}
	for _, offset := range []int64{-120, 120} {
		check(t, g, p.requestAt(t, info, "heartbeat", "{}", time.Now().Unix()+offset), 401)
	}
	check(t, g, p.request(t, info, "takeover", "{}"), 401)
	check(t, g, p.request(t, hold, "disconnect", "{}"), 401)
	check(t, g, p.request(t, "/egent.v2.SystemService/Shutdown", "", "{}"), 404)
	for _, method := range []string{"SystemService/ListModels", "SystemService/SelectModel", "TurnService/GetTurnPlan", "GoalService/GetGoal", "SessionService/ListSubagents", "ModelContextService/GetModelContext"} {
		path := "/egent.v2." + method
		check(t, g, p.request(t, path, "", "{}"), 200)
		req := p.request(t, path, "", "{}")
		req.Header.Del("X-Signature")
		check(t, g, req, 401)
	}
	for _, method := range []string{"GoalService/ClearGoal", "ModelContextService/CompactSession", "SessionService/CloseSession"} {
		check(t, g, p.request(t, "/egent.v2."+method, "", "{}"), 404)
	}
	check(t, g, p.request(t, "/egent.v2.SessionService/ListSessions", "", "{}"), 502)
	for _, alter := range []func(*http.Request){
		func(r *http.Request) { r.Header.Set(controlHeader, "disconnect") },
		func(r *http.Request) { r.Header.Set(clientHeader, newID()) },
		func(r *http.Request) { r.Header.Add("X-Nonce", newID()) },
		func(r *http.Request) { r.Body = io.NopCloser(strings.NewReader("{ }")) },
	} {
		r := p.request(t, info, "heartbeat", "{}")
		alter(r)
		w := httptest.NewRecorder()
		g.ServeHTTP(w, r)
		if w.Code != 400 && w.Code != 401 {
			t.Fatal(w.Code)
		}
	}
}

func TestUpload(t *testing.T) {
	g, p := paired(t)
	upload := func(name string) *http.Request {
		return p.requestAt(t, "/files", "", "\x00data", time.Now().Unix(), name)
	}
	for _, name := range []string{"../test", "..", "/absolute", `C:\abc`, "bad\x00", "\xff"} {
		check(t, g, upload(name), 400)
	}
	renamed := upload("a.txt")
	renamed.Header.Set("X-Filename", base64.StdEncoding.EncodeToString([]byte("b.txt")))
	check(t, g, renamed, 401)
	r := upload("big")
	r.ContentLength = fileLimit + 1
	check(t, g, r, 413)
	var result map[string]string
	for range 2 {
		w := check(t, g, upload("设计.txt"), 200)
		if err := json.Unmarshal(w.Body.Bytes(), &result); err != nil {
			t.Fatal(err)
		}
		path := result["path"]
		b, err := os.ReadFile(path)
		if err != nil || string(b) != "\x00data" || filepath.Dir(filepath.Dir(path)) != filepath.Join(g.dir, "uploads") {
			t.Fatal(path, err)
		}
		for file, perm := range map[string]os.FileMode{path: 0600, filepath.Dir(path): 0700} {
			checkUploadAccess(t, file, perm)
		}
	}
	g.mu.Lock()
	g.minute = time.Now().Unix() / 60
	g.uploads = 12
	g.mu.Unlock()
	check(t, g, upload("rate"), 429)
}

func TestLargeTurn(t *testing.T) {
	g, p := paired(t)
	body := `{"data":"` + strings.Repeat("a", 2<<20) + `"}`
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n, err := io.Copy(io.Discard, r.Body)
		if err != nil || n != int64(len(body)) {
			t.Error("大请求被截断", n, err)
		}
		w.WriteHeader(200)
	}))
	defer upstream.Close()
	g.upstream = upstream.URL
	check(t, g, p.request(t, info, "", body), 413)
	for _, path := range []string{"/egent.v2.TurnService/StartTurn", "/egent.v2.TurnService/InjectInput"} {
		r := p.request(t, path, "", body)
		g.files <- struct{}{}
		g.files <- struct{}{}
		check(t, g, r, 429)
		<-g.files
		<-g.files
		check(t, g, r, 200)
		r = p.request(t, path, "", "{}")
		r.ContentLength = 44<<20 + 1
		check(t, g, r, 413)
		r.ContentLength = 44 << 20
		g.files <- struct{}{}
		g.files <- struct{}{}
		check(t, g, r, 429)
		r.ContentLength = -1
		check(t, g, r, 429)
		<-g.files
		<-g.files
	}
}

func TestStreamRevocation(t *testing.T) {
	g, p := paired(t)
	closed := make(chan struct{})
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer close(closed)
		b, _ := io.ReadAll(r.Body)
		if string(b) != "\x00\x00\x00\x00\x02{}" || r.Header.Get("Content-Type") != "application/connect+json" {
			t.Error("流请求被重写")
		}
		w.Header().Set("Content-Type", "application/connect+json")
		io.WriteString(w, "frame")
		w.(http.Flusher).Flush()
		<-r.Context().Done()
	}))
	defer upstream.Close()
	g.upstream = upstream.URL
	server := httptest.NewServer(g)
	defer server.Close()
	r := p.request(t, watch, "", "\x00\x00\x00\x00\x02{}")
	req, _ := http.NewRequest("POST", server.URL+watch, r.Body)
	req.Header = r.Header
	resp, err := (&http.Client{Timeout: 3 * time.Second}).Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b := make([]byte, 5)
	if _, err := io.ReadFull(resp.Body, b); err != nil || string(b) != "frame" {
		t.Fatal(err, string(b))
	}
	if err := g.command("revoke " + p.id); err != nil {
		t.Fatal(err)
	}
	select {
	case <-closed:
	case <-time.After(time.Second):
		t.Fatal("撤销后上游未关闭")
	}
	reloaded, err := newGateway(g.dir, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	check(t, reloaded, p.request(t, info, "", "{}"), 401)
}
