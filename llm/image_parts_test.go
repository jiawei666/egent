package llm

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/jiawei666/egent/domain"
)

// TestOpenAIInputMapsImageURL 验证用户图片通过 image_url 发送。
func TestOpenAIInputMapsImageURL(t *testing.T) {
	imageURL := "data:image/png;base64,aW1hZ2U="
	input, err := openAIInput("", []domain.Message{{
		Role: domain.RoleUser,
		Parts: []domain.ContentPart{
			domain.TextPart{Text: "inspect this"},
			domain.ImagePart{
				URL:     imageURL,
				AltText: "screenshot",
			},
		},
	}})
	if err != nil {
		t.Fatalf("openAIInput() error = %v", err)
	}
	encoded, err := json.Marshal(input)
	if err != nil {
		t.Fatalf("json.Marshal(input) error = %v", err)
	}
	payload := string(encoded)
	for _, expected := range []string{
		`"type":"input_image"`,
		`"image_url":"` + imageURL + `"`,
	} {
		if !strings.Contains(payload, expected) {
			t.Fatalf("input payload %s does not contain %s", payload, expected)
		}
	}
	if strings.Contains(payload, `"file_id"`) {
		t.Fatalf("input payload unexpectedly contains file_id: %s", payload)
	}
}

// TestOpenAIToolResultMapsImageURL 验证工具结果附带图片 URL。
func TestOpenAIToolResultMapsImageURL(t *testing.T) {
	imageURL := "https://example.com/tool.png"
	input, err := openAIInput("", []domain.Message{{
		Role: domain.RoleTool,
		Parts: []domain.ContentPart{
			domain.ToolResultPart{
				CallID:  "call_1",
				Content: "image attached",
				ContentParts: []domain.ContentPart{
					domain.ImagePart{URL: imageURL},
				},
			},
		},
	}})
	if err != nil {
		t.Fatalf("openAIInput() error = %v", err)
	}
	encoded, err := json.Marshal(input)
	if err != nil {
		t.Fatalf("json.Marshal(input) error = %v", err)
	}
	payload := string(encoded)
	for _, expected := range []string{
		`"type":"function_call_output"`,
		`"type":"input_image"`,
		`"image_url":"` + imageURL + `"`,
	} {
		if !strings.Contains(payload, expected) {
			t.Fatalf("tool output payload %s does not contain %s", payload, expected)
		}
	}
}

// TestOpenAIInputMapsDocumentData 验证用户 PDF 通过 input_file.file_data 发送。
func TestOpenAIInputMapsDocumentData(t *testing.T) {
	input, err := openAIInput("", []domain.Message{{
		Role: domain.RoleUser,
		Parts: []domain.ContentPart{
			domain.DocumentPart{
				Base64Data: "cGRm",
				FileName:   "report.pdf",
				MediaType:  "application/pdf",
			},
		},
	}})
	if err != nil {
		t.Fatalf("openAIInput() error = %v", err)
	}
	encoded, err := json.Marshal(input)
	if err != nil {
		t.Fatalf("json.Marshal(input) error = %v", err)
	}
	payload := string(encoded)
	for _, expected := range []string{
		`"type":"input_file"`,
		`"file_data":"cGRm"`,
		`"filename":"report.pdf"`,
	} {
		if !strings.Contains(payload, expected) {
			t.Fatalf("input payload %s does not contain %s", payload, expected)
		}
	}
	if strings.Contains(payload, `"file_id"`) {
		t.Fatalf("input payload unexpectedly contains file_id: %s", payload)
	}
}

// TestOpenAIToolResultMapsDocumentURL 验证工具结果附带的 PDF URL。
func TestOpenAIToolResultMapsDocumentURL(t *testing.T) {
	input, err := openAIInput("", []domain.Message{{
		Role: domain.RoleTool,
		Parts: []domain.ContentPart{
			domain.ToolResultPart{
				CallID:  "call_1",
				Content: "document attached",
				ContentParts: []domain.ContentPart{
					domain.DocumentPart{
						URL:      "https://example.com/tool-report.pdf",
						FileName: "tool-report.pdf",
					},
				},
			},
		},
	}})
	if err != nil {
		t.Fatalf("openAIInput() error = %v", err)
	}
	encoded, err := json.Marshal(input)
	if err != nil {
		t.Fatalf("json.Marshal(input) error = %v", err)
	}
	payload := string(encoded)
	for _, expected := range []string{
		`"type":"function_call_output"`,
		`"type":"input_file"`,
		`"file_url":"https://example.com/tool-report.pdf"`,
		`"filename":"tool-report.pdf"`,
	} {
		if !strings.Contains(payload, expected) {
			t.Fatalf("tool output payload %s does not contain %s", payload, expected)
		}
	}
}

