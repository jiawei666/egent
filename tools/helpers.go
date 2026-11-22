package tools

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"strings"
	"sync"
	"unicode/utf8"

	"github.com/jiawei666/egent/domain"
)

const (
	defaultMaxLines = 2000
	defaultMaxBytes = 50 * 1024
	grepLineLimit   = 500
)

type baseTool struct {
	root string
}

func (t baseTool) path(value string) string {
	if filepath.IsAbs(value) {
		return filepath.Clean(value)
	}
	return filepath.Join(t.root, filepath.FromSlash(value))
}

func decodeArguments(arguments json.RawMessage, target any) error {
	if len(arguments) == 0 {
		arguments = json.RawMessage("{}")
	}
	if err := json.Unmarshal(arguments, target); err != nil {
		return fmt.Errorf("decode tool arguments: %w", err)
	}
	return nil
}

func errorResult(err error) domain.ToolResult {
	return domain.ToolResult{
		Content: err.Error(),
		IsError: true,
	}
}

func errorf(format string, values ...any) domain.ToolResult {
	return errorResult(fmt.Errorf(format, values...))
}

func truncateHead(content string, maxLines, maxBytes int) (string, bool) {
	totalBytes := len(content)
	lines := splitLinesForCounting(content)
	if len(lines) <= maxLines && totalBytes <= maxBytes {
		return content, false
	}

	selected := make([]string, 0, min(len(lines), maxLines))
	selectedBytes := 0
	for _, line := range lines {
		if len(selected) >= maxLines {
			break
		}
		lineBytes := len(line)
		if len(selected) > 0 {
			lineBytes++
		}
		if selectedBytes+lineBytes > maxBytes {
			break
		}
		selected = append(selected, line)
		selectedBytes += lineBytes
	}
	return strings.Join(selected, "\n"), true
}

func truncateTail(content string, maxLines, maxBytes int) (string, bool) {
	totalBytes := len(content)
	lines := splitLinesForCounting(content)
	if len(lines) <= maxLines && totalBytes <= maxBytes {
		return content, false
	}

	selected := make([]string, 0, min(len(lines), maxLines))
	selectedBytes := 0
	for i := len(lines) - 1; i >= 0 && len(selected) < maxLines; i-- {
		line := lines[i]
		lineBytes := len(line)
		if len(selected) > 0 {
			lineBytes++
		}
		if selectedBytes+lineBytes > maxBytes {
			if len(selected) == 0 {
				selected = append(selected, truncateUTF8Suffix(line, maxBytes))
			}
			break
		}
		selected = append(selected, line)
		selectedBytes += lineBytes
	}

	for left, right := 0, len(selected)-1; left < right; left, right = left+1, right-1 {
		selected[left], selected[right] = selected[right], selected[left]
	}
	return strings.Join(selected, "\n"), true
}

func splitLinesForCounting(content string) []string {
	if content == "" {
		return nil
	}
	lines := strings.Split(content, "\n")
	if strings.HasSuffix(content, "\n") {
		lines = lines[:len(lines)-1]
	}
	return lines
}

func truncateUTF8Suffix(value string, maxBytes int) string {
	if len(value) <= maxBytes {
		return value
	}
	start := len(value) - maxBytes
	for start < len(value) && !utf8.RuneStart(value[start]) {
		start++
	}
	return value[start:]
}

func truncateRunes(value string, limit int) string {
	runes := []rune(value)
	if len(runes) <= limit {
		return value
	}
	return string(runes[:limit])
}

func formatSize(size int) string {
	switch {
	case size < 1024:
		return fmt.Sprintf("%dB", size)
	case size < 1024*1024:
		return fmt.Sprintf("%.1fKB", float64(size)/1024)
	default:
		return fmt.Sprintf("%.1fMB", float64(size)/(1024*1024))
	}
}

func writeFileAtomic(filename string, data []byte, mode os.FileMode) error {
	dir := filepath.Dir(filename)
	temp, err := os.CreateTemp(dir, ".egent-*")
	if err != nil {
		return err
	}
	tempName := temp.Name()
	defer os.Remove(tempName)

	if _, err := temp.Write(data); err != nil {
		temp.Close()
		return err
	}
	if err := temp.Chmod(mode); err != nil {
		temp.Close()
		return err
	}
	if err := temp.Close(); err != nil {
		return err
	}
	return os.Rename(tempName, filename)
}

type tailBuffer struct {
	mu        sync.Mutex
	buffer    bytes.Buffer
	limit     int
	truncated bool
}

func newTailBuffer(limit int) *tailBuffer {
	return &tailBuffer{limit: limit}
}

func (b *tailBuffer) Write(data []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	written := len(data)
	if len(data) >= b.limit {
		b.buffer.Reset()
		b.buffer.Write(data[len(data)-b.limit:])
		b.truncated = true
		return written, nil
	}

	b.buffer.Write(data)
	if b.buffer.Len() <= b.limit {
		return written, nil
	}

	buffer := b.buffer.Bytes()
	remaining := append([]byte(nil), buffer[b.buffer.Len()-b.limit:]...)
	b.buffer.Reset()
	b.buffer.Write(remaining)
	b.truncated = true
	return written, nil
}

func (b *tailBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buffer.String()
}

func (b *tailBuffer) Truncated() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.truncated
}

func matchGlob(pattern, name string) bool {
	pattern = strings.TrimPrefix(filepath.ToSlash(pattern), "./")
	name = filepath.ToSlash(name)
	patternParts := strings.Split(pattern, "/")
	nameParts := strings.Split(name, "/")

	var match func(int, int) bool
	match = func(patternIndex, nameIndex int) bool {
		if patternIndex == len(patternParts) {
			return nameIndex == len(nameParts)
		}
		if patternParts[patternIndex] == "**" {
			if match(patternIndex+1, nameIndex) {
				return true
			}
			return nameIndex < len(nameParts) && match(patternIndex, nameIndex+1)
		}
		if nameIndex >= len(nameParts) {
			return false
		}
		ok, err := path.Match(patternParts[patternIndex], nameParts[nameIndex])
		if err != nil || !ok {
			return false
		}
		return match(patternIndex+1, nameIndex+1)
	}
	return match(0, 0)
}

func matchPathGlob(pattern, relativePath string) bool {
	pattern = strings.TrimPrefix(filepath.ToSlash(pattern), "./")
	relativePath = strings.TrimPrefix(filepath.ToSlash(relativePath), "./")
	if !strings.Contains(pattern, "/") {
		return matchGlob(pattern, path.Base(relativePath))
	}
	return matchGlob(pattern, relativePath)
}

func readMaybeBinary(filename string) (string, error) {
	file, err := os.Open(filename)
	if err != nil {
		return "", err
	}
	defer file.Close()

	probe := make([]byte, 8192)
	count, err := file.Read(probe)
	if err != nil && !errors.Is(err, io.EOF) {
		return "", err
	}
	if bytes.IndexByte(probe[:count], 0) >= 0 {
		return "", errBinaryFile
	}
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		return "", err
	}

	content, err := io.ReadAll(file)
	if err != nil {
		return "", err
	}
	return string(content), nil
}

var errBinaryFile = errors.New("binary file")
