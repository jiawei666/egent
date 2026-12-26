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

	"github.com/jiawei666/egent/application/tool"
	agenttool "github.com/jiawei666/egent/domain/agent/tool"
	apperrors "github.com/jiawei666/egent/pkg/errors"
)

const (
	// defaultMaxLines 是文件读取的默认最大行数。
	defaultMaxLines = 2000
	// defaultMaxBytes 是文件读取和命令输出的默认最大字节数。
	defaultMaxBytes = 50 * 1024
	// grepLineLimit 是单行 grep 结果保留的最大字符数。
	grepLineLimit = 500
)

// baseTool 保存文件工具共享的默认工作区根目录。
type baseTool struct {
	// root 是工具注册时的绝对工作目录，会话没有记录目录时使用它。
	root string
}

// rootFor 返回本次工具调用使用的工作目录。
//
// 会话可以记录自己的工作目录（例如在侧栏的其他项目下新建会话），此时工具
// 在该目录里解析相对路径；目录缺失或不是绝对路径时回退注册时的根目录，
// 避免相对路径被拼到意外位置。
func (t baseTool) rootFor(execution tool.ToolExecutionContext) string {
	if execution.WorkingDirectory == "" ||
		!filepath.IsAbs(execution.WorkingDirectory) {
		return t.root
	}
	return filepath.Clean(execution.WorkingDirectory)
}

// path 把相对路径解析到本次调用的工作目录，并清理最终路径。
func (t baseTool) path(execution tool.ToolExecutionContext, value string) string {
	if filepath.IsAbs(value) {
		return filepath.Clean(value)
	}
	return filepath.Join(t.rootFor(execution), filepath.FromSlash(value))
}

// decodeArguments 解码工具参数；空参数按空对象处理。
func decodeArguments(arguments json.RawMessage, target any) error {
	if len(arguments) == 0 {
		arguments = json.RawMessage("{}")
	}
	if err := json.Unmarshal(arguments, target); err != nil {
		return fmt.Errorf("decode tool arguments: %w", err)
	}
	return nil
}

// errorResult 把错误转换为标记失败的领域工具结果。
func errorResult(err error) agenttool.ToolResult {
	return agenttool.ToolResult{
		Content: err.Error(),
		IsError: true,
	}
}

// errorf 格式化错误并转换为标记失败的领域工具结果。
func errorf(format string, values ...any) agenttool.ToolResult {
	return errorResult(fmt.Errorf(format, values...))
}

// truncateHead 按行数和字节数限制保留文本头部，并报告是否截断。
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

// truncateTail 按行数和字节数限制保留文本尾部，并报告是否截断。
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

// splitLinesForCounting 按换行拆分文本，并避免把末尾换行算作空行。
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

// truncateUTF8Suffix 从完整 UTF-8 字符边界开始截取不超过字节上限的后缀。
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

// truncateRunes 按 Unicode 字符数截断文本。
func truncateRunes(value string, limit int) string {
	runes := []rune(value)
	if len(runes) <= limit {
		return value
	}
	return string(runes[:limit])
}

// formatSize 把字节数格式化为 B、KB 或 MB。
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

// writeFileAtomic 通过同目录临时文件和重命名原子替换目标文件。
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

// tailBuffer 是并发安全、只保留末尾指定字节数的输出缓冲器。
type tailBuffer struct {
	// mu 保护缓冲内容和截断标记。
	mu sync.Mutex
	// buffer 保存当前保留的输出尾部。
	buffer bytes.Buffer
	// limit 是允许保留的最大字节数。
	limit int
	// truncated 表示是否已经丢弃过更早的输出。
	truncated bool
}

// newTailBuffer 创建指定字节上限的尾部缓冲器。
func newTailBuffer(limit int) *tailBuffer {
	return &tailBuffer{limit: limit}
}

// Write 追加输出，并在超限时只保留最后 limit 个字节。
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

// String 返回当前保留的输出内容。
func (b *tailBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buffer.String()
}

// Truncated 报告缓冲器是否丢弃过输出。
func (b *tailBuffer) Truncated() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.truncated
}

// matchGlob 匹配支持 ** 递归段的斜杠分隔 glob。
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

// matchPathGlob 匹配文件路径；不含斜杠的模式只匹配路径的最后一段。
func matchPathGlob(pattern, relativePath string) bool {
	pattern = strings.TrimPrefix(filepath.ToSlash(pattern), "./")
	relativePath = strings.TrimPrefix(filepath.ToSlash(relativePath), "./")
	if !strings.Contains(pattern, "/") {
		return matchGlob(pattern, path.Base(relativePath))
	}
	return matchGlob(pattern, relativePath)
}

// readMaybeBinary 读取文本文件；探测到 NUL 字节时返回二进制文件错误。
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
		return "", apperrors.ErrToolsBinaryFile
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
