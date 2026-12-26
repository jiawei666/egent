package llm

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/anthropics/anthropic-sdk-go"
	"github.com/anthropics/anthropic-sdk-go/option"

	"github.com/jiawei666/egent/application/model"
	"github.com/jiawei666/egent/config"
	agentmodel "github.com/jiawei666/egent/domain/agent/model"
	agenttool "github.com/jiawei666/egent/domain/agent/tool"
	convmessage "github.com/jiawei666/egent/domain/conversation/message"
	"github.com/jiawei666/egent/domain/conversation/modelcontext"
)

// defaultAnthropicTokens 是请求未指定输出上限且配置也为空时的回退值。
const defaultAnthropicTokens = config.DefaultMaxTokens

// Anthropic 使用官方 SDK 实现 Anthropic Messages API。
type Anthropic struct {
	// client 是 Anthropic 官方 SDK 客户端。
	client *anthropic.Client
	// model 是请求未指定模型时使用的默认模型。
	model string
	// location 是创建消息时间时使用的时区。
	location *time.Location
}

// 确保 Anthropic 实现领域层语言模型接口。
var _ model.LLM = (*Anthropic)(nil)

// NewAnthropic 使用全局配置创建 Anthropic 模型客户端。
func NewAnthropic() (*Anthropic, error) {
	apiKey := config.Default.LLM.APIKey
	if strings.TrimSpace(apiKey) == "" {
		return nil, fmt.Errorf("anthropic: API key is required")
	}

	options := []option.RequestOption{
		option.WithAPIKey(apiKey),
		option.WithMaxRetries(0),
	}
	if baseURL := strings.TrimSpace(config.Default.LLM.BaseURL); baseURL != "" {
		options = append(options, option.WithBaseURL(strings.TrimRight(baseURL, "/")))
	}
	client := anthropic.NewClient(options...)
	return &Anthropic{
		client:   &client,
		model:    config.Default.LLM.Model,
		location: config.Default.TimeZone.Location,
	}, nil
}

// Generate 执行一次非流式 Messages 请求。
func (client *Anthropic) Generate(ctx context.Context, request agentmodel.LLMRequest) (out model.LLMResponse, err error) {
	params, err := client.params(request)
	if err != nil {
		return model.LLMResponse{}, err
	}
	capture := requestCapture{enabled: request.CaptureRawRequest}
	defer capture.attach(&out)
	response, err := client.client.Messages.New(ctx, params, option.WithMiddleware(capture.record))
	if err != nil {
		requestErr := fmt.Errorf("anthropic: generate response: %w", err)
		return model.LLMResponse{}, classifyLLMRequestError(
			ctx,
			requestErr,
			anthropicStatusCode(err),
		)
	}
	result, err := anthropicDomainResponse(response, client.location)
	if err != nil {
		return model.LLMResponse{}, err
	}
	if !hasAnswerParts(result.Message.Parts) &&
		result.StopReason != agentmodel.LLMStopReasonMaxTokens {
		return model.LLMResponse{}, emptyAnswerError("anthropic", response.ID)
	}
	return result, nil
}

// Stream 执行 Messages 流式请求并转发文本与思考增量。
func (client *Anthropic) Stream(
	ctx context.Context,
	request agentmodel.LLMRequest,
	onDelta model.LLMStreamHandler,
) (out model.LLMResponse, err error) {
	params, err := client.params(request)
	if err != nil {
		return model.LLMResponse{}, err
	}
	if onDelta == nil {
		onDelta = func(agentmodel.LLMDelta) error { return nil }
	}

	capture := requestCapture{enabled: request.CaptureRawRequest}
	defer capture.attach(&out)
	stream := client.client.Messages.NewStreaming(ctx, params, option.WithMiddleware(capture.record))
	defer stream.Close()

	var message anthropic.Message
	completed := false
	for stream.Next() {
		event := stream.Current()
		if err := message.Accumulate(event); err != nil {
			return model.LLMResponse{}, fmt.Errorf("anthropic: accumulate stream: %w", err)
		}
		switch event.Type {
		case "content_block_delta":
			switch event.Delta.Type {
			case "text_delta":
				if err := emitAnthropicDelta(
					onDelta,
					agentmodel.LLMDelta{Text: event.Delta.Text},
				); err != nil {
					return model.LLMResponse{}, err
				}
			case "thinking_delta":
				if err := emitAnthropicDelta(
					onDelta,
					agentmodel.LLMDelta{Reasoning: event.Delta.Thinking},
				); err != nil {
					return model.LLMResponse{}, err
				}
			}
		case "message_stop":
			completed = true
		}
	}
	if err := stream.Err(); err != nil {
		requestErr := fmt.Errorf("anthropic: stream response: %w", err)
		return model.LLMResponse{}, classifyLLMRequestError(
			ctx,
			requestErr,
			anthropicStatusCode(err),
		)
	}
	if !completed {
		return model.LLMResponse{}, markRetryableLLMError(fmt.Errorf(
			"anthropic: stream ended before message_stop",
		))
	}
	response, err := anthropicDomainResponse(&message, client.location)
	if err != nil {
		return model.LLMResponse{}, err
	}
	// message_stop 之后仍然没有正文、工具调用或搜索结果，同样按瞬时空响应重试。
	// 达 max_tokens 被截断的情形不归入此类：那一步由 Agent 注入运行时反馈。
	if !hasAnswerParts(response.Message.Parts) &&
		response.StopReason != agentmodel.LLMStopReasonMaxTokens {
		return model.LLMResponse{}, emptyAnswerError("anthropic", response.ID)
	}
	return response, nil
}

