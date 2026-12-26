package kernel

import (
	"fmt"
	"log"
	"log/slog"
	"os"
	"path/filepath"
)

// setupProcessLog 把标准日志和 slog 输出切换到追加写入的进程日志文件。
func setupProcessLog(path string) (func() error, error) {
	if path == "" {
		return func() error { return nil }, nil
	}
	directory := filepath.Dir(path)
	if directory != "." {
		if err := os.MkdirAll(directory, 0o755); err != nil {
			return nil, fmt.Errorf("create log directory: %w", err)
		}
	}
	file, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		return nil, fmt.Errorf("open process log: %w", err)
	}
	log.SetOutput(file)
	log.SetFlags(log.LstdFlags | log.Lmicroseconds | log.Lshortfile)
	slog.SetDefault(slog.New(slog.NewTextHandler(file, &slog.HandlerOptions{
		AddSource: true,
		Level:     slog.LevelInfo,
	})))
	return file.Close, nil
}
