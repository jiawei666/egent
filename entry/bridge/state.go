package bridge

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

const skew = 60

var uuid = regexp.MustCompile(`(?i)^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`)

func randomBytes(size int) []byte {
	b := make([]byte, size)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return b
}

func newID() string {
	b := randomBytes(16)
	b[6] = b[6]&15 | 64
	b[8] = b[8]&63 | 128
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[:4], b[4:6], b[6:8], b[8:10], b[10:])
}

type device struct {
	Name      string           `json:"name"`
	PublicKey []byte           `json:"publicKey"`
	Nonces    map[string]int64 `json:"nonces"`
	key       *ecdsa.PublicKey
	ctx       context.Context
	cancel    context.CancelFunc
}

func (d *device) init() error {
	x, y := elliptic.Unmarshal(elliptic.P256(), d.PublicKey)
	if x == nil {
		return errors.New("无效的 P256 公钥")
	}
	d.key = &ecdsa.PublicKey{Curve: elliptic.P256(), X: x, Y: y}
	d.ctx, d.cancel = context.WithCancel(context.Background())
	if d.Nonces == nil {
		d.Nonces = make(map[string]int64)
	}
	return nil
}

func (g *gateway) load() error {
	if err := os.MkdirAll(g.dir, 0700); err != nil {
		return err
	}
	g.devices = make(map[string]*device)
	data, err := os.ReadFile(filepath.Join(g.dir, "devices.json"))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if err = json.Unmarshal(data, &g.devices); err != nil {
		return err
	}
	if g.devices == nil {
		return errors.New("设备文件无效")
	}
	for id, d := range g.devices {
		if d == nil || !uuid.MatchString(id) {
			return errors.New("设备记录无效")
		}
		if err := d.init(); err != nil {
			return err
		}
	}
	return nil
}

// 将短期防重放记录与设备一起原子替换，进程重启后仍拒绝重复请求。
func (g *gateway) saveLocked() error {
	f, err := os.CreateTemp(g.dir, ".devices-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	err = json.NewEncoder(f).Encode(g.devices)
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	return os.Rename(f.Name(), filepath.Join(g.dir, "devices.json"))
}

func (g *gateway) revoke(id string) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	d := g.devices[id]
	if d == nil {
		return errors.New("设备不存在")
	}
	delete(g.devices, id)
	if err := g.saveLocked(); err != nil {
		g.devices[id] = d
		return err
	}
	d.cancel()
	return nil
}

type credentials struct{ device, client, timestamp, nonce, control, signature string }

func (g *gateway) authenticate(c credentials, path string, body []byte, filename string) (*device, int) {
	if !uuid.MatchString(c.device) || !uuid.MatchString(c.client) || !uuid.MatchString(c.nonce) {
		return nil, 401
	}
	switch c.control {
	case "":
	case "heartbeat", "disconnect":
		if path != "/egent.v2.SystemService/GetInfo" {
			return nil, 401
		}
	case "takeover":
		if path != "/egent.v2.SessionService/HoldSession" {
			return nil, 401
		}
	default:
		return nil, 401
	}
	ts, err := strconv.ParseInt(c.timestamp, 10, 64)
	if err != nil || strconv.FormatInt(ts, 10) != c.timestamp {
		return nil, 401
	}
	sig, err := base64.StdEncoding.Strict().DecodeString(c.signature)
	if err != nil {
		return nil, 401
	}
	digest := sha256.Sum256(body)
	signed := strings.Join([]string{c.device, c.client, c.timestamp, c.nonce, c.control, path, fmt.Sprintf("%x", digest)}, "\n")
	if path == "/files" {
		signed += "\n" + filename
	}
	hash := sha256.Sum256([]byte(signed))
	g.mu.Lock()
	defer g.mu.Unlock()
	now := time.Now().Unix()
	d := g.devices[c.device]
	nonce := strings.ToLower(c.nonce)
	if ts < now-skew || ts > now+skew || d == nil || d.Nonces[nonce] >= now || !ecdsa.VerifyASN1(d.key, hash[:], sig) {
		return nil, 401
	}
	for n, expiry := range d.Nonces {
		if expiry < now {
			delete(d.Nonces, n)
		}
	}
	d.Nonces[nonce] = ts + skew
	if err := g.saveLocked(); err != nil {
		delete(d.Nonces, nonce)
		return nil, 500
	}
	return d, 0
}