// anthropicStatusCode 提取 Anthropic SDK 错误中的 HTTP 状态码。
func anthropicStatusCode(err error) int {
	var apiError *anthropic.Error
	if errors.As(err, &apiError) {
		return apiError.StatusCode
	}
	return 0
}

// params 把领域请求转换为 Anthropic Messages 参数。
func (client *Anthropic) params(request agentmodel.LLMRequest) (anthropic.MessageNewParams, error) {
	model := request.Model
	if model == "" {
		model = client.model
	}
	if model == "" {
		return anthropic.MessageNewParams{}, fmt.Errorf("anthropic: model is required")
	}

	system, messages, err := anthropicInput(
		request.InitialInstruction,
		request.RuntimeContext,
		request.Messages,
	)
	if err != nil {
		return anthropic.MessageNewParams{}, fmt.Errorf("anthropic: build input: %w", err)
	}
	if len(messages) == 0 {
		return anthropic.MessageNewParams{}, fmt.Errorf(
			"anthropic: at least one user or assistant message is required",
		)
	}
	tools, err := anthropicTools(request.Tools)
	if err != nil {
		return anthropic.MessageNewParams{}, fmt.Errorf("anthropic: build tools: %w", err)
	}
	if request.WebSearch {
		tools = append(tools, anthropic.ToolUnionParam{
			OfWebSearchTool20250305: &anthropic.WebSearchTool20250305Param{},
		})
	}
	applyAnthropicCacheBreakpoints(system, tools, messages)

	maxTokens := request.MaxTokens
	if maxTokens <= 0 {
		maxTokens = config.Default.LLM.MaxTokens
	}
	if maxTokens <= 0 {
		maxTokens = defaultAnthropicTokens
	}
	return anthropic.MessageNewParams{
		Model:     anthropic.Model(model),
		MaxTokens: int64(maxTokens),
		System:    system,
		Messages:  messages,
		Tools:     tools,
	}, nil
}

// applyAnthropicCacheBreakpoints 在工具、系统指令和消息三段末尾各标记一个缓存断点。
//
// Anthropic 的缓存前缀按「工具定义 → 系统指令 → 消息」的顺序累积，断点标记在
// 某个内容块之后，表示到此为止的前缀可以复用。三段分别标记后，任一段变化只
// 影响它与它之后的命中范围：工具集合不变而系统指令变化时仍能命中工具缓存，
// 历史向上追加时仍能命中之前的全部内容。断点总数为 3，低于单次请求 4 个的
// 上限，也为后续扩展留出余量。
func applyAnthropicCacheBreakpoints(
	system []anthropic.TextBlockParam,
	tools []anthropic.ToolUnionParam,
	messages []anthropic.MessageParam,
) {
	cacheControl := anthropic.NewCacheControlEphemeralParam()
	if len(tools) > 0 {
		setAnthropicToolCacheControl(&tools[len(tools)-1], cacheControl)
	}
	if len(system) > 0 {
		system[len(system)-1].CacheControl = cacheControl
	}
	if len(messages) == 0 {
		return
	}
	last := &messages[len(messages)-1]
	if len(last.Content) == 0 {
		return
	}
	setAnthropicContentCacheControl(&last.Content[len(last.Content)-1], cacheControl)
}

// setAnthropicToolCacheControl 给单个工具定义标记缓存断点。
//
// 这里只处理转换层会生成的两种工具：函数工具和提供商原生联网搜索。
func setAnthropicToolCacheControl(
	tool *anthropic.ToolUnionParam,
	cacheControl anthropic.CacheControlEphemeralParam,
) {
	if tool == nil {
		return
	}
	switch {
	case tool.OfTool != nil:
		tool.OfTool.CacheControl = cacheControl
	case tool.OfWebSearchTool20250305 != nil:
		tool.OfWebSearchTool20250305.CacheControl = cacheControl
	}
}

// setAnthropicContentCacheControl 给消息内容块标记缓存断点。
//
// 历史最后一条消息可能是文本、图片、文档、工具调用或工具结果，因此需要逐类
// 设置；其他变体保持原样，避免为了缓存修改协议内容。
func setAnthropicContentCacheControl(
	block *anthropic.ContentBlockParamUnion,
	cacheControl anthropic.CacheControlEphemeralParam,
) {
	if block == nil {
		return
	}
	switch {
	case block.OfText != nil:
		block.OfText.CacheControl = cacheControl
	case block.OfImage != nil:
		block.OfImage.CacheControl = cacheControl
	case block.OfDocument != nil:
		block.OfDocument.CacheControl = cacheControl
	case block.OfToolUse != nil:
		block.OfToolUse.CacheControl = cacheControl
	case block.OfToolResult != nil:
		block.OfToolResult.CacheControl = cacheControl
	}
}

