package main

import (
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
