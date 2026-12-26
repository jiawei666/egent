package tools

import (
	"bufio"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"github.com/jiawei666/egent/application/tool"
	agenttool "github.com/jiawei666/egent/domain/agent/tool"
	convmessage "github.com/jiawei666/egent/domain/conversation/message"
	"github.com/jiawei666/egent/pkg/imageproc"
)

const (
	// maxReadDocumentBytes 是单个 PDF 允许进入模型上下文的原始字节上限。
	maxReadDocumentBytes = 10 << 20
)

// readFileKind 是 read 工具识别出的文件内容类型。
type readFileKind uint8

const (
	// readFileText 表示按行读取的 UTF-8 文本。
	readFileText readFileKind = iota
	// readFileImage 表示需要预处理后作为图片分段返回的图片。
	readFileImage
	// readFilePDF 表示需要编码后作为文档分段返回的 PDF。
	readFilePDF
)

// readTool 读取文本文件、图片或 PDF。
type readTool struct {
	// baseTool 提供工作区根目录路径解析。
	baseTool
}

// readInput 是 read 工具的参数。
type readInput struct {
	// Path 是要读取的文件路径。
	Path string `json:"path"`
	// Offset 是开始读取的行号，从 1 开始。
	Offset int `json:"offset"`
	// Limit 是最多读取的行数。
	Limit int `json:"limit"`
}

// Definition 返回 read 工具的描述和参数 schema。
func (t *readTool) Definition() agenttool.ToolDefinition {
	return agenttool.ToolDefinition{
		Name: "read",
		Description: "Read a UTF-8 text file, image, or PDF. Text output is limited to " +
			"2000 lines or 50KB, and offset and limit apply only to text. Images are " +
			"downscaled to model-friendly dimensions before being attached to the tool " +
			"result. PDF files up to 10MB are attached as document content.",
		InputSchema: objectSchema(map[string]any{
			"path":   stringProperty("Path to the file to read, relative to the working directory or absolute."),
			"offset": integerProperty("One-based line number for text files. Defaults to 1.", 1),
			"limit":  integerProperty("Maximum number of lines for text files.", 1),
		}, "path"),
	}
}

// Execute 按内容类型读取文件，并返回文本、图片或文档工具结果。
func (t *readTool) Execute(
	ctx context.Context,
	execution tool.ToolExecutionContext,
	arguments json.RawMessage,
) agenttool.ToolResult {
	var input readInput
	if err := decodeArguments(arguments, &input); err != nil {
		return errorResult(err)
	}
	if strings.TrimSpace(input.Path) == "" {
		return errorf("path is required")
	}
	path := input.Path

	file, err := os.Open(t.path(execution, path))
	if err != nil {
		return errorResult(err)
	}
	defer file.Close()

	info, err := file.Stat()
	if err != nil {
		return errorResult(err)
	}
	if info.IsDir() {
		return errorf("%s is a directory", path)
	}
	kind, mediaType, err := detectReadFile(file)
	if err != nil {
		return errorResult(err)
	}
	if kind != readFileText && (input.Offset != 0 || input.Limit != 0) {
		return errorf("offset and limit only apply to text files")
	}
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		return errorResult(err)
	}

	switch kind {
	case readFileImage:
		return t.readImage(ctx, file, path, mediaType)
	case readFilePDF:
		return t.readPDF(ctx, file, path, info.Size())
	default:
		return readText(ctx, file, input)
	}
}

// detectReadFile 根据文件头识别文本、图片和 PDF。
func detectReadFile(file *os.File) (readFileKind, string, error) {
	header := make([]byte, 512)
	count, err := io.ReadFull(file, header)
	if err != nil && !errors.Is(err, io.EOF) && !errors.Is(err, io.ErrUnexpectedEOF) {
		return 0, "", fmt.Errorf("read file header: %w", err)
	}
	header = header[:count]

	if bytes.HasPrefix(header, []byte("%PDF-")) {
		return readFilePDF, "application/pdf", nil
	}
	mediaType := http.DetectContentType(header)
	if strings.HasPrefix(mediaType, "image/") {
		return readFileImage, mediaType, nil
	}
	if bytes.IndexByte(header, 0) >= 0 || !utf8.Valid(trimIncompleteRune(header)) {
		return 0, "", fmt.Errorf(
			"file is binary; only UTF-8 text, supported images, and PDF are readable",
		)
	}
	return readFileText, mediaType, nil
}

// trimIncompleteRune 去掉尾部不足一个完整字符的字节。
//
// 文件头是固定长度切片，中文这类多字节字符很容易正好被切在第 512 字节中间；
// 直接校验整个切片会把这样的文档误判成二进制。尾部最多只有 3 个字节属于
// 那个被切开的字符，认出来去掉即可，判定仍按严格 UTF-8 做。
func trimIncompleteRune(header []byte) []byte {
	for back := 1; back <= utf8.UTFMax && back <= len(header); back++ {
		start := len(header) - back
		if !utf8.RuneStart(header[start]) {
			continue
		}
		r, size := utf8.DecodeRune(header[start:])
		if r == utf8.RuneError && size <= 1 {
			return header[:start]
		}
		return header
	}
	return header
}

