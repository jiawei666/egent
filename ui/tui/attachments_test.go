package tui

import (
	"testing"

	"github.com/jiawei666/egent/domain"
)

// TestExtractImageReferencesMapsInlineLabels 验证正文中的多个图片引用按顺序映射。
func TestExtractImageReferencesMapsInlineLabels(t *testing.T) {
	images := []domain.ImagePart{
		{URL: "data:image/png;base64,Zmlyc3Q="},
		{URL: "data:image/png;base64,c2Vjb25k"},
	}
	text, selected := extractImageReferences(
		"compare [图片2] with [图片1]",
		images,
	)
	if text != "compare  with " {
		t.Fatalf("text = %q", text)
	}
	if len(selected) != 2 ||
		selected[0].URL != images[1].URL ||
		selected[1].URL != images[0].URL {
		t.Fatalf("selected images = %#v", selected)
	}
}

// TestImageAttachmentLineUsesChineseLabels 验证历史占位标签使用中文序号。
func TestImageAttachmentLineUsesChineseLabels(t *testing.T) {
	if got := imageAttachmentLine(2); got != "[image 1][image 2]" {
		t.Fatalf("imageAttachmentLine(2) = %q", got)
	}
	if got := documentAttachmentLine(2); got != "[document 1][document 2]" {
		t.Fatalf("documentAttachmentLine(2) = %q", got)
	}
}

// TestImageAttachmentLineKeepsLabelsContiguous 验证多张图片连续显示且不插入空格。
func TestImageAttachmentLineKeepsLabelsContiguous(t *testing.T) {
	if got := imageAttachmentLine(3); got != "[image 1][image 2][image 3]" {
		t.Fatalf("imageAttachmentLine(3) = %q", got)
	}
}

// TestExtractImageReferencesKeepsUnknownLabels 验证不存在的图片引用保持原样，
// 也不会附加任何图片。
func TestExtractImageReferencesKeepsUnknownLabels(t *testing.T) {
	images := []domain.ImagePart{
		{URL: "data:image/png;base64,b25seQ=="},
	}
	text, selected := extractImageReferences("解释 [图片2] 的写法", images)
	if text != "解释 [图片2] 的写法" {
		t.Fatalf("text = %q", text)
	}
	if len(selected) != 0 {
		t.Fatalf("selected images = %#v, want none", selected)
	}
}

// TestExtractImageReferencesRemovesDeletedAttachment 验证删除图片引用后，
// 其余引用仍按原序号映射到对应图片。
func TestExtractImageReferencesRemovesDeletedAttachment(t *testing.T) {
	images := []domain.ImagePart{
		{URL: "data:image/png;base64,Zmlyc3Q="},
		{URL: "data:image/png;base64,c2Vjb25k"},
	}
	text, selected := extractImageReferences("只看第二张 [图片2]", images)
	if text != "只看第二张 " {
		t.Fatalf("text = %q", text)
	}
	if len(selected) != 1 || selected[0].URL != images[1].URL {
		t.Fatalf("selected images = %#v", selected)
	}
}