// TestOpenAIRejectsImageWithoutURL 验证缺少 URL 的图片不会被静默发送。
func TestOpenAIRejectsImageWithoutURL(t *testing.T) {
	_, err := openAIInput("", []domain.Message{{
		Role: domain.RoleUser,
		Parts: []domain.ContentPart{
			domain.ImagePart{},
		},
	}})
	if err == nil || !strings.Contains(err.Error(), "no url") {
		t.Fatalf("openAIInput() error = %v, want missing URL", err)
	}
}

// TestAnthropicBlocksMapImageURL 验证 Anthropic 把 data URL 拆成 base64 来源。
func TestAnthropicBlocksMapImageURL(t *testing.T) {
	blocks, err := anthropicUserBlocks(domain.Message{
		Role: domain.RoleUser,
		Parts: []domain.ContentPart{
			domain.ImagePart{
				URL: "data:image/png;base64,aW1hZ2U=",
			},
		},
	})
	if err != nil {
		t.Fatalf("anthropicUserBlocks() error = %v", err)
	}
	encoded, err := json.Marshal(blocks)
	if err != nil {
		t.Fatalf("json.Marshal(blocks) error = %v", err)
	}
	payload := string(encoded)
	for _, expected := range []string{
		`"type":"image"`,
		`"type":"base64"`,
		`"media_type":"image/png"`,
		`"data":"aW1hZ2U="`,
	} {
		if !strings.Contains(payload, expected) {
			t.Fatalf("Anthropic blocks %s do not contain %s", payload, expected)
		}
	}
	if strings.Contains(payload, `"file_id"`) {
		t.Fatalf("Anthropic blocks unexpectedly contain file_id: %s", payload)
	}
}

// TestAnthropicToolResultMapsImageURL 验证工具结果图片进入 content 数组。
func TestAnthropicToolResultMapsImageURL(t *testing.T) {
	block, err := anthropicToolResultBlock(domain.ToolResultPart{
		CallID:  "toolu_1",
		Content: "image attached",
		ContentParts: []domain.ContentPart{
			domain.ImagePart{URL: "https://example.com/tool.png"},
		},
	})
	if err != nil {
		t.Fatalf("anthropicToolResultBlock() error = %v", err)
	}
	encoded, err := json.Marshal(block)
	if err != nil {
		t.Fatalf("json.Marshal(block) error = %v", err)
	}
	payload := string(encoded)
	for _, expected := range []string{
		`"type":"tool_result"`,
		`"tool_use_id":"toolu_1"`,
		`"type":"image"`,
		`"type":"url"`,
		`"url":"https://example.com/tool.png"`,
	} {
		if !strings.Contains(payload, expected) {
			t.Fatalf("tool result %s does not contain %s", payload, expected)
		}
	}
}

// TestAnthropicBlocksMapDocumentData 验证 Anthropic 把 PDF 编码为文档块。
func TestAnthropicBlocksMapDocumentData(t *testing.T) {
	blocks, err := anthropicUserBlocks(domain.Message{
		Role: domain.RoleUser,
		Parts: []domain.ContentPart{
			domain.DocumentPart{
				Base64Data: "cGRm",
				FileName:   "report.pdf",
				MediaType:  "application/pdf",
			},
		},
	})
	if err != nil {
		t.Fatalf("anthropicUserBlocks() error = %v", err)
	}
	encoded, err := json.Marshal(blocks)
	if err != nil {
		t.Fatalf("json.Marshal(blocks) error = %v", err)
	}
	payload := string(encoded)
	for _, expected := range []string{
		`"type":"document"`,
		`"type":"base64"`,
		`"media_type":"application/pdf"`,
		`"data":"cGRm"`,
	} {
		if !strings.Contains(payload, expected) {
			t.Fatalf("Anthropic blocks %s do not contain %s", payload, expected)
		}
	}
}

// TestAnthropicToolResultMapsDocumentURL 验证工具结果 PDF URL 进入文档块。
func TestAnthropicToolResultMapsDocumentURL(t *testing.T) {
	block, err := anthropicToolResultBlock(domain.ToolResultPart{
		CallID:  "toolu_1",
		Content: "document attached",
		ContentParts: []domain.ContentPart{
			domain.DocumentPart{
				URL:       "https://example.com/tool-report.pdf",
				FileName:  "tool-report.pdf",
				MediaType: "application/pdf",
			},
		},
	})
	if err != nil {
		t.Fatalf("anthropicToolResultBlock() error = %v", err)
	}
	encoded, err := json.Marshal(block)
	if err != nil {
		t.Fatalf("json.Marshal(block) error = %v", err)
	}
	payload := string(encoded)
	for _, expected := range []string{
		`"type":"tool_result"`,
		`"tool_use_id":"toolu_1"`,
		`"type":"document"`,
		`"type":"url"`,
		`"url":"https://example.com/tool-report.pdf"`,
	} {
		if !strings.Contains(payload, expected) {
			t.Fatalf("tool result %s does not contain %s", payload, expected)
		}
	}
}
