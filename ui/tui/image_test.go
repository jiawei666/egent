package tui

import (
	"context"
	"encoding/base64"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
	"github.com/jiawei666/egent/domain"
)

// TestClipboardImagePasteShowsComposerAttachment 验证剪贴板图片处理后显示占位标签。
func TestClipboardImagePasteShowsComposerAttachment(t *testing.T) {
	current := testModel(t)
	current.client = &slashTestClient{}
	current.readClipboardImage = func(context.Context) (clipboardImage, error) {
		return clipboardImage{
			Data:      testClipboardPNG(t),
			MediaType: "image/png",
			FileName:  "clipboard.png",
		}, nil
	}

	command, handled := current.handleKey(tea.KeyMsg{Type: tea.KeyCtrlV})
	if !handled || command == nil {
		t.Fatal("ctrl+v was not handled")
	}
	message := command()
	current.Update(message)

	if len(current.pendingImages) != 1 {
		t.Fatalf("pending images = %d, want 1", len(current.pendingImages))
	}
	if !strings.HasPrefix(
		current.pendingImages[0].URL,
		"data:image/png;base64,",
	) || current.pendingImages[0].AltText != "clipboard.png" {
		t.Fatalf("pending image = %+v", current.pendingImages[0])
	}
	if current.imageTasks != 0 {
		t.Fatalf("image tasks = %d, want 0", current.imageTasks)
	}
	if value := current.composer.Value(); value != "[image 1]" {
		t.Fatalf("composer value = %q, want image reference", value)
	}
	view := ansi.Strip(current.composerFrame())
	if !strings.Contains(view, "[image 1]") {
		t.Fatalf("composer frame = %q, want image label", view)
	}
}

// TestClipboardPathPasteConvertsToImageReference 验证终端粘贴图片路径时不会留下路径文本。
func TestClipboardPathPasteConvertsToImageReference(t *testing.T) {
	current := testModel(t)
	path := filepath.Join(t.TempDir(), "pasted.png")
	if err := os.WriteFile(path, testClipboardPNG(t), 0o644); err != nil {
		t.Fatalf("write image: %v", err)
	}

	command, handled := current.handleKey(tea.KeyMsg{
		Type:  tea.KeyRunes,
		Runes: []rune(path),
		Paste: true,
	})
	if !handled || command == nil {
		t.Fatal("image path paste was not handled")
	}
	if current.imageTasks != 1 {
		t.Fatalf("image tasks = %d, want 1", current.imageTasks)
	}
	current.Update(command())

	if value := current.composer.Value(); value != "[image 1]" {
		t.Fatalf("composer value = %q, want image reference", value)
	}
	if len(current.pendingImages) != 1 {
		t.Fatalf("pending images = %d, want 1", len(current.pendingImages))
	}
}

// TestClipboardPathPasteWithoutPasteFlagConvertsToImageReference 验证终端把路径
// 作为普通 rune 事件送入时，也会转换为图片引用。
func TestClipboardPathPasteWithoutPasteFlagConvertsToImageReference(t *testing.T) {
	current := testModel(t)
	path := filepath.Join(t.TempDir(), "pasted.png")
	if err := os.WriteFile(path, testClipboardPNG(t), 0o644); err != nil {
		t.Fatalf("write image: %v", err)
	}

	command, handled := current.handleKey(tea.KeyMsg{
		Type:  tea.KeyRunes,
		Runes: []rune(path),
	})
	if !handled || command == nil {
		t.Fatal("image path rune input was not handled")
	}
	current.Update(command())

	if value := current.composer.Value(); value != "[image 1]" {
		t.Fatalf("composer value = %q, want image reference", value)
	}
}

// TestClipboardMultiplePathPasteCreatesSequentialReferences 验证一次粘贴多张
// 图片路径时连续生成中文引用。
func TestClipboardMultiplePathPasteCreatesSequentialReferences(t *testing.T) {
	current := testModel(t)
	directory := t.TempDir()
	first := filepath.Join(directory, "first.png")
	second := filepath.Join(directory, "second.png")
	for _, path := range []string{first, second} {
		if err := os.WriteFile(path, testClipboardPNG(t), 0o644); err != nil {
			t.Fatalf("write image %s: %v", path, err)
		}
	}

	command, handled := current.handleKey(tea.KeyMsg{
		Type: tea.KeyRunes,
		Runes: []rune(
			first + "\n" + second,
		),
	})
	if !handled || command == nil {
		t.Fatal("multiple image paths were not handled")
	}
	if current.imageTasks != 2 {
		t.Fatalf("image tasks = %d, want 2", current.imageTasks)
	}
	current.Update(command())

	if value := current.composer.Value(); value != "[image 1][image 2]" {
		t.Fatalf("composer value = %q, want sequential references", value)
	}
	if len(current.pendingImages) != 2 {
		t.Fatalf("pending images = %d, want 2", len(current.pendingImages))
	}
	if current.imageTasks != 0 {
		t.Fatalf("image tasks = %d, want 0", current.imageTasks)
	}
}

