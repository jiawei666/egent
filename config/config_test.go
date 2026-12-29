package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestDotEnvOnlyForDevBuild 钉住「只有开发构建读当前目录 .env」：正式构建在带 .env
// 的仓库目录里启动时，内核地址、数据库路径和模型凭据都只来自用户配置文件，否则装了
// 正式版也会跑去连开发版内核、用开发版的库。
func TestDotEnvOnlyForDevBuild(t *testing.T) {
	// 进程环境会盖过 .env，先让测试自己说了算。
	clearEgentEnv := func(t *testing.T) {
		t.Helper()
		for _, name := range []string{
			"EGENT_SERVE_ADDR",
			"EGENT_SQLITE_PATH",
			"EGENT_LOG_PATH",
			"EGENT_LLM_PROVIDER",
			"EGENT_LLM_API_KEY",
			"EGENT_LLM_MODEL",
			"EGENT_WORKDIR",
			"EGENT_MCP_CONFIG",
			"EGENT_MOBILE_NAME",
			"EGENT_MOBILE_ENDPOINT",
			"EGENT_MOBILE_TUNNEL_CONFIG",
		} {
			t.Setenv(name, "")
			if err := os.Unsetenv(name); err != nil {
				t.Fatal(err)
			}
		}
	}

	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	work := t.TempDir()
	t.Chdir(work)

	dotenv := "EGENT_SERVE_ADDR=127.0.0.1:8766\n" +
		"EGENT_SQLITE_PATH=./egent.db\n" +
		"EGENT_MOBILE_NAME=开发机\n" +
		"EGENT_LLM_PROVIDER=openai\n" +
		"EGENT_LLM_API_KEY=from-dotenv\n"
	if err := os.WriteFile(filepath.Join(work, ".env"), []byte(dotenv), 0o600); err != nil {
		t.Fatal(err)
	}
	configDir := filepath.Join(home, ".egent")
	if err := os.MkdirAll(configDir, 0o700); err != nil {
		t.Fatal(err)
	}
	settings := `{"llm":{"provider":"openai","api_key":"from-config"},"mobile":{"name":" 用户主机 "}}`
	if err := os.WriteFile(filepath.Join(configDir, ConfigFileName), []byte(settings), 0o600); err != nil {
		t.Fatal(err)
	}

	t.Run("开发构建读 .env", func(t *testing.T) {
		clearEgentEnv(t)
		cfg, err := Load(devVersion)
		if err != nil {
			t.Fatal(err)
		}
		if m, err := LoadMobile(""); err != nil || m != cfg.Mobile || m.Name != "开发机" {
			t.Fatalf("开发版手机访问配置 = %+v, %v", m, err)
		}
		if !cfg.DevMode {
			t.Error("开发构建在含 .env 的目录里应当进入开发模式")
		}
		if cfg.LLM.APIKey != "from-dotenv" {
			t.Errorf("api_key = %q，期望取 .env", cfg.LLM.APIKey)
		}
		if cfg.SQLite.Path != "./egent.db" {
			t.Errorf("数据库 = %q，期望取 .env 里的相对路径", cfg.SQLite.Path)
		}
		if got := DefaultAddr(); got != "127.0.0.1:8766" {
			t.Errorf("内核地址 = %q，期望取 .env", got)
		}
	})

	t.Run("正式构建不读 .env", func(t *testing.T) {
		clearEgentEnv(t)
		cfg, err := Load("1.4.0")
		if err != nil {
			t.Fatal(err)
		}
		if cfg.Mobile.Name != "用户主机" {
			t.Errorf("手机访问名称 = %q", cfg.Mobile.Name)
		}
		if cfg.DevMode {
			t.Error("正式构建不该进入开发模式")
		}
		if cfg.LLM.APIKey != "from-config" {
			t.Errorf("api_key = %q，期望取用户配置文件", cfg.LLM.APIKey)
		}
		want := filepath.Join(configDir, "egent.db")
		if cfg.SQLite.Path != want {
			t.Errorf("数据库 = %q，期望 %q", cfg.SQLite.Path, want)
		}
		if got := DefaultAddr(); got != "127.0.0.1:8765" {
			t.Errorf("内核地址 = %q，期望正式版的默认地址", got)
		}
	})

	t.Run("手机访问独立加载且仅在缺失隧道文件时沿用旧入口", func(t *testing.T) {
		clearEgentEnv(t)
		home := t.TempDir()
		t.Setenv("HOME", home)
		t.Setenv("USERPROFILE", home)
		m, err := LoadMobile("1.4.0")
		if err != nil || m != (Mobile{}) {
			t.Fatalf("空配置 = %+v, %v", m, err)
		}
		path := filepath.Join(home, ".egent", ConfigFileName)
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Fatalf("不应生成模板: %v", err)
		}
		got, err := m.Resolve(18766)
		host, _ := os.Hostname()
		for raw, want := range map[string]string{
			"  MacBook Pro  ":                  "MacBook Pro",
			strings.Repeat("机", 64) + ".local": strings.Repeat("机", 64),
			"":                                 "Egent", "a\nb": "Egent",
		} {
			if name := defaultMobileName(raw); name != want {
				t.Errorf("自动主机名 = %q，期望 %q", name, want)
			}
		}
		if err != nil || got.Name != defaultMobileName(host) || got.Endpoint != LegacyMobileEndpoint || !got.LegacyQR ||
			got.TunnelConfig != filepath.Join(home, ".cloudflared", "egent-mobile.yml") {
			t.Fatalf("默认值 = %+v, %v", got, err)
		}
		for _, explicit := range []Mobile{{Name: got.Name}, {Endpoint: LegacyMobileEndpoint}} {
			if got, err := explicit.Resolve(18766); err != nil || got.LegacyQR {
				t.Errorf("自定义名称或入口仍使用旧版二维码: %+v, %v", got, err)
			}
		}
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		settings := `{"mobile":{"name":"主机","tunnel_config":"~/test.yml","endpoint":"https://file.example.com"}}`
		if err := os.WriteFile(path, []byte(settings), 0o600); err != nil {
			t.Fatal(err)
		}
		m, err = LoadMobile("1.4.0")
		if err != nil || m.Endpoint != "https://file.example.com" || m.Name != "主机" {
			t.Fatalf("无模型配置 = %+v, %v", m, err)
		}
		m.Endpoint = ""
		if _, err := m.Resolve(18766); err == nil {
			t.Fatal("指定的隧道文件不存在时不能回退到旧域名")
		}
		tunnel := filepath.Join(home, "test.yml")
		writeTunnel := func(content string) {
			t.Helper()
			if err := os.WriteFile(tunnel, []byte(content), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		const valid = `ingress:
- hostname: other.example.com
  service: http://127.0.0.1:18767
- hostname: Mobile.Example.com
  service: http://127.0.0.1:18766
- service: http_status:404
`
		writeTunnel(valid)
		got, err = m.Resolve(18766)
		if err != nil || got.Endpoint != "https://mobile.example.com" || got.TunnelConfig != tunnel {
			t.Fatalf("隧道解析 = %+v, %v", got, err)
		}
		writeTunnel(strings.Replace(valid, "Mobile.Example.com", "egent-api.yuanjiawei.me", 1) + `- hostname: "*.example.com"
  service: http://127.0.0.1:18766
`)
		got, err = (Mobile{TunnelConfig: tunnel}).Resolve(18766)
		if err != nil || !got.LegacyQR || got.Endpoint != LegacyMobileEndpoint {
			t.Fatalf("旧入口和通配符共存 = %+v, %v", got, err)
		}
		for _, content := range []string{
			strings.ReplaceAll(valid, "18767", "18766"),
			strings.ReplaceAll(valid, "18766", "18767"),
			strings.ReplaceAll(valid, "Mobile.Example.com", `"*.example.com"`),
			strings.ReplaceAll(valid, "Mobile.Example.com", "127.0.0.1"),
			valid + "---\n" + valid,
			"ingress: [",
		} {
			writeTunnel(content)
			if _, err := m.Resolve(18766); err == nil {
				t.Errorf("误接受隧道配置 %q", content)
			}
		}
		t.Setenv("EGENT_MOBILE_NAME", " 环境主机 ")
		t.Setenv("EGENT_MOBILE_ENDPOINT", " HTTPS://ENV.example.com ")
		t.Setenv("EGENT_MOBILE_TUNNEL_CONFIG", "test.yml")
		t.Chdir(home)
		m, err = LoadMobile("1.4.0")
		if err != nil {
			t.Fatal(err)
		}
		got, err = m.Resolve(18766)
		if err != nil || got.Name != "环境主机" || got.Endpoint != "https://env.example.com" || got.TunnelConfig != tunnel {
			t.Fatalf("显式指定入口 = %+v, %v", got, err)
		}
		for _, endpoint := range []string{
			"http://a.com", "https://user@a.com", "https://a.com:443", "https://a.com/",
			"https://a.com?", "https://a.com#", "https://localhost", "https://127.0.0.1",
			"https://0x7f.0x1", "https://中文.com", "https://a..com", "https://-a.com",
		} {
			if _, err := (Mobile{Endpoint: endpoint}).Resolve(18766); err == nil {
				t.Errorf("误接受入口 %q", endpoint)
			}
		}
		for _, name := range []string{"主\n机", strings.Repeat("机", 65)} {
			if _, err := (Mobile{Name: name, Endpoint: LegacyMobileEndpoint}).Resolve(18766); err == nil {
				t.Errorf("误接受名称 %q", name)
			}
		}
	})

	t.Run("shutdown 只按同一条门槛取地址", func(t *testing.T) {
		clearEgentEnv(t)
		if err := LoadDotEnv(devVersion); err != nil {
			t.Fatal(err)
		}
		if got := DefaultAddr(); got != "127.0.0.1:8766" {
			t.Errorf("开发构建解析到的内核地址 = %q，期望 %q", got, "127.0.0.1:8766")
		}

		// 正式构建不载入 .env，取到的仍是正式版地址；用户配置文件写坏也不影响这个入口。
		clearEgentEnv(t)
		if err := os.WriteFile(filepath.Join(configDir, ConfigFileName), []byte("{"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := LoadDotEnv("1.4.0"); err != nil {
			t.Fatal(err)
		}
		if got := DefaultAddr(); got != "127.0.0.1:8765" {
			t.Errorf("正式构建解析到的内核地址 = %q，期望 %q", got, "127.0.0.1:8765")
		}
	})
}