// emitAnthropicDelta 忽略空增量并包装回调错误。
func emitAnthropicDelta(onDelta model.LLMStreamHandler, delta agentmodel.LLMDelta) error {
	if delta.Text == "" && delta.Reasoning == "" && delta.ReasoningSummary == "" {
		return nil
	}
	if err := onDelta(delta); err != nil {
		return fmt.Errorf("anthropic: handle stream delta: %w", err)
	}
	return nil
}

// anthropicDomainResponse 把 Anthropic 完整响应转换为领域响应。
func anthropicDomainResponse(
	response *anthropic.Message,
	location *time.Location,
) (model.LLMResponse, error) {
	if response == nil {
		return model.LLMResponse{}, fmt.Errorf("anthropic: response is nil")
	}
	stopReason := anthropicStopReason(string(response.StopReason))
	parts, stopReason, err := anthropicOutput(response.Content, stopReason)
	if err != nil {
		return model.LLMResponse{}, fmt.Errorf("anthropic: decode output: %w", err)
	}
	usage := anthropicUsage(response.Usage)

	return model.LLMResponse{
		ID: response.ID,
		Message: convmessage.Message{
			ID:        response.ID,
			Role:      convmessage.RoleAssistant,
			Parts:     parts,
			CreatedAt: time.Now().In(location),
		},
		StopReason: stopReason,
		Usage:      usage,
	}, nil
}

// anthropicUsage 把 Anthropic 上报的用量换算成领域用量。
//
// Anthropic 的 input_tokens 只算未命中缓存的那一段：命中缓存的前缀记在
// cache_read_input_tokens，写进缓存的新增部分记在 cache_creation_input_tokens。
// 领域里的 InputTokens 表示整次请求的输入总量，和 OpenAI 的 prompt_tokens
// 口径一致；直接取 input_tokens 会让命中缓存时输入缩到几百个 token，把上下文
// 占用、压缩预算校准和锚点用量一起算低。
func anthropicUsage(raw anthropic.Usage) modelcontext.LLMUsage {
	cached := int(raw.CacheReadInputTokens)
	input := int(raw.InputTokens) + cached + int(raw.CacheCreationInputTokens)
	return modelcontext.LLMUsage{
		InputTokens:       input,
		OutputTokens:      int(raw.OutputTokens),
		TotalTokens:       input + int(raw.OutputTokens),
		CachedInputTokens: cached,
	}
}

// anthropicTools 把领域工具定义转换为 Anthropic 工具参数。
func anthropicTools(definitions []agenttool.ToolDefinition) ([]anthropic.ToolUnionParam, error) {
	tools := make([]anthropic.ToolUnionParam, 0, len(definitions))
	for _, definition := range definitions {
		if definition.Name == "" {
			return nil, fmt.Errorf("tool name is empty")
		}
		schema, err := decodeJSONObject(definition.InputSchema)
		if err != nil {
			return nil, fmt.Errorf("tool %q schema: %w", definition.Name, err)
		}

		inputSchema := anthropic.ToolInputSchemaParam{
			Properties:  map[string]any{},
			Required:    []string{},
			ExtraFields: map[string]any{},
		}
		for name, value := range schema {
			switch name {
			case "type":
				continue
			case "properties":
				if properties, ok := value.(map[string]any); ok {
					inputSchema.Properties = properties
				}
			case "required":
				required, ok := value.([]any)
				if !ok {
					return nil, fmt.Errorf("tool %q schema required must be an array", definition.Name)
				}
				for _, item := range required {
					field, ok := item.(string)
					if !ok {
						return nil, fmt.Errorf("tool %q schema required values must be strings", definition.Name)
					}
					inputSchema.Required = append(inputSchema.Required, field)
				}
			default:
				inputSchema.ExtraFields[name] = value
			}
		}

		tool := anthropic.ToolParam{
			Name:        definition.Name,
			InputSchema: inputSchema,
		}
		if definition.Description != "" {
			tool.Description = anthropic.String(definition.Description)
		}
		tools = append(tools, anthropic.ToolUnionParam{OfTool: &tool})
	}
	return tools, nil
}

