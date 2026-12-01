package tui

import (
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/jiawei666/egent/domain"
	"github.com/jiawei666/egent/pkg/imageproc"
)

// imagePathsFromText 识别整段粘贴内容是否为受支持图片的本地路径。
func imagePathsFromText(text string) []string {
	text = strings.TrimSpace(text)
	if text == "" {
		return nil
	}
	lines := strings.Split(text, "\n")
	paths := make([]string, 0, len(lines))
	for _, line := range lines {
		path := strings.TrimSpace(strings.TrimSuffix(line, "\r"))
		if path == "" {
			continue
		}
		path, ok := normalizeImagePath(path)
		if !ok || !isSupportedImageFile(path) {
			return nil
		}
		paths = append(paths, path)
	}
	if len(paths) == 0 {
		return nil
	}
	return paths
}

// normalizeImagePath 去掉粘贴路径的引号并转换 file URL。
func normalizeImagePath(value string) (string, bool) {
	value = strings.TrimSpace(value)
	if len(value) >= 2 {
		first := value[0]
		last := value[len(value)-1]
		if (first == '"' && last == '"') || (first == '\'' && last == '\'') {
			value = value[1 : len(value)-1]
		}
	}
	if strings.HasPrefix(strings.ToLower(value), "file://") {
		parsed, err := url.Parse(value)
		if err != nil {
			return "", false
		}
		decoded, err := url.PathUnescape(parsed.Path)
		if err != nil {
			return "", false
		}
		value = decoded
	}
	if strings.HasPrefix(value, "~/") {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", false
		}
		value = filepath.Join(home, value[2:])
	}
	if value == "" {
		return "", false
	}
	return value, true
}

// isSupportedImageFile 根据文件头判断路径是否为受支持图片。
func isSupportedImageFile(path string) bool {
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() {
		return false
	}
	file, err := os.Open(path)
	if err != nil {
		return false
	}
	defer file.Close()

	header := make([]byte, 512)
	count, err := io.ReadFull(file, header)
	if err != nil && count == 0 {
		return false
	}
	switch http.DetectContentType(header[:count]) {
	case "image/png", "image/jpeg", "image/gif", "image/webp":
		return true
	default:
		return false
	}
}

// loadImagePaths 读取并预处理一组本地图片。
func loadImagePaths(paths []string) ([]domain.ImagePart, error) {
	images := make([]domain.ImagePart, 0, len(paths))
	for _, path := range paths {
		image, err := loadImagePath(path)
		if err != nil {
			return nil, err
		}
		images = append(images, image)
	}
	return images, nil
}

// loadImagePath 读取并预处理单张本地图片。
func loadImagePath(path string) (domain.ImagePart, error) {
	file, err := os.Open(path)
	if err != nil {
		return domain.ImagePart{}, err
	}
	defer file.Close()

	info, err := file.Stat()
	if err != nil {
		return domain.ImagePart{}, err
	}
	if info.Size() > imageproc.MaxInputBytes {
		return domain.ImagePart{}, fmt.Errorf(
			"image is too large: %d bytes, max %d bytes",
			info.Size(),
			imageproc.MaxInputBytes,
		)
	}
	data, err := io.ReadAll(io.LimitReader(file, imageproc.MaxInputBytes+1))
	if err != nil {
		return domain.ImagePart{}, err
	}
	prepared, err := imageproc.Prepare(data, "")
	if err != nil {
		return domain.ImagePart{}, err
	}
	return domain.ImagePart{
		URL:     prepared.DataURL,
		AltText: filepath.Base(path),
	}, nil
}

// pasteImagePathsCommand 异步读取粘贴进来的图片路径。
func (m *model) pasteImagePathsCommand(paths []string) tea.Cmd {
	ctx := m.ctx
	generation := m.imageGeneration
	return func() tea.Msg {
		if err := ctx.Err(); err != nil {
			return imagePastedMessage{
				generation: generation,
				taskCount:  len(paths),
				err:        err,
			}
		}
		images, err := loadImagePaths(paths)
		return imagePastedMessage{
			generation: generation,
			images:     images,
			taskCount:  len(paths),
			err:        err,
		}
	}
}
