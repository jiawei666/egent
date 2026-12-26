package mcp

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	mcpgo "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/jiawei666/egent/application/tool"
	"github.com/jiawei666/egent/config"
	agenttool "github.com/jiawei666/egent/domain/agent/tool"
	convmessage "github.com/jiawei666/egent/domain/conversation/message"
	"github.com/jiawei666/egent/pkg/imageproc"
)

const (
	// toolNamePrefix 是 MCP 工具在模型侧名称的前缀。
	toolNamePrefix = "mcp"
	// toolNameSeparator 分隔前缀、服务器名和原始工具名。
	toolNameSeparator = "__"
	// maxToolNameLength 是模型侧工具名的最大字节数。
	//
	// Anthropic Messages 要求工具名不超过 64 个字符，取两者中更严格的一侧。
	maxToolNameLength = 64
	// toolNameHashLength 是名称被改写时追加的哈希长度。
	toolNameHashLength = 12
	// maxDescriptionBytes 是工具说明保留的最大字节数。
	maxDescriptionBytes = 8 * 1024
	// emptyToolSchema 是服务器未提供参数 schema 时使用的占位 schema。
	emptyToolSchema = `{"type":"object","properties":{}}`
)

// remoteTool 把单个 MCP 工具适配为领域工具。
type remoteTool struct {
	// session 是调用该工具使用的 MCP 会话。
	session *mcpgo.ClientSession
	// server 是服务器名称。
	server string
	// remoteName 是服务器侧的原始工具名。
	remoteName string
	// definition 是提供给模型的工具描述。
	definition agenttool.ToolDefinition
	// parallel 表示该工具是否可以与其他工具并发执行。
	parallel bool
	// timeout 是单次调用的超时，零值表示只受轮次取消约束。
	timeout time.Duration
}

// Definition 返回提供给模型的工具描述。
func (t *remoteTool) Definition() agenttool.ToolDefinition {
	return t.definition
}

// IsConcurrencySafe 报告该工具调用能否与同一模型步骤中的其他工具并发。
func (t *remoteTool) IsConcurrencySafe(_ json.RawMessage) bool {
	return t.parallel
}

// Execute 调用 MCP 工具并把结果转换为领域工具结果。
func (t *remoteTool) Execute(
	ctx context.Context,
	_ tool.ToolExecutionContext,
	arguments json.RawMessage,
) agenttool.ToolResult {
	params := map[string]any{}
	if len(arguments) > 0 {
		if err := json.Unmarshal(arguments, &params); err != nil {
			return errorResult(fmt.Errorf("decode tool arguments: %w", err))
		}
	}

	callCtx := ctx
	if t.timeout > 0 {
		var cancel context.CancelFunc
		callCtx, cancel = context.WithTimeout(ctx, t.timeout)
		defer cancel()
	}

	result, err := t.session.CallTool(callCtx, &mcpgo.CallToolParams{
		Name:      t.remoteName,
		Arguments: params,
	})
	if err != nil {
		return errorResult(fmt.Errorf(
			"mcp tool %s/%s failed: %w",
			t.server,
			t.remoteName,
			err,
		))
	}
	return t.renderResult(result)
}

// renderResult 把 MCP 结果内容投影为文本和图片分段。
func (t *remoteTool) renderResult(result *mcpgo.CallToolResult) agenttool.ToolResult {
	if result == nil {
		return agenttool.ToolResult{Content: t.emptyResultNotice()}
	}

	texts := make([]string, 0, len(result.Content))
	parts := make([]convmessage.ContentPart, 0, 1)
	for _, content := range result.Content {
		switch value := content.(type) {
		case *mcpgo.TextContent:
			if text := strings.TrimRight(value.Text, "\n"); strings.TrimSpace(text) != "" {
				texts = append(texts, text)
			}
		case *mcpgo.ImageContent:
			part, note := t.imageContent(value)
			texts = append(texts, note)
			if part != nil {
				parts = append(parts, *part)
			}
		case *mcpgo.AudioContent:
			texts = append(texts, fmt.Sprintf(
				"[audio content omitted: %s, %d bytes]",
				value.MIMEType,
				len(value.Data),
			))
		case *mcpgo.ResourceLink:
			texts = append(texts, fmt.Sprintf(
				"Resource link: %s (%s)",
				resourceLabel(value.Name, value.URI),
				value.URI,
			))
		case *mcpgo.EmbeddedResource:
			texts = append(texts, embeddedResourceText(value))
		default:
			texts = append(texts, fmt.Sprintf(
				"[unsupported MCP content type: %T]",
				content,
			))
		}
	}

	if len(texts) == 0 && result.StructuredContent != nil {
		if data, err := json.Marshal(result.StructuredContent); err == nil {
			texts = append(texts, string(data))
		}
	}
	if len(texts) == 0 {
		texts = append(texts, t.emptyResultNotice())
	}

	return agenttool.ToolResult{
		Content:      strings.Join(texts, "\n\n"),
		ContentParts: parts,
		IsError:      result.IsError,
	}
}