// anthropicInput 把系统指令、运行时上下文和消息转换为 Anthropic 请求。
func anthropicInput(
	initialInstruction string,
	runtimeContext string,
	messages []convmessage.Message,
) ([]anthropic.TextBlockParam, []anthropic.MessageParam, error) {
	system := make([]anthropic.TextBlockParam, 0)
	if initialInstruction != "" {
		system = append(system, anthropic.TextBlockParam{Text: initialInstruction})
	}

	params := make([]anthropic.MessageParam, 0, len(messages))
	appendMessage := func(role anthropic.MessageParamRole, blocks []anthropic.ContentBlockParamUnion) {
		if len(blocks) == 0 {
			return
		}
		if len(params) > 0 && params[len(params)-1].Role == role {
			params[len(params)-1].Content = append(
				params[len(params)-1].Content,
				blocks...,
			)
			return
		}
		params = append(params, anthropic.MessageParam{
			Role:    role,
			Content: blocks,
		})
	}

	if runtimeContext != "" {
		appendMessage(
			anthropic.MessageParamRoleUser,
			[]anthropic.ContentBlockParamUnion{
				anthropic.NewTextBlock(runtimeContext),
			},
		)
	}

	for _, message := range messages {
		if !message.Role.Valid() {
			return nil, nil, fmt.Errorf("message %q has invalid role %q", message.ID, message.Role)
		}

		switch message.Role {
		case convmessage.RoleSystem:
			blocks, err := anthropicSystemBlocks(message)
			if err != nil {
				return nil, nil, err
			}
			system = append(system, blocks...)
		case convmessage.RoleUser:
			blocks, err := anthropicUserBlocks(message)
			if err != nil {
				return nil, nil, err
			}
			appendMessage(anthropic.MessageParamRoleUser, blocks)
		case convmessage.RoleAssistant:
			blocks, err := anthropicAssistantBlocks(message)
			if err != nil {
				return nil, nil, err
			}
			appendMessage(anthropic.MessageParamRoleAssistant, blocks)
		case convmessage.RoleTool:
			blocks, err := anthropicToolResultBlocks(message)
			if err != nil {
				return nil, nil, err
			}
			appendMessage(anthropic.MessageParamRoleUser, blocks)
		}
	}
	return system, params, nil
}

// anthropicSystemBlocks 提取系统消息中的文本块。
func anthropicSystemBlocks(message convmessage.Message) ([]anthropic.TextBlockParam, error) {
	blocks := make([]anthropic.TextBlockParam, 0, len(message.Parts))
	for _, part := range message.Parts {
		switch value := part.(type) {
		case convmessage.TextPart:
			blocks = append(blocks, anthropic.TextBlockParam{Text: value.Text})
		case *convmessage.TextPart:
			if value == nil {
				return nil, fmt.Errorf("message %q contains a nil text part", message.ID)
			}
			blocks = append(blocks, anthropic.TextBlockParam{Text: value.Text})
		case nil:
			return nil, fmt.Errorf("message %q contains a nil content part", message.ID)
		default:
			return nil, fmt.Errorf("system message %q contains unsupported content part %T", message.ID, part)
		}
	}
	return blocks, nil
}

// anthropicUserBlocks 把用户消息转换为文本块或工具结果块。
func anthropicUserBlocks(message convmessage.Message) ([]anthropic.ContentBlockParamUnion, error) {
	blocks := make([]anthropic.ContentBlockParamUnion, 0, len(message.Parts))
	for _, part := range message.Parts {
		switch value := part.(type) {
		case convmessage.TextPart:
			blocks = append(blocks, anthropic.NewTextBlock(value.Text))
		case *convmessage.TextPart:
			if value == nil {
				return nil, fmt.Errorf("message %q contains a nil text part", message.ID)
			}
			blocks = append(blocks, anthropic.NewTextBlock(value.Text))
		case convmessage.ToolResultPart:
			block, err := anthropicToolResultBlock(value)
			if err != nil {
				return nil, fmt.Errorf("message %q: %w", message.ID, err)
			}
			blocks = append(blocks, block)
		case *convmessage.ToolResultPart:
			if value == nil {
				return nil, fmt.Errorf("message %q contains a nil tool result part", message.ID)
			}
			block, err := anthropicToolResultBlock(*value)
			if err != nil {
				return nil, fmt.Errorf("message %q: %w", message.ID, err)
			}
			blocks = append(blocks, block)
		case convmessage.ImagePart:
			block, err := anthropicImageBlock(value)
			if err != nil {
				return nil, fmt.Errorf("message %q: %w", message.ID, err)
			}
			blocks = append(blocks, block)
		case *convmessage.ImagePart:
			if value == nil {
				return nil, fmt.Errorf("message %q contains a nil image part", message.ID)
			}
			block, err := anthropicImageBlock(*value)
			if err != nil {
				return nil, fmt.Errorf("message %q: %w", message.ID, err)
			}
			blocks = append(blocks, block)
		case convmessage.DocumentPart:
			block, err := anthropicDocumentBlock(value)
			if err != nil {
				return nil, fmt.Errorf("message %q: %w", message.ID, err)
			}
			blocks = append(blocks, block)
		case *convmessage.DocumentPart:
			if value == nil {
				return nil, fmt.Errorf("message %q contains a nil document part", message.ID)
			}
			block, err := anthropicDocumentBlock(*value)
			if err != nil {
				return nil, fmt.Errorf("message %q: %w", message.ID, err)
			}
			blocks = append(blocks, block)
		case nil:
			return nil, fmt.Errorf("message %q contains a nil content part", message.ID)
		default:
			return nil, fmt.Errorf("user message %q contains unsupported content part %T", message.ID, part)
		}
	}
	return blocks, nil
}

