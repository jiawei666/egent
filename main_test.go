package main

import (
	"bytes"
	"log"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestSetupProcessLogWritesStandardAndStructuredLogs 验证标准日志和 slog
// 都会追加写入可自动创建父目录的日志文件。
func TestSetupProcessLogWritesStandardAndStructuredLogs(t *testing.T) {
	originalLogOutput := log.Writer()
	originalLogFlags := log.Flags()
	originalLogger := slog.Default()
	t.Cleanup(func() {
		log.SetOutput(originalLogOutput)
		log.SetFlags(originalLogFlags)
		slog.SetDefault(originalLogger)
	})

	path := filepath.Join(t.TempDir(), "nested", "egent.log")
	closeLog, err := setupProcessLog(path)
	if err != nil {
		t.Fatalf("setupProcessLog() error = %v", err)
	}
	log.Print("standard logger entry")
	slog.Info("structured logger entry", "session_id", "session-test")
	if err := closeLog(); err != nil {
		t.Fatalf("close log error = %v", err)
	}

	content, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read log error = %v", err)
	}
	text := string(content)
	for _, expected := range []string{
		"standard logger entry",
		"structured logger entry",
		"session_id=session-test",
	} {
		if !strings.Contains(text, expected) {
			t.Fatalf("log content = %q, want %q", text, expected)
		}
	}
}

// TestRunCommandVersion 验证 --version 输出构建版本号。
func TestRunCommandVersion(t *testing.T) {
	original := version
	version = "1.2.3"
	t.Cleanup(func() { version = original })

	var out bytes.Buffer
	handled, err := runCommand([]string{"--version"}, &out)
	if err != nil {
		t.Fatalf("runCommand() error = %v", err)
	}
	if !handled {
		t.Fatal("handled = false, want true")
	}
	if got := out.String(); got != "egent 1.2.3\n" {
		t.Fatalf("output = %q", got)
	}
}

// TestRunCommandHelp 验证 --help 输出用法说明。
func TestRunCommandHelp(t *testing.T) {
	var out bytes.Buffer
	handled, err := runCommand([]string{"--help"}, &out)
	if err != nil || !handled {
		t.Fatalf("runCommand() = %v, %v", handled, err)
	}
	if !strings.Contains(out.String(), "config init") {
		t.Fatalf("output = %q", out.String())
	}
}

// TestRunCommandNoArgs 验证不带参数时继续启动 TUI。
func TestRunCommandNoArgs(t *testing.T) {
	var out bytes.Buffer
	handled, err := runCommand(nil, &out)
	if err != nil || handled {
		t.Fatalf("runCommand() = %v, %v, want handled=false", handled, err)
	}
}

// TestRunCommandUnknownCommand 验证未知命令返回错误。
func TestRunCommandUnknownCommand(t *testing.T) {
	var out bytes.Buffer
	handled, err := runCommand([]string{"serve"}, &out)
	if err == nil || !handled {
		t.Fatalf("runCommand() = %v, %v, want handled error", handled, err)
	}
}

// TestRunConfigInitWritesTemplate 验证 config init 在配置目录写入模板。
func TestRunConfigInitWritesTemplate(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)

	var out bytes.Buffer
	handled, err := runCommand([]string{"config", "init"}, &out)
	if err != nil || !handled {
		t.Fatalf("runCommand() = %v, %v", handled, err)
	}
	path := filepath.Join(home, ".egent", "config.json")
	if _, statErr := os.Stat(path); statErr != nil {
		t.Fatalf("stat config error = %v", statErr)
	}
	if !strings.Contains(out.String(), path) {
		t.Fatalf("output = %q, want path %q", out.String(), path)
	}

	if _, err := runCommand([]string{"config", "init"}, &out); err == nil {
		t.Fatal("second config init error = nil, want exists error")
	}
	if _, err := runCommand([]string{"config", "init", "--force"}, &out); err != nil {
		t.Fatalf("config init --force error = %v", err)
	}
}
