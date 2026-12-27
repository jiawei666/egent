package config

import (
	"os"
	"path/filepath"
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
		"EGENT_LLM_PROVIDER=openai\n" +
		"EGENT_LLM_API_KEY=from-dotenv\n"
	if err := os.WriteFile(filepath.Join(work, ".env"), []byte(dotenv), 0o600); err != nil {
		t.Fatal(err)
	}
	configDir := filepath.Join(home, ".egent")
	if err := os.MkdirAll(configDir, 0o700); err != nil {
		t.Fatal(err)
	}
	settings := `{"llm":{"provider":"openai","api_key":"from-config"}}`
	if err := os.WriteFile(filepath.Join(configDir, ConfigFileName), []byte(settings), 0o600); err != nil {
		t.Fatal(err)
	}

	t.Run("开发构建读 .env", func(t *testing.T) {
		clearEgentEnv(t)
		cfg, err := Load(devVersion)
		if err != nil {
			t.Fatal(err)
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