// anthropicAssistantBlocks 把助手消息转换为文本、工具调用和推理块。
func anthropicAssistantBlocks(message convmessage.Message) ([]anthropic.ContentBlockParamUnion, error) {
	blocks := make([]anthropic.ContentBlockParamUnion, 0, len(message.Parts))
	for _, part := range message.Parts {
		switch value := part.(type) {
		case convmessage.TextPart:
			blocks = append(blocks, anthropic.NewTextBlock(value.Text))
		case *convmessage.TextPart:
			if value == nil {
				return nil, fmt.Errorf("message %q contains a nil text part", message.ID)
			}
			blocks = append(blocks, anthropic.NewTextBlock(value.Text))
		case convmessage.ToolCallPart:
			block, err := anthropicToolUseBlock(value)
			if err != nil {
				return nil, fmt.Errorf("message %q: %w", message.ID, err)
			}
			blocks = append(blocks, block)
		case *convmessage.ToolCallPart:
			if value == nil {
				return nil, fmt.Errorf("message %q contains a nil tool call part", message.ID)
			}
			block, err := anthropicToolUseBlock(*value)
			if err != nil {
				return nil, fmt.Errorf("message %q: %w", message.ID, err)
			}
			blocks = append(blocks, block)
		case convmessage.ReasoningPart:
			block, err := anthropicReasoningBlock(value)
			if err != nil {
				return nil, fmt.Errorf("message %q: %w", message.ID, err)
			}
			if block != nil {
				blocks = append(blocks, *block)
			}
		case *convmessage.ReasoningPart:
			if value == nil {
				return nil, fmt.Errorf("message %q contains a nil reasoning part", message.ID)
			}
			block, err := anthropicReasoningBlock(*value)
			if err != nil {
				return nil, fmt.Errorf("message %q: %w", message.ID, err)
			}
			if block != nil {
				blocks = append(blocks, *block)
			}
		case convmessage.WebSearchPart, *convmessage.WebSearchPart:
			// 服务端搜索已由提供商完成，回传时跳过，避免跨轮重复搜索。
		case convmessage.ImagePart, *convmessage.ImagePart:
			return nil, fmt.Errorf("assistant message %q contains an image part", message.ID)
		case convmessage.DocumentPart, *convmessage.DocumentPart:
			return nil, fmt.Errorf("assistant message %q contains a document part", message.ID)
		case nil:
			return nil, fmt.Errorf("message %q contains a nil content part", message.ID)
		default:
			return nil, fmt.Errorf("assistant message %q contains unsupported content part %T", message.ID, part)
		}
	}
	return blocks, nil
}

// anthropicToolResultBlocks 把工具角色消息转换为 Anthropic 工具结果块。
func anthropicToolResultBlocks(message convmessage.Message) ([]anthropic.ContentBlockParamUnion, error) {
	blocks := make([]anthropic.ContentBlockParamUnion, 0, len(message.Parts))
	for _, part := range message.Parts {
		switch value := part.(type) {
		case convmessage.ToolResultPart:
			block, err := anthropicToolResultBlock(value)
			if err != nil {
				return nil, fmt.Errorf("message %q: %w", message.ID, err)
			}
			blocks = append(blocks, block)
		case *convmessage.ToolResultPart:
			if value == nil {
				return nil, fmt.Errorf("message %q contains a nil tool result part", message.ID)
			}
			block, err := anthropicToolResultBlock(*value)
			if err != nil {
				return nil, fmt.Errorf("message %q: %w", message.ID, err)
			}
			blocks = append(blocks, block)
		case nil:
			return nil, fmt.Errorf("message %q contains a nil content part", message.ID)
		default:
			return nil, fmt.Errorf("tool message %q contains unsupported content part %T", message.ID, part)
		}
	}
	return blocks, nil
}

// anthropicImageBlock 把领域图片 URL 转换为 Anthropic 图片块。
func anthropicImageBlock(
	part convmessage.ImagePart,
) (anthropic.ContentBlockParamUnion, error) {
	source, err := anthropicImageSource(part.URL)
	if err != nil {
		return anthropic.ContentBlockParamUnion{}, err
	}
	return anthropic.ContentBlockParamUnion{
		OfImage: &anthropic.ImageBlockParam{Source: source},
	}, nil
}