// emptyResultNotice 生成服务器未返回可见内容时的说明。
func (t *remoteTool) emptyResultNotice() string {
	return fmt.Sprintf(
		"%s/%s returned no content.",
		t.server,
		t.remoteName,
	)
}

// imageContent 把图片内容转换为图片分段，并返回随文本一起发送的说明。
func (t *remoteTool) imageContent(value *mcpgo.ImageContent) (*convmessage.ContentPart, string) {
	if !strings.HasPrefix(strings.ToLower(value.MIMEType), "image/") {
		return nil, fmt.Sprintf(
			"[image content omitted: unsupported media type %q]",
			value.MIMEType,
		)
	}
	prepared, err := imageproc.Prepare(value.Data, value.MIMEType)
	if err != nil {
		return nil, fmt.Sprintf("[image content omitted: %v]", err)
	}

	altText := fmt.Sprintf("%s image from %s", value.MIMEType, t.server)
	part := convmessage.ContentPart(convmessage.ImagePart{
		URL:     prepared.DataURL,
		AltText: altText,
	})

	note := fmt.Sprintf("Image %q attached to this tool result.", altText)
	if prepared.Resized {
		note += fmt.Sprintf(
			" Resized from %d×%d to %d×%d.",
			prepared.OriginalWidth,
			prepared.OriginalHeight,
			prepared.Width,
			prepared.Height,
		)
	}
	return &part, note
}

// embeddedResourceText 把内嵌资源投影为文本。
func embeddedResourceText(value *mcpgo.EmbeddedResource) string {
	if value.Resource == nil {
		return "[embedded resource omitted: missing resource contents]"
	}
	resource := value.Resource
	if strings.TrimSpace(resource.Text) != "" {
		return fmt.Sprintf(
			"Resource %s:\n%s",
			resourceLabel("", resource.URI),
			strings.TrimRight(resource.Text, "\n"),
		)
	}
	if len(resource.Blob) > 0 {
		return fmt.Sprintf(
			"[binary resource %s omitted: %s, %d bytes]",
			resourceLabel("", resource.URI),
			resource.MIMEType,
			len(resource.Blob),
		)
	}
	return fmt.Sprintf("[empty resource %s]", resource.URI)
}

// resourceLabel 生成资源的展示名称。
func resourceLabel(name, uri string) string {
	if strings.TrimSpace(name) != "" {
		return name
	}
	return uri
}

// buildTools 把服务器工具列表转换为领域工具。
func buildTools(
	server config.MCPServer,
	session *mcpgo.ClientSession,
	remoteTools []*mcpgo.Tool,
	toolTimeout time.Duration,
) ([]*remoteTool, error) {
	tools := make([]*remoteTool, 0, len(remoteTools))
	seen := make(map[string]struct{}, len(remoteTools))
	for _, remote := range remoteTools {
		if remote == nil || strings.TrimSpace(remote.Name) == "" {
			continue
		}
		if !allowsTool(server, remote.Name) {
			logToolSkip(server.Name, remote.Name, "filtered by server configuration")
			continue
		}
		definition, err := buildDefinition(server.Name, remote)
		if err != nil {
			return nil, err
		}
		if _, exists := seen[definition.Name]; exists {
			logToolSkip(server.Name, remote.Name, "duplicate public tool name")
			continue
		}
		seen[definition.Name] = struct{}{}

		tools = append(tools, &remoteTool{
			session:    session,
			server:     server.Name,
			remoteName: remote.Name,
			definition: definition,
			parallel:   isReadOnly(remote),
			timeout:    toolTimeout,
		})
	}
	return tools, nil
}

// allowsTool 报告服务器配置是否允许暴露指定原始工具名。
func allowsTool(server config.MCPServer, name string) bool {
	if len(server.EnabledTools) > 0 {
		allowed := false
		for _, candidate := range server.EnabledTools {
			if candidate == name {
				allowed = true
				break
			}
		}
		if !allowed {
			return false
		}
	}
	for _, candidate := range server.DisabledTools {
		if candidate == name {
			return false
		}
	}
	return true
}

