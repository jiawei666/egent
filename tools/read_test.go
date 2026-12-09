package tools

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jiawei666/egent/domain"
)

// TestReadToolReadsTextRange 验证文本文件继续支持行范围和分页提示。
func TestReadToolReadsTextRange(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "notes.txt")
	if err := os.WriteFile(path, []byte("one\ntwo\nthree\n"), 0o644); err != nil {
		t.Fatalf("write text: %v", err)
	}

	tool := &readTool{baseTool: baseTool{root: root}}
	result := tool.Execute(
		context.Background(),
		domain.ToolExecutionContext{},
		json.RawMessage(`{"path":"notes.txt","offset":2,"limit":1}`),
	)
	if result.IsError {
		t.Fatalf("Execute() error = %q", result.Content)
	}
	if result.Content != "two\n\n[More lines are available. Use offset=3 to continue.]" {
		t.Fatalf("content = %q", result.Content)
	}
	if len(result.ContentParts) != 0 {
		t.Fatalf("content parts = %d, want 0", len(result.ContentParts))
	}
}

// TestReadToolReadsEmptyTextFile 验证空文件保持原有文本读取行为。
func TestReadToolReadsEmptyTextFile(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "empty.txt"), nil, 0o644); err != nil {
		t.Fatalf("write empty file: %v", err)
	}

	tool := &readTool{baseTool: baseTool{root: root}}
	result := tool.Execute(
		context.Background(),
		domain.ToolExecutionContext{},
		json.RawMessage(`{"path":"empty.txt"}`),
	)
	if result.IsError || result.Content != "" {
		t.Fatalf("Execute() = %+v, want empty text result", result)
	}
}

// TestReadToolReturnsImagePart 验证图片文件被转换为工具结果里的图片分段。
func TestReadToolReturnsImagePart(t *testing.T) {
	root := t.TempDir()
	data, err := base64.StdEncoding.DecodeString(
		"iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mNk+A8AAQUBAScY42YAAAAASUVORK5CYII=",
	)
	if err != nil {
		t.Fatalf("decode png: %v", err)
	}
	if err := os.WriteFile(filepath.Join(root, "screenshot.png"), data, 0o644); err != nil {
		t.Fatalf("write image: %v", err)
	}

	tool := &readTool{baseTool: baseTool{root: root}}
	result := tool.Execute(
		context.Background(),
		domain.ToolExecutionContext{},
		json.RawMessage(`{"path":"screenshot.png"}`),
	)
	if result.IsError {
		t.Fatalf("Execute() error = %q", result.Content)
	}
	if len(result.ContentParts) != 1 {
		t.Fatalf("content parts = %d, want 1", len(result.ContentParts))
	}
	image, ok := result.ContentParts[0].(domain.ImagePart)
	if !ok ||
		!strings.HasPrefix(image.URL, "data:image/png;base64,") ||
		image.AltText != "screenshot.png" {
		t.Fatalf("image part = %#v", result.ContentParts[0])
	}
}

// TestReadToolReturnsPDFDocumentPart 验证 PDF 文件以裸 base64 文档分段返回。
func TestReadToolReturnsPDFDocumentPart(t *testing.T) {
	root := t.TempDir()
	data := []byte("%PDF-1.4\n1 0 obj\n<<>>\nendobj\n%%EOF\n")
	if err := os.WriteFile(filepath.Join(root, "report.pdf"), data, 0o644); err != nil {
		t.Fatalf("write pdf: %v", err)
	}

	tool := &readTool{baseTool: baseTool{root: root}}
	result := tool.Execute(
		context.Background(),
		domain.ToolExecutionContext{},
		json.RawMessage(`{"path":"report.pdf"}`),
	)
	if result.IsError {
		t.Fatalf("Execute() error = %q", result.Content)
	}
	if len(result.ContentParts) != 1 {
		t.Fatalf("content parts = %d, want 1", len(result.ContentParts))
	}
	document, ok := result.ContentParts[0].(domain.DocumentPart)
	if !ok ||
		document.Base64Data != base64.StdEncoding.EncodeToString(data) ||
		document.FileName != "report.pdf" ||
		document.MediaType != "application/pdf" {
		t.Fatalf("document part = %#v", result.ContentParts[0])
	}
}

// TestReadToolRejectsRangeOnBinaryContent 验证 offset 和 limit 只用于文本文件。
func TestReadToolRejectsRangeOnBinaryContent(t *testing.T) {
	root := t.TempDir()
	data := []byte("%PDF-1.4\n%%EOF\n")
	if err := os.WriteFile(filepath.Join(root, "report.pdf"), data, 0o644); err != nil {
		t.Fatalf("write pdf: %v", err)
	}

	tool := &readTool{baseTool: baseTool{root: root}}
	result := tool.Execute(
		context.Background(),
		domain.ToolExecutionContext{},
		json.RawMessage(`{"path":"report.pdf","offset":1}`),
	)
	if !result.IsError || !strings.Contains(result.Content, "only apply to text") {
		t.Fatalf("Execute() = %+v, want range error", result)
	}
}

// TestReadToolRejectsUnsupportedBinary 验证未知二进制文件不会被当作文本读取。
func TestReadToolRejectsUnsupportedBinary(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(
		filepath.Join(root, "archive.bin"),
		[]byte{0x00, 0x01, 0x02, 0x03},
		0o644,
	); err != nil {
		t.Fatalf("write binary: %v", err)
	}

	tool := &readTool{baseTool: baseTool{root: root}}
	result := tool.Execute(
		context.Background(),
		domain.ToolExecutionContext{},
		json.RawMessage(`{"path":"archive.bin"}`),
	)
	if !result.IsError || !strings.Contains(result.Content, "file is binary") {
		t.Fatalf("Execute() = %+v, want binary error", result)
	}
}

// TestReadToolAcceptsUTF8CutMidRune 验证文件头切片切在多字节字符中间时仍按文本读取。
//
// 512 字节的嗅探窗口对中文文档是常态：单个汉字 3 字节，很容易正好被切开。
// 截断在字符中间不代表文件是二进制。
func TestReadToolAcceptsUTF8CutMidRune(t *testing.T) {
	root := t.TempDir()
	// 511 个 ASCII 之后接中文：第 512 字节落在「中」的中间。
	content := strings.Repeat("a", 511) + strings.Repeat("中文测试\n", 40)
	if err := os.WriteFile(filepath.Join(root, "notes.md"), []byte(content), 0o644); err != nil {
		t.Fatalf("write text: %v", err)
	}

	tool := &readTool{baseTool: baseTool{root: root}}
	result := tool.Execute(
		context.Background(),
		domain.ToolExecutionContext{},
		json.RawMessage(`{"path":"notes.md","limit":1}`),
	)
	if result.IsError {
		t.Fatalf("read(notes.md) = %q, want text", result.Content)
	}
	if !strings.Contains(result.Content, "中") {
		t.Fatalf("read(notes.md) = %q, want the Chinese content", result.Content)
	}
}