// anthropicImageSource 把远程图片 URL 或 base64 data URL 转换为 Anthropic 图片来源。
func anthropicImageSource(
	rawURL string,
) (anthropic.ImageBlockParamSourceUnion, error) {
	imageURL := strings.TrimSpace(rawURL)
	if imageURL == "" {
		return anthropic.ImageBlockParamSourceUnion{},
			fmt.Errorf("image part has no url")
	}

	if strings.HasPrefix(strings.ToLower(imageURL), "data:") {
		header, payload, ok := strings.Cut(imageURL, ",")
		if !ok {
			return anthropic.ImageBlockParamSourceUnion{},
				fmt.Errorf("image data URL is missing comma separator")
		}
		metadata := strings.Split(header[len("data:"):], ";")
		mediaType := strings.ToLower(strings.TrimSpace(metadata[0]))
		if !containsBase64Marker(metadata[1:]) {
			return anthropic.ImageBlockParamSourceUnion{},
				fmt.Errorf("image data URL is not base64 encoded")
		}
		if _, err := base64.StdEncoding.DecodeString(payload); err != nil {
			return anthropic.ImageBlockParamSourceUnion{},
				fmt.Errorf("decode image data URL: %w", err)
		}
		switch mediaType {
		case "image/jpeg", "image/png", "image/gif", "image/webp":
		default:
			return anthropic.ImageBlockParamSourceUnion{},
				fmt.Errorf("unsupported anthropic image media type %q", mediaType)
		}
		return anthropic.ImageBlockParamSourceUnion{
			OfBase64: &anthropic.Base64ImageSourceParam{
				Data:      payload,
				MediaType: anthropic.Base64ImageSourceMediaType(mediaType),
			},
		}, nil
	}

	parsed, err := url.Parse(imageURL)
	if err != nil {
		return anthropic.ImageBlockParamSourceUnion{},
			fmt.Errorf("parse image URL: %w", err)
	}
	if parsed.Scheme != "http" && parsed.Scheme != "https" {
		return anthropic.ImageBlockParamSourceUnion{},
			fmt.Errorf("unsupported image URL scheme %q", parsed.Scheme)
	}
	return anthropic.ImageBlockParamSourceUnion{
		OfURL: &anthropic.URLImageSourceParam{URL: imageURL},
	}, nil
}

// anthropicDocumentBlock 把领域文档转换为 Anthropic 文档块。
func anthropicDocumentBlock(
	part convmessage.DocumentPart,
) (anthropic.ContentBlockParamUnion, error) {
	document, err := anthropicDocumentParam(part)
	if err != nil {
		return anthropic.ContentBlockParamUnion{}, err
	}
	return anthropic.ContentBlockParamUnion{OfDocument: document}, nil
}

// anthropicDocumentParam 把 base64 或远程 PDF 转换为 Anthropic 文档来源。
func anthropicDocumentParam(
	part convmessage.DocumentPart,
) (*anthropic.DocumentBlockParam, error) {
	if part.MediaType != "" && part.MediaType != "application/pdf" {
		return nil, fmt.Errorf("unsupported anthropic document media type %q", part.MediaType)
	}
	document := &anthropic.DocumentBlockParam{}
	if part.Base64Data != "" {
		if _, err := base64.StdEncoding.DecodeString(part.Base64Data); err != nil {
			return nil, fmt.Errorf("decode document base64 data: %w", err)
		}
		document.Source.OfBase64 = &anthropic.Base64PDFSourceParam{
			Data: part.Base64Data,
		}
		return document, nil
	}
	if part.URL == "" {
		return nil, fmt.Errorf("document part has no data or url")
	}

	parsed, err := url.Parse(part.URL)
	if err != nil {
		return nil, fmt.Errorf("parse document URL: %w", err)
	}
	if parsed.Scheme != "http" && parsed.Scheme != "https" {
		return nil, fmt.Errorf("unsupported document URL scheme %q", parsed.Scheme)
	}
	document.Source.OfURL = &anthropic.URLPDFSourceParam{URL: part.URL}
	return document, nil
}

// containsBase64Marker 判断 data URL 元数据中是否声明了 base64。
func containsBase64Marker(metadata []string) bool {
	for _, value := range metadata {
		if strings.EqualFold(strings.TrimSpace(value), "base64") {
			return true
		}
	}
	return false
}

// anthropicToolResultBlock 构造可附带图片的工具结果块。
func anthropicToolResultBlock(
	part convmessage.ToolResultPart,
) (anthropic.ContentBlockParamUnion, error) {
	content := make(
		[]anthropic.ToolResultBlockParamContentUnion,
		0,
		len(part.ContentParts)+1,
	)
	if part.Content != "" || len(part.ContentParts) == 0 {
		content = append(content, anthropic.ToolResultBlockParamContentUnion{
			OfText: &anthropic.TextBlockParam{Text: part.Content},
		})
	}
	for _, contentPart := range part.ContentParts {
		block, err := anthropicToolResultContent(contentPart)
		if err != nil {
			return anthropic.ContentBlockParamUnion{}, fmt.Errorf(
				"tool result %q: %w",
				part.CallID,
				err,
			)
		}
		content = append(content, block)
	}
	toolResult := anthropic.ToolResultBlockParam{
		ToolUseID: part.CallID,
		Content:   content,
		IsError:   anthropic.Bool(part.IsError),
	}
	return anthropic.ContentBlockParamUnion{OfToolResult: &toolResult}, nil
}