// TestPlainRuneInputIsNotTreatedAsImagePath 验证不存在的图片路径仍按普通文本输入。
func TestPlainRuneInputIsNotTreatedAsImagePath(t *testing.T) {
	current := testModel(t)
	updated, _ := current.Update(tea.KeyMsg{
		Type:  tea.KeyRunes,
		Runes: []rune("missing-image.png"),
	})
	current = updated.(*model)
	if value := current.composer.Value(); value != "missing-image.png" {
		t.Fatalf("composer value = %q, want plain text", value)
	}
	if len(current.pendingImages) != 0 || current.imageTasks != 0 {
		t.Fatalf(
			"pending images = %d, image tasks = %d; want no image work",
			len(current.pendingImages),
			current.imageTasks,
		)
	}
}

// TestClipboardPasteFallsBackToText 验证剪贴板没有图片时仍然插入文本。
func TestClipboardPasteFallsBackToText(t *testing.T) {
	current := testModel(t)
	current.readClipboardImage = func(context.Context) (clipboardImage, error) {
		return clipboardImage{}, errClipboardImageUnavailable
	}
	current.readClipboardText = func() (string, error) {
		return "clipboard text", nil
	}

	command, handled := current.handleKey(tea.KeyMsg{Type: tea.KeyCtrlV})
	if !handled || command == nil {
		t.Fatal("ctrl+v was not handled")
	}
	current.Update(command())

	if value := current.composer.Value(); value != "clipboard text" {
		t.Fatalf("composer value = %q, want clipboard text", value)
	}
	if current.imageTasks != 0 {
		t.Fatalf("image tasks = %d, want 0", current.imageTasks)
	}
}

// TestSubmitWaitsForClipboardImage 验证图片处理完成前不会发送缺少图片的消息。
func TestSubmitWaitsForClipboardImage(t *testing.T) {
	current := testModel(t)
	client := &slashTestClient{}
	current.client = client
	current.sessionReady = true
	current.imageTasks = 1
	current.composer.SetValue("inspect")

	if command := current.submit(); command != nil {
		t.Fatal("submit() returned a command while image processing was pending")
	}
	if len(client.startedTurns) != 0 {
		t.Fatalf("started turns = %d, want 0", len(client.startedTurns))
	}
	if !strings.Contains(plainTranscript(current), textImageProcessing) {
		t.Fatalf(
			"transcript = %q, want pending processing notice",
			plainTranscript(current),
		)
	}
}

// TestSubmitSendsPendingImageParts 验证图片和文本进入同一条用户消息。
func TestSubmitSendsPendingImageParts(t *testing.T) {
	current := testModel(t)
	client := &slashTestClient{}
	current.client = client
	current.sessionReady = true
	current.pendingImages = []domain.ImagePart{
		{
			URL:     "data:image/png;base64,aW1hZ2U=",
			AltText: "clipboard.png",
		},
	}
	current.composer.SetValue("what is in this image? [图片1]")

	command := current.submit()
	if command == nil {
		t.Fatal("submit() returned nil")
	}
	message := command()
	if batch, ok := message.(tea.BatchMsg); ok {
		for _, item := range batch {
			if item != nil {
				item()
			}
		}
	}

	if len(client.startedTurns) != 1 {
		t.Fatalf("started turns = %d, want 1", len(client.startedTurns))
	}
	messages := client.startedTurns[0].Input.Messages
	if len(messages) != 1 {
		t.Fatalf("input messages = %d, want 1", len(messages))
	}
	parts := messages[0].Parts
	if len(parts) != 2 {
		t.Fatalf("input parts = %d, want 2", len(parts))
	}
	if text, ok := parts[0].(domain.TextPart); !ok ||
		text.Text != "what is in this image?" {
		t.Fatalf("text part = %#v", parts[0])
	}
	image, ok := parts[1].(domain.ImagePart)
	if !ok || image.URL != "data:image/png;base64,aW1hZ2U=" {
		t.Fatalf("image part = %#v", parts[1])
	}
	if len(current.pendingImages) != 0 {
		t.Fatalf("pending images after submit = %d", len(current.pendingImages))
	}
}