// buildDefinition 生成模型侧工具描述。
func buildDefinition(serverName string, remote *mcpgo.Tool) (agenttool.ToolDefinition, error) {
	schema, err := normalizeSchema(serverName, remote)
	if err != nil {
		return agenttool.ToolDefinition{}, err
	}

	description := strings.TrimSpace(remote.Description)
	if description == "" {
		description = strings.TrimSpace(remote.Title)
	}
	if description == "" {
		description = fmt.Sprintf(
			"MCP tool %q provided by server %q.",
			remote.Name,
			serverName,
		)
	}

	return agenttool.ToolDefinition{
		Name:        publicToolName(serverName, remote.Name),
		Description: truncateBytes(description, maxDescriptionBytes),
		InputSchema: schema,
	}, nil
}

// normalizeSchema 把服务器参数 schema 规范化为对象 schema。
func normalizeSchema(server string, remote *mcpgo.Tool) (json.RawMessage, error) {
	if remote.InputSchema == nil {
		return json.RawMessage(emptyToolSchema), nil
	}
	data, err := json.Marshal(remote.InputSchema)
	if err != nil {
		return nil, fmt.Errorf(
			"mcp: server %q: tool %q: encode input schema: %w",
			server,
			remote.Name,
			err,
		)
	}

	var schema map[string]any
	if err := json.Unmarshal(data, &schema); err != nil {
		return nil, fmt.Errorf(
			"mcp: server %q: tool %q: decode input schema: %w",
			server,
			remote.Name,
			err,
		)
	}
	if schema == nil {
		return json.RawMessage(emptyToolSchema), nil
	}
	if _, exists := schema["type"]; !exists {
		schema["type"] = "object"
	}
	if _, exists := schema["properties"]; !exists {
		schema["properties"] = map[string]any{}
	}
	normalized, err := json.Marshal(schema)
	if err != nil {
		return nil, fmt.Errorf(
			"mcp: server %q: tool %q: encode normalized schema: %w",
			server,
			remote.Name,
			err,
		)
	}
	return json.RawMessage(normalized), nil
}

// publicToolName 计算 MCP 工具在模型侧的名称。
//
// 形如 mcp__server__tool；超过长度限制或包含非法字符时清理并追加稳定哈希，
// 保证不同服务器上的同名工具不会相互覆盖。
func publicToolName(server, name string) string {
	joined := toolNamePrefix + toolNameSeparator + server +
		toolNameSeparator + name
	sanitized := sanitizeToolName(joined)
	if sanitized == joined && len(sanitized) <= maxToolNameLength {
		return sanitized
	}

	sum := sha256.Sum256([]byte(server + "\x00" + name))
	hash := hex.EncodeToString(sum[:])[:toolNameHashLength]
	limit := maxToolNameLength - toolNameHashLength - 1
	if len(sanitized) > limit {
		sanitized = sanitized[:limit]
	}
	return sanitized + "_" + hash
}

// sanitizeToolName 把非工具名允许的字符替换为下划线。
func sanitizeToolName(value string) string {
	var builder strings.Builder
	builder.Grow(len(value))
	for _, char := range value {
		switch {
		case char >= 'a' && char <= 'z':
		case char >= 'A' && char <= 'Z':
		case char >= '0' && char <= '9':
		case char == '_', char == '-':
		default:
			builder.WriteByte('_')
			continue
		}
		builder.WriteRune(char)
	}
	return builder.String()
}

// isReadOnly 报告服务器是否把工具标注为只读。
func isReadOnly(remote *mcpgo.Tool) bool {
	return remote.Annotations != nil && remote.Annotations.ReadOnlyHint
}

// truncateBytes 在字节上限内截断文本，并保持 UTF-8 边界。
func truncateBytes(value string, limit int) string {
	if limit <= 0 || len(value) <= limit {
		return value
	}
	truncated := value[:limit]
	for len(truncated) > 0 && !utf8.ValidString(truncated) {
		truncated = truncated[:len(truncated)-1]
	}
	return strings.TrimRight(truncated, " ") + "…"
}

// errorResult 把错误转换为标记失败的领域工具结果。
func errorResult(err error) agenttool.ToolResult {
	return agenttool.ToolResult{Content: err.Error(), IsError: true}
}