// anthropicToolResultContent 把工具结果中的图片或文档转换为可回传内容块。
func anthropicToolResultContent(
	part convmessage.ContentPart,
) (anthropic.ToolResultBlockParamContentUnion, error) {
	switch value := part.(type) {
	case convmessage.ImagePart:
		source, err := anthropicImageSource(value.URL)
		if err != nil {
			return anthropic.ToolResultBlockParamContentUnion{}, err
		}
		image := anthropic.ImageBlockParam{
			Source: source,
		}
		return anthropic.ToolResultBlockParamContentUnion{
			OfImage: &image,
		}, nil
	case *convmessage.ImagePart:
		if value == nil {
			return anthropic.ToolResultBlockParamContentUnion{}, fmt.Errorf(
				"tool result contains a nil image part",
			)
		}
		return anthropicToolResultContent(*value)
	case convmessage.DocumentPart:
		document, err := anthropicDocumentParam(value)
		if err != nil {
			return anthropic.ToolResultBlockParamContentUnion{}, err
		}
		return anthropic.ToolResultBlockParamContentUnion{
			OfDocument: document,
		}, nil
	case *convmessage.DocumentPart:
		if value == nil {
			return anthropic.ToolResultBlockParamContentUnion{}, fmt.Errorf(
				"tool result contains a nil document part",
			)
		}
		return anthropicToolResultContent(*value)
	default:
		return anthropic.ToolResultBlockParamContentUnion{}, fmt.Errorf(
			"unsupported tool result content part %T",
			part,
		)
	}
}

// anthropicToolUseBlock 把领域工具调用转换为 Anthropic 工具使用块。
func anthropicToolUseBlock(part convmessage.ToolCallPart) (anthropic.ContentBlockParamUnion, error) {
	input, err := decodeJSONValue(part.Arguments)
	if err != nil {
		return anthropic.ContentBlockParamUnion{}, fmt.Errorf("tool call %q arguments: %w", part.CallID, err)
	}
	return anthropic.NewToolUseBlock(part.CallID, input, part.Name), nil
}

// anthropicReasoningBlock 从提供商原始数据恢复 Anthropic 推理块。
func anthropicReasoningBlock(part convmessage.ReasoningPart) (*anthropic.ContentBlockParamUnion, error) {
	if part.Provider != "" && part.Provider != "anthropic" {
		return nil, nil
	}
	if len(part.ProviderData) == 0 {
		return nil, nil
	}

	var raw struct {
		// Type 是 Anthropic 推理块类型。
		Type string `json:"type"`
		// Thinking 是思考文本。
		Thinking string `json:"thinking"`
		// Signature 是思考文本的签名。
		Signature string `json:"signature"`
		// Data 是脱敏思考块的数据。
		Data string `json:"data"`
	}
	if err := json.Unmarshal(part.ProviderData, &raw); err != nil {
		return nil, fmt.Errorf("anthropic reasoning data: %w", err)
	}

	var block anthropic.ContentBlockParamUnion
	switch raw.Type {
	case "thinking":
		block = anthropic.NewThinkingBlock(raw.Signature, raw.Thinking)
	case "redacted_thinking":
		block = anthropic.NewRedactedThinkingBlock(raw.Data)
	default:
		return nil, fmt.Errorf("unsupported anthropic reasoning block type %q", raw.Type)
	}
	return &block, nil
}

// anthropicOutput 把 Anthropic 输出块解码为领域内容分段；只有正常请求工具时
// 才解析工具调用。
func anthropicOutput(
	blocks []anthropic.ContentBlockUnion,
	stopReason agentmodel.LLMStopReason,
) ([]convmessage.ContentPart, agentmodel.LLMStopReason, error) {
	parts := make([]convmessage.ContentPart, 0, len(blocks))
	webSearchIndex := make(map[string]int)
	invalidToolCalls := false
	for _, item := range blocks {
		switch block := item.AsAny().(type) {
		case anthropic.TextBlock:
			parts = append(parts, convmessage.TextPart{Text: block.Text})
		case anthropic.ToolUseBlock:
			if stopReason != agentmodel.LLMStopReasonToolCalls {
				continue
			}
			if invalidToolCalls {
				continue
			}
			input, err := decodeJSONObject(block.Input)
			if err != nil {
				invalidToolCalls = true
				continue
			}
			encodedInput, err := json.Marshal(input)
			if err != nil {
				invalidToolCalls = true
				continue
			}
			parts = append(parts, convmessage.ToolCallPart{
				CallID:    block.ID,
				Name:      block.Name,
				Arguments: encodedInput,
			})
		case anthropic.ServerToolUseBlock:
			if string(block.Name) != "web_search" {
				continue
			}
			part := convmessage.WebSearchPart{
				CallID:   block.ID,
				Query:    anthropicServerToolUseQuery(block.Input),
				Provider: "anthropic",
			}
			webSearchIndex[part.CallID] = len(parts)
			parts = append(parts, part)
		case anthropic.WebSearchToolResultBlock:
			results := anthropicWebSearchResults(block)
			if index, ok := webSearchIndex[block.ToolUseID]; ok {
				existing, _ := parts[index].(convmessage.WebSearchPart)
				existing.Results = results
				existing.Status = anthropicWebSearchStatus(block, results)
				parts[index] = existing
				continue
			}
			parts = append(parts, convmessage.WebSearchPart{
				CallID:   block.ToolUseID,
				Status:   anthropicWebSearchStatus(block, results),
				Results:  results,
				Provider: "anthropic",
			})
		case anthropic.ThinkingBlock:
			parts = append(parts, convmessage.ReasoningPart{
				Content:      block.Thinking,
				Provider:     "anthropic",
				ProviderData: append(json.RawMessage(nil), item.RawJSON()...),
			})
		case anthropic.RedactedThinkingBlock:
			parts = append(parts, convmessage.ReasoningPart{
				Provider:     "anthropic",
				ProviderData: append(json.RawMessage(nil), item.RawJSON()...),
			})
		default:
			return nil, "", fmt.Errorf("unsupported content block type %q", item.Type)
		}
	}
	if invalidToolCalls {
		return withoutToolCalls(parts), agentmodel.LLMStopReasonInvalidOutput, nil
	}
	return parts, stopReason, nil
}