// TestSubmitSendsOnlyReferencedPendingImages 验证删除一个引用后只发送仍被正文
// 引用的图片。
func TestSubmitSendsOnlyReferencedPendingImages(t *testing.T) {
	current := testModel(t)
	client := &slashTestClient{}
	current.client = client
	current.sessionReady = true
	current.pendingImages = []domain.ImagePart{
		{
			URL:     "data:image/png;base64,Zmlyc3Q=",
			AltText: "first.png",
		},
		{
			URL:     "data:image/png;base64,c2Vjb25k",
			AltText: "second.png",
		},
	}
	current.composer.SetValue("只看第二张 [图片2]")

	command := current.submit()
	if command == nil {
		t.Fatal("submit() returned nil")
	}
	message := command()
	if batch, ok := message.(tea.BatchMsg); ok {
		for _, item := range batch {
			if item != nil {
				item()
			}
		}
	}

	if len(client.startedTurns) != 1 {
		t.Fatalf("started turns = %d, want 1", len(client.startedTurns))
	}
	parts := client.startedTurns[0].Input.Messages[0].Parts
	if len(parts) != 2 {
		t.Fatalf("input parts = %d, want text and image", len(parts))
	}
	text, ok := parts[0].(domain.TextPart)
	if !ok || text.Text != "只看第二张" {
		t.Fatalf("text part = %#v", parts[0])
	}
	image, ok := parts[1].(domain.ImagePart)
	if !ok || image.URL != "data:image/png;base64,c2Vjb25k" {
		t.Fatalf("image part = %#v", parts[1])
	}
}

// TestSubmitKeepsUnknownImageReferenceAsText 验证正文中的无效图片引用不会附加
// 其他图片，仍按普通文本发送。
func TestSubmitKeepsUnknownImageReferenceAsText(t *testing.T) {
	current := testModel(t)
	client := &slashTestClient{}
	current.client = client
	current.sessionReady = true
	current.pendingImages = []domain.ImagePart{
		{URL: "data:image/png;base64,b25seQ=="},
	}
	current.composer.SetValue("请解释 [图片2]")

	command := current.submit()
	if command == nil {
		t.Fatal("submit() returned nil")
	}
	message := command()
	if batch, ok := message.(tea.BatchMsg); ok {
		for _, item := range batch {
			if item != nil {
				item()
			}
		}
	}

	if len(client.startedTurns) != 1 {
		t.Fatalf("started turns = %d, want 1", len(client.startedTurns))
	}
	parts := client.startedTurns[0].Input.Messages[0].Parts
	if len(parts) != 1 {
		t.Fatalf("input parts = %d, want one text part", len(parts))
	}
	text, ok := parts[0].(domain.TextPart)
	if !ok || text.Text != "请解释 [图片2]" {
		t.Fatalf("text part = %#v", parts[0])
	}
}

// TestImageProcessingFailureIsReported 验证处理失败不会留下虚假的图片引用。
func TestImageProcessingFailureIsReported(t *testing.T) {
	current := testModel(t)
	current.imageTasks = 1
	current.Update(imagePastedMessage{
		generation: current.imageGeneration,
		taskCount:  1,
		err:        errors.New("processing failed"),
	})

	if len(current.pendingImages) != 0 {
		t.Fatalf("pending images = %d, want 0", len(current.pendingImages))
	}
	if current.imageTasks != 0 {
		t.Fatalf("image tasks = %d, want 0", current.imageTasks)
	}
	if !strings.Contains(plainTranscript(current), "processing failed") {
		t.Fatalf("transcript = %q, want processing error", plainTranscript(current))
	}
}

// TestRestoreHistoryShowsImagePlaceholder 验证恢复会话时保留图片占位标签。
func TestRestoreHistoryShowsImagePlaceholder(t *testing.T) {
	current := testModel(t)
	current.restoreHistory([]domain.Message{{
		ID:   "message-image",
		Role: domain.RoleUser,
		Parts: []domain.ContentPart{
			domain.TextPart{Text: "inspect"},
			domain.ImagePart{
				URL: "data:image/png;base64,aW1hZ2U=",
			},
		},
	}})
	transcript := plainTranscript(current)
	if !strings.Contains(transcript, "[image 1]") {
		t.Fatalf("transcript = %q, want image label", transcript)
	}
}

// TestRestoreHistoryShowsDocumentPlaceholder 验证恢复会话时保留中文文档占位标签。
func TestRestoreHistoryShowsDocumentPlaceholder(t *testing.T) {
	current := testModel(t)
	current.restoreHistory([]domain.Message{{
		ID:   "message-document",
		Role: domain.RoleUser,
		Parts: []domain.ContentPart{
			domain.TextPart{Text: "inspect"},
			domain.DocumentPart{
				Base64Data: "cGRm",
				FileName:   "report.pdf",
				MediaType:  "application/pdf",
			},
		},
	}})
	transcript := plainTranscript(current)
	if !strings.Contains(transcript, "[document 1]") {
		t.Fatalf("transcript = %q, want document label", transcript)
	}
}

// testClipboardPNG 返回一张可解码的一像素 PNG。
func testClipboardPNG(t *testing.T) []byte {
	t.Helper()
	data, err := base64.StdEncoding.DecodeString(
		"iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mNk+A8AAQUBAScY42YAAAAASUVORK5CYII=",
	)
	if err != nil {
		t.Fatalf("decode png: %v", err)
	}
	return data
}