// readText 逐行读取文本范围，并限制总行数与总字节数。
func readText(
	ctx context.Context,
	file *os.File,
	input readInput,
) agenttool.ToolResult {
	if input.Offset == 0 {
		input.Offset = 1
	}
	if input.Offset < 1 {
		return errorf("offset must be at least 1")
	}
	if input.Limit < 0 {
		return errorf("limit must be at least 1")
	}

	reader := bufio.NewReaderSize(file, 64*1024)
	output := strings.Builder{}
	lineNumber := 0
	selectedLines := 0
	selectedBytes := 0
	hasMore := false
	truncatedBy := ""
	maxLines := defaultMaxLines
	if input.Limit > 0 && input.Limit < maxLines {
		maxLines = input.Limit
	}

	for {
		if err := ctx.Err(); err != nil {
			return errorResult(err)
		}
		line, readErr := reader.ReadString('\n')
		if len(line) > 0 {
			lineNumber++
			line = strings.TrimSuffix(line, "\n")

			if lineNumber >= input.Offset {
				if selectedLines >= maxLines {
					hasMore = true
					break
				}
				lineBytes := len(line)
				if selectedLines > 0 {
					lineBytes++
				}
				if selectedBytes+lineBytes > defaultMaxBytes {
					hasMore = true
					truncatedBy = "bytes"
					break
				}
				if selectedLines > 0 {
					output.WriteByte('\n')
					selectedBytes++
				}
				output.WriteString(line)
				selectedBytes += len(line)
				selectedLines++
			}
		}

		if errors.Is(readErr, io.EOF) {
			break
		}
		if readErr != nil {
			return errorResult(readErr)
		}
	}

	if lineNumber < input.Offset && !(lineNumber == 0 && input.Offset == 1) {
		return errorf("offset %d is beyond end of file (%d lines total)", input.Offset, lineNumber)
	}

	content := output.String()
	if hasMore {
		nextOffset := input.Offset + selectedLines
		switch truncatedBy {
		case "bytes":
			content += fmt.Sprintf("\n\n[%s limit reached. Use offset=%d to continue.]", formatSize(defaultMaxBytes), nextOffset)
		default:
			content += fmt.Sprintf("\n\n[More lines are available. Use offset=%d to continue.]", nextOffset)
		}
	}
	return agenttool.ToolResult{Content: content}
}

// readImage 读取并预处理图片，作为图片分段附加到工具结果。
func (t *readTool) readImage(
	ctx context.Context,
	file *os.File,
	path string,
	mediaType string,
) agenttool.ToolResult {
	data, err := readLimitedFile(ctx, file, imageproc.MaxInputBytes)
	if err != nil {
		return errorResult(err)
	}
	prepared, err := imageproc.Prepare(data, mediaType)
	if err != nil {
		return errorResult(err)
	}

	fileName := filepath.Base(path)
	content := fmt.Sprintf("Image %q attached to this tool result.", fileName)
	if prepared.Resized {
		content += fmt.Sprintf(
			" Resized from %d×%d to %d×%d.",
			prepared.OriginalWidth,
			prepared.OriginalHeight,
			prepared.Width,
			prepared.Height,
		)
	}
	return agenttool.ToolResult{
		Content: content,
		ContentParts: []convmessage.ContentPart{
			convmessage.ImagePart{
				URL:     prepared.DataURL,
				AltText: fileName,
			},
		},
	}
}

// readPDF 读取 PDF 并编码为文档分段附加到工具结果。
func (t *readTool) readPDF(
	ctx context.Context,
	file *os.File,
	path string,
	size int64,
) agenttool.ToolResult {
	if size > maxReadDocumentBytes {
		return errorf(
			"PDF is too large: %d bytes, max %d bytes",
			size,
			maxReadDocumentBytes,
		)
	}
	data, err := readLimitedFile(ctx, file, maxReadDocumentBytes)
	if err != nil {
		return errorResult(err)
	}

	fileName := filepath.Base(path)
	return agenttool.ToolResult{
		Content: fmt.Sprintf(
			"PDF %q attached to this tool result (%s).",
			fileName,
			formatSize(len(data)),
		),
		ContentParts: []convmessage.ContentPart{
			convmessage.DocumentPart{
				Base64Data: base64.StdEncoding.EncodeToString(data),
				FileName:   fileName,
				MediaType:  "application/pdf",
			},
		},
	}
}

// readLimitedFile 读取文件，并在超过字节上限时返回错误。
func readLimitedFile(
	ctx context.Context,
	file *os.File,
	limit int,
) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	data, err := io.ReadAll(io.LimitReader(file, int64(limit)+1))
	if err != nil {
		return nil, err
	}
	if len(data) > limit {
		return nil, fmt.Errorf("file is too large: max %d bytes", limit)
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return data, nil
}

// IsConcurrencySafe 报告只读文件可以与其他工具并发。
func (t *readTool) IsConcurrencySafe(_ json.RawMessage) bool {
	return true
}