// anthropicServerToolUseQuery 从服务端工具输入中提取搜索查询。
func anthropicServerToolUseQuery(input any) string {
	values, ok := input.(map[string]any)
	if !ok {
		return ""
	}
	query, _ := values["query"].(string)
	return query
}

// anthropicWebSearchResults 归一化服务端搜索返回的结果块。
func anthropicWebSearchResults(
	block anthropic.WebSearchToolResultBlock,
) []convmessage.WebSearchResult {
	blocks := block.Content.OfWebSearchResultBlockArray
	results := make([]convmessage.WebSearchResult, 0, len(blocks))
	for _, item := range blocks {
		if item.URL == "" {
			continue
		}
		results = append(results, convmessage.WebSearchResult{
			URL:     item.URL,
			Title:   item.Title,
			PageAge: item.PageAge,
		})
	}
	return results
}

// anthropicWebSearchStatus 返回搜索结果的完成状态或错误码。
func anthropicWebSearchStatus(
	block anthropic.WebSearchToolResultBlock,
	results []convmessage.WebSearchResult,
) string {
	if len(results) > 0 {
		return "completed"
	}
	if block.Content.ErrorCode != "" {
		return string(block.Content.ErrorCode)
	}
	return "completed"
}

// anthropicStopReason 把 Anthropic 停止原因映射为领域停止原因。
func anthropicStopReason(reason string) agentmodel.LLMStopReason {
	switch reason {
	case "end_turn":
		return agentmodel.LLMStopReasonEndTurn
	case "tool_use":
		return agentmodel.LLMStopReasonToolCalls
	case "max_tokens":
		return agentmodel.LLMStopReasonMaxTokens
	case "stop_sequence":
		return agentmodel.LLMStopReasonStopSequence
	case "refusal":
		return agentmodel.LLMStopReasonRefusal
	case "pause_turn":
		return agentmodel.LLMStopReasonPause
	default:
		return agentmodel.LLMStopReasonOther
	}
}

// anthropicAPIVersion 是 Anthropic 模型列表要求的协议版本，与官方 SDK 一致。
const anthropicAPIVersion = "2023-06-01"

// ListModels 列出 Anthropic 账号可用的模型标识。
//
// 已经退休的模型不再接受推理请求，直接从候选里去掉；已弃用的模型仍然可用，
// 保留在列表中供用户选择。
func (client *Anthropic) ListModels(ctx context.Context) ([]string, error) {
	ids := make([]string, 0, 32)
	pager := client.client.Models.ListAutoPaging(ctx, anthropic.ModelListParams{})
	for pager.Next() {
		model := pager.Current()
		if model.Lifecycle == anthropic.ModelInfoLifecycleRetired {
			continue
		}
		ids = append(ids, model.ID)
		if len(ids) >= modelListMax {
			break
		}
	}
	if err := pager.Err(); err != nil {
		return nil, fmt.Errorf("anthropic: list models: %w", err)
	}
	return filterChatModels(ids), nil
}

// ModelContextWindows 读取 Anthropic 兼容网关上报的上下文窗口。
//
// 官方接口不返回窗口，此时由内置模型表兜底；自定义网关则按 Anthropic 的鉴权
// 头请求，和会话请求走同一套凭据。
func (client *Anthropic) ModelContextWindows(ctx context.Context) (map[string]int, error) {
	return modelWindowsFromGateway(ctx, func(request *http.Request) {
		if key := strings.TrimSpace(config.Default.LLM.APIKey); key != "" {
			request.Header.Set("x-api-key", key)
		}
		request.Header.Set("anthropic-version", anthropicAPIVersion)
	})
}

// 确保 Anthropic 实现了模型目录能力。
var _ modelCatalog = (*Anthropic)(nil)
