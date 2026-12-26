package tui

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"

	egentv2 "github.com/jiawei666/egent/proto/egent/v2"
)

// imageReferencePattern 匹配正文中的图片引用标签。
//
// 同时接受旧的中文标签，保证升级前持久化的草稿仍能解析回图片。
var imageReferencePattern = regexp.MustCompile(`\[(?:image |图片)([1-9][0-9]*)\]`)

// imageReference 返回指定序号的图片引用标签。
func imageReference(number int) string {
	return fmt.Sprintf("[image %d]", number)
}

// imageAttachmentLine 返回稳定的图片占位标签。
func imageAttachmentLine(count int) string {
	if count <= 0 {
		return ""
	}
	labels := make([]string, 0, count)
	for index := 0; index < count; index++ {
		labels = append(labels, imageReference(index+1))
	}
	return strings.Join(labels, "")
}

// documentAttachmentLine 返回稳定的文档占位标签。
func documentAttachmentLine(count int) string {
	if count <= 0 {
		return ""
	}
	labels := make([]string, 0, count)
	for index := 0; index < count; index++ {
		labels = append(labels, fmt.Sprintf("[document %d]", index+1))
	}
	return strings.Join(labels, "")
}

// userInputDisplay 把文本、图片和文档数量转换为历史用户输入展示。
func userInputDisplay(text string, imageCount int, documentCount int) string {
	labels := imageAttachmentLine(imageCount) + documentAttachmentLine(documentCount)
	switch {
	case text == "":
		return labels
	case labels == "":
		return text
	default:
		return text + "\n" + labels
	}
}

// extractImageReferences 从正文中提取有效图片引用，并移除对应标签。
func extractImageReferences(
	text string,
	images []*egentv2.Attachment,
) (string, []*egentv2.Attachment) {
	matches := imageReferencePattern.FindAllStringSubmatchIndex(text, -1)
	if len(matches) == 0 {
		return text, nil
	}

	selected := make([]*egentv2.Attachment, 0, len(matches))
	seen := make(map[int]bool, len(matches))
	var cleaned strings.Builder
	cursor := 0
	for _, match := range matches {
		number, err := strconv.Atoi(text[match[2]:match[3]])
		if err != nil || number < 1 || number > len(images) {
			continue
		}
		cleaned.WriteString(text[cursor:match[0]])
		cursor = match[1]
		if seen[number] {
			continue
		}
		seen[number] = true
		selected = append(selected, images[number-1])
	}
	cleaned.WriteString(text[cursor:])
	return cleaned.String(), selected
}

// insertImageReference 在输入光标处插入新的图片引用。
func (m *model) insertImageReference(image *egentv2.Attachment) {
	m.pendingImages = append(m.pendingImages, image)
	m.composer.InsertString(imageReference(len(m.pendingImages)))
	m.resetInputHistoryNavigation()
	m.syncSlashMenu()
}

// composerAttachmentLines 渲染输入卡片顶部的待发送图片标签。
func (m *model) composerAttachmentLines() []string {
	if m.imageTasks == 0 {
		return nil
	}
	return []string{m.theme.faint.Render(
		fmt.Sprintf("processing %d images…", m.imageTasks),
	)}
}

// composerAttachmentRows 返回输入框附件占用的显示行数。
func (m *model) composerAttachmentRows() int {
	if m.imageTasks == 0 {
		return 0
	}
	return 1
}
