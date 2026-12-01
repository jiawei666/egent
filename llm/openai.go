package llm

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jiawei666/egent/config"
	"github.com/jiawei666/egent/domain"
	"github.com/openai/openai-go/v3"
	"github.com/openai/openai-go/v3/option"
	"github.com/openai/openai-go/v3/responses"
	"github.com/openai/openai-go/v3/shared"
)

// OpenAI 使用官方 SDK 实现 OpenAI Responses API。
type OpenAI struct {
	// client 是 OpenAI 官方 SDK 客户端。
	client *openai.Client
	// model 是请求未指定模型时使用的默认模型。
	model string
	// reasoningSummary 是请求模型返回的推理摘要级别；off 表示不请求。
	reasoningSummary string
	// location 是创建消息时间时使用的时区。
	location *time.Location
}

// 确保 OpenAI 实现领域层语言模型接口。
var _ domain.LLM = (*OpenAI)(nil)

// NewOpenAI 使用全局配置创建 OpenAI 模型客户端。
func NewOpenAI() (*OpenAI, error) {
	apiKey := config.Default.LLM.APIKey
	if strings.TrimSpace(apiKey) == "" {
		return nil, fmt.Errorf("openai: API key is required")
	}

	options := []option.RequestOption{
		option.WithAPIKey(apiKey),
		option.WithMaxRetries(0),
	}
	if baseURL := strings.TrimSpace(config.Default.LLM.BaseURL); baseURL != "" {
		options = append(options, option.WithBaseURL(strings.TrimRight(baseURL, "/")))
	}
	client := openai.NewClient(options...)
	return &OpenAI{
		client:           &client,
		model:            config.Default.LLM.Model,
		reasoningSummary: config.Default.LLM.ReasoningSummary,
		location:         config.Default.TimeZone.Location,
	}, nil
}

// Generate 执行一次非流式 Responses 请求。
func (client *OpenAI) Generate(ctx context.Context, request domain.LLMRequest) (domain.LLMResponse, error) {
	params, err := client.params(request)
	if err != nil {
		return domain.LLMResponse{}, err
	}

	response, err := client.client.Responses.New(ctx, params)
	if err != nil {
		requestErr := fmt.Errorf("openai: generate response: %w", err)
		return domain.LLMResponse{}, classifyLLMRequestError(
			ctx,
			requestErr,
			openAIStatusCode(err),
		)
	}
	return openAIDomainResponse(response, client.location)
}

// Stream 执行 Responses 流式请求并转发文本与推理增量。
func (client *OpenAI) Stream(
	ctx context.Context,
	request domain.LLMRequest,
	onDelta domain.LLMStreamHandler,
) (domain.LLMResponse, error) {
	params, err := client.params(request)
	if err != nil {
		return domain.LLMResponse{}, err
	}
	if onDelta == nil {
		onDelta = func(domain.LLMDelta) error { return nil }
	}

	stream := client.client.Responses.NewStreaming(ctx, params)
	defer stream.Close()

	var final *responses.Response
	for stream.Next() {
		event := stream.Current()
		switch value := event.AsAny().(type) {
		case responses.ResponseTextDeltaEvent:
			if err := emitOpenAIDelta(onDelta, domain.LLMDelta{Text: value.Delta}); err != nil {
				return domain.LLMResponse{}, err
			}
		case responses.ResponseReasoningSummaryTextDeltaEvent:
			if err := emitOpenAIDelta(
				onDelta,
				domain.LLMDelta{ReasoningSummary: value.Delta},
			); err != nil {
				return domain.LLMResponse{}, err
			}
		case responses.ResponseReasoningTextDeltaEvent:
			if err := emitOpenAIDelta(onDelta, domain.LLMDelta{Reasoning: value.Delta}); err != nil {
				return domain.LLMResponse{}, err
			}
		case responses.ResponseCompletedEvent:
			response := value.Response
			final = &response
		case responses.ResponseIncompleteEvent:
			response := value.Response
			final = &response
		case responses.ResponseFailedEvent:
			if err := openAIResponseError(value.Response); err != nil {
				return domain.LLMResponse{}, err
			}
			return domain.LLMResponse{}, markRetryableLLMError(
				fmt.Errorf("openai: response failed"),
			)
		case responses.ResponseErrorEvent:
			streamErr := fmt.Errorf(
				"openai: stream error %s: %s",
				value.Code,
				value.Message,
			)
			if isRetryableOpenAIErrorCode(value.Code) {
				streamErr = markRetryableLLMError(streamErr)
			}
			return domain.LLMResponse{}, streamErr
		}
	}
	if err := stream.Err(); err != nil {
		requestErr := fmt.Errorf("openai: stream response: %w", err)
		return domain.LLMResponse{}, classifyLLMRequestError(
			ctx,
			requestErr,
			openAIStatusCode(err),
		)
	}
	if final == nil {
		return domain.LLMResponse{}, markRetryableLLMError(fmt.Errorf(
			"openai: stream ended before response.completed",
		))
	}
	if err := openAIResponseError(*final); err != nil {
		return domain.LLMResponse{}, err
	}
	return openAIDomainResponse(final, client.location)
}

// params 把领域请求转换为 OpenAI Responses 参数。
func (client *OpenAI) params(request domain.LLMRequest) (responses.ResponseNewParams, error) {
	model := request.Model
	if model == "" {
		model = client.model
	}
	if model == "" {
		return responses.ResponseNewParams{}, fmt.Errorf("openai: model is required")
	}

	input, err := openAIInput(request.RuntimeContext, request.Messages)
	if err != nil {
		return responses.ResponseNewParams{}, fmt.Errorf("openai: build input: %w", err)
	}
	if len(input) == 0 {
		return responses.ResponseNewParams{}, fmt.Errorf("openai: at least one input item is required")
	}
	tools, err := openAITools(request.Tools)
	if err != nil {
		return responses.ResponseNewParams{}, fmt.Errorf("openai: build tools: %w", err)
	}
	if request.WebSearch {
		tools = append(
			tools,
			responses.ToolParamOfWebSearch(responses.WebSearchToolTypeWebSearch),
		)
	}

	params := responses.ResponseNewParams{
		Model: shared.ResponsesModel(model),
		Input: responses.ResponseNewParamsInputUnion{
			OfInputItemList: input,
		},
		Tools: tools,
	}
	if request.WebSearch {
		params.Include = append(
			params.Include,
			responses.ResponseIncludableWebSearchCallActionSources,
		)
	}
	if request.InitialInstruction != "" {
		params.Instructions = openai.String(request.InitialInstruction)
	}
	if summary := client.reasoningSummary; summary != "" && summary != "off" {
		params.Reasoning = shared.ReasoningParam{
			Summary: shared.ReasoningSummary(summary),
		}
	}
	maxTokens := request.MaxTokens
	if maxTokens <= 0 {
		maxTokens = config.Default.LLM.MaxTokens
	}
	if maxTokens > 0 {
		params.MaxOutputTokens = openai.Int(int64(maxTokens))
	}
	return params, nil
}

// emitOpenAIDelta 忽略空增量并包装回调错误。
func emitOpenAIDelta(onDelta domain.LLMStreamHandler, delta domain.LLMDelta) error {
	if delta.Text == "" && delta.Reasoning == "" && delta.ReasoningSummary == "" {
		return nil
	}
	if err := onDelta(delta); err != nil {
		return fmt.Errorf("openai: handle stream delta: %w", err)
	}
	return nil
}

// openAIResponseError 提取 Responses 响应中的结构化错误。
func openAIResponseError(response responses.Response) error {
	if !response.JSON.Error.Valid() {
		return nil
	}
	responseErr := fmt.Errorf(
		"openai: %s: %s",
		response.Error.Code,
		response.Error.Message,
	)
	if isRetryableOpenAIErrorCode(string(response.Error.Code)) {
		return markRetryableLLMError(responseErr)
	}
	return responseErr
}

// isRetryableOpenAIErrorCode 报告 Responses 错误码是否属于临时故障。
func isRetryableOpenAIErrorCode(code string) bool {
	switch code {
	case string(responses.ResponseErrorCodeServerError),
		string(responses.ResponseErrorCodeRateLimitExceeded),
		string(responses.ResponseErrorCodeVectorStoreTimeout):
		return true
	default:
		return false
	}
}

// openAIStatusCode 提取 OpenAI SDK 错误中的 HTTP 状态码。
func openAIStatusCode(err error) int {
	var apiError *openai.Error
	if errors.As(err, &apiError) {
		return apiError.StatusCode
	}
	return 0
}

// openAIDomainResponse 把 OpenAI 完整响应转换为领域响应。
func openAIDomainResponse(
	response *responses.Response,
	location *time.Location,
) (domain.LLMResponse, error) {
	if response == nil {
		return domain.LLMResponse{}, fmt.Errorf("openai: response is nil")
	}
	stopReason := openAIStopReason(response)
	parts, stopReason, err := openAIOutput(response, stopReason)
	if err != nil {
		return domain.LLMResponse{}, fmt.Errorf("openai: decode output: %w", err)
	}
	usage := domain.LLMUsage{
		InputTokens:       int(response.Usage.InputTokens),
		OutputTokens:      int(response.Usage.OutputTokens),
		TotalTokens:       int(response.Usage.TotalTokens),
		CachedInputTokens: int(response.Usage.InputTokensDetails.CachedTokens),
	}
	if usage.TotalTokens == 0 {
		usage.TotalTokens = usage.InputTokens + usage.OutputTokens
	}

	createdAt := time.Now().In(location)
	if response.CreatedAt > 0 {
		createdAt = time.Unix(int64(response.CreatedAt), 0).In(location)
	}

	return domain.LLMResponse{
		ID: response.ID,
		Message: domain.Message{
			ID:        response.ID,
			Role:      domain.RoleAssistant,
			Parts:     parts,
			CreatedAt: createdAt,
		},
		StopReason: stopReason,
		Usage:      usage,
	}, nil
}

// openAITools 把领域工具定义转换为 OpenAI 函数工具参数。
func openAITools(definitions []domain.ToolDefinition) ([]responses.ToolUnionParam, error) {
	tools := make([]responses.ToolUnionParam, 0, len(definitions))
	for _, definition := range definitions {
		if definition.Name == "" {
			return nil, fmt.Errorf("tool name is empty")
		}
		parameters, err := decodeJSONObject(definition.InputSchema)
		if err != nil {
			return nil, fmt.Errorf("tool %q schema: %w", definition.Name, err)
		}
		tool := responses.ToolParamOfFunction(definition.Name, parameters, false)
		if definition.Description != "" {
			tool.OfFunction.Description = openai.String(definition.Description)
		}
		tools = append(tools, tool)
	}
	return tools, nil
}

// openAIInput 把运行时上下文和领域消息转换为 OpenAI Responses 输入项。
func openAIInput(
	runtimeContext string,
	messages []domain.Message,
) (responses.ResponseInputParam, error) {
	input := make(responses.ResponseInputParam, 0, len(messages)+1)
	if runtimeContext != "" {
		input = append(input, responses.ResponseInputItemParamOfMessage(
			runtimeContext,
			responses.EasyInputMessageRoleUser,
		))
	}
	for _, message := range messages {
		if !message.Role.Valid() {
			return nil, fmt.Errorf("message %q has invalid role %q", message.ID, message.Role)
		}

		var text strings.Builder
		flushText := func() error {
			if text.Len() == 0 {
				return nil
			}
			if message.Role == domain.RoleTool {
				return fmt.Errorf("tool message %q contains text instead of a tool result", message.ID)
			}
			role := responses.EasyInputMessageRole(message.Role)
			input = append(input, responses.ResponseInputItemParamOfMessage(text.String(), role))
			text.Reset()
			return nil
		}

		for _, part := range message.Parts {
			switch value := part.(type) {
			case domain.TextPart:
				text.WriteString(value.Text)
			case *domain.TextPart:
				if value == nil {
					return nil, fmt.Errorf("message %q contains a nil text part", message.ID)
				}
				text.WriteString(value.Text)
			default:
				if err := flushText(); err != nil {
					return nil, err
				}
				switch value := part.(type) {
				case domain.ToolCallPart:
					if message.Role != domain.RoleAssistant {
						return nil, fmt.Errorf("message %q has a tool call with role %q", message.ID, message.Role)
					}
					item, err := openAIToolCallItem(value)
					if err != nil {
						return nil, fmt.Errorf("message %q: %w", message.ID, err)
					}
					input = append(input, item)
				case *domain.ToolCallPart:
					if value == nil {
						return nil, fmt.Errorf("message %q contains a nil tool call part", message.ID)
					}
					if message.Role != domain.RoleAssistant {
						return nil, fmt.Errorf("message %q has a tool call with role %q", message.ID, message.Role)
					}
					item, err := openAIToolCallItem(*value)
					if err != nil {
						return nil, fmt.Errorf("message %q: %w", message.ID, err)
					}
					input = append(input, item)
				case domain.ToolResultPart:
					if message.Role != domain.RoleTool {
						return nil, fmt.Errorf("message %q has a tool result with role %q", message.ID, message.Role)
					}
					input = append(input, responses.ResponseInputItemParamOfFunctionCallOutput(
						value.CallID,
						value.Content,
					))
				case *domain.ToolResultPart:
					if value == nil {
						return nil, fmt.Errorf("message %q contains a nil tool result part", message.ID)
					}
					if message.Role != domain.RoleTool {
						return nil, fmt.Errorf("message %q has a tool result with role %q", message.ID, message.Role)
					}
					input = append(input, responses.ResponseInputItemParamOfFunctionCallOutput(
						value.CallID,
						value.Content,
					))
				case domain.ReasoningPart:
					item, err := openAIReasoningItem(value)
					if err != nil {
						return nil, fmt.Errorf("message %q: %w", message.ID, err)
					}
					if item != nil {
						input = append(input, *item)
					}
				case *domain.ReasoningPart:
					if value == nil {
						return nil, fmt.Errorf("message %q contains a nil reasoning part", message.ID)
					}
					item, err := openAIReasoningItem(*value)
					if err != nil {
						return nil, fmt.Errorf("message %q: %w", message.ID, err)
					}
					if item != nil {
						input = append(input, *item)
					}
				case domain.WebSearchPart, *domain.WebSearchPart:
					// 服务端搜索已由提供商完成，回传时跳过，避免跨轮重复搜索。
				case domain.ImagePart, *domain.ImagePart:
					return nil, fmt.Errorf("message %q contains an image asset that has no resolvable content", message.ID)
				case domain.FilePart, *domain.FilePart:
					return nil, fmt.Errorf("message %q contains a file asset that has no resolvable content", message.ID)
				case nil:
					return nil, fmt.Errorf("message %q contains a nil content part", message.ID)
				default:
					return nil, fmt.Errorf("message %q contains unsupported content part %T", message.ID, part)
				}
			}
		}
		if err := flushText(); err != nil {
			return nil, err
		}
	}
	return input, nil
}

// openAIToolCallItem 把领域工具调用转换为 OpenAI 函数调用输入项。
func openAIToolCallItem(part domain.ToolCallPart) (responses.ResponseInputItemUnionParam, error) {
	arguments, err := decodeJSONObject(part.Arguments)
	if err != nil {
		return responses.ResponseInputItemUnionParam{}, fmt.Errorf("tool call %q arguments: %w", part.CallID, err)
	}
	encodedArguments, err := json.Marshal(arguments)
	if err != nil {
		return responses.ResponseInputItemUnionParam{}, err
	}
	return responses.ResponseInputItemParamOfFunctionCall(
		string(encodedArguments),
		part.CallID,
		part.Name,
	), nil
}

// openAIReasoningItem 从提供商原始数据恢复 OpenAI 推理输入项。
func openAIReasoningItem(part domain.ReasoningPart) (*responses.ResponseInputItemUnionParam, error) {
	if part.Provider != "" && part.Provider != "openai" {
		return nil, nil
	}
	if len(part.ProviderData) == 0 {
		return nil, nil
	}

	var reasoning responses.ResponseReasoningItemParam
	if err := json.Unmarshal(part.ProviderData, &reasoning); err != nil {
		return nil, fmt.Errorf("openai reasoning data: %w", err)
	}
	return &responses.ResponseInputItemUnionParam{OfReasoning: &reasoning}, nil
}

// openAIStopReason 根据响应完成状态和输出类型推导停止原因，不解析工具参数。
func openAIStopReason(response *responses.Response) domain.LLMStopReason {
	if response.JSON.IncompleteDetails.Valid() {
		switch response.IncompleteDetails.Reason {
		case "max_output_tokens":
			return domain.LLMStopReasonMaxTokens
		case "content_filter":
			return domain.LLMStopReasonRefusal
		default:
			return domain.LLMStopReasonOther
		}
	}

	hasToolCalls := false
	hasRefusal := false
	for _, item := range response.Output {
		switch value := item.AsAny().(type) {
		case responses.ResponseOutputMessage:
			for _, content := range value.Content {
				if _, ok := content.AsAny().(responses.ResponseOutputRefusal); ok {
					hasRefusal = true
				}
			}
		case responses.ResponseFunctionToolCall:
			hasToolCalls = true
		}
	}

	switch {
	case hasToolCalls:
		return domain.LLMStopReasonToolCalls
	case hasRefusal:
		return domain.LLMStopReasonRefusal
	default:
		return domain.LLMStopReasonEndTurn
	}
}

// openAIOutput 解码 OpenAI 输出项；只有正常请求工具时才解析工具参数。
func openAIOutput(
	response *responses.Response,
	stopReason domain.LLMStopReason,
) ([]domain.ContentPart, domain.LLMStopReason, error) {
	parts := make([]domain.ContentPart, 0, len(response.Output))
	invalidToolCalls := false

	for _, item := range response.Output {
		switch value := item.AsAny().(type) {
		case responses.ResponseOutputMessage:
			for _, content := range value.Content {
				switch block := content.AsAny().(type) {
				case responses.ResponseOutputText:
					if block.Text != "" {
						parts = append(parts, domain.TextPart{Text: block.Text})
					}
				case responses.ResponseOutputRefusal:
					if block.Refusal != "" {
						parts = append(parts, domain.TextPart{Text: block.Refusal})
					}
				default:
					return nil, "", fmt.Errorf(
						"unsupported message content type %q",
						content.Type,
					)
				}
			}
		case responses.ResponseFunctionToolCall:
			if stopReason != domain.LLMStopReasonToolCalls {
				continue
			}
			if invalidToolCalls {
				continue
			}
			arguments, err := decodeJSONObject(json.RawMessage(value.Arguments))
			if err != nil {
				invalidToolCalls = true
				continue
			}
			encodedArguments, err := json.Marshal(arguments)
			if err != nil {
				invalidToolCalls = true
				continue
			}
			parts = append(parts, domain.ToolCallPart{
				CallID:    value.CallID,
				Name:      value.Name,
				Arguments: encodedArguments,
			})
		case responses.ResponseReasoningItem:
			parts = append(parts, domain.ReasoningPart{
				Content:      openAIReasoningText(value),
				Provider:     "openai",
				ProviderData: append(json.RawMessage(nil), item.RawJSON()...),
			})
		case responses.ResponseFunctionWebSearch:
			parts = append(parts, openAIWebSearchPart(value))
		default:
			return nil, "", fmt.Errorf("unsupported output item type %q", item.Type)
		}
	}
	if invalidToolCalls {
		return withoutToolCalls(parts), domain.LLMStopReasonInvalidOutput, nil
	}
	return parts, stopReason, nil
}

// openAIWebSearchPart 把 Responses API 的服务端搜索项转换为领域分段。
func openAIWebSearchPart(
	item responses.ResponseFunctionWebSearch,
) domain.WebSearchPart {
	query := item.Action.Query
	if query == "" && len(item.Action.Queries) > 0 {
		query = item.Action.Queries[0]
	}
	if query == "" {
		query = item.Action.URL
	}
	if query == "" {
		query = item.Action.Pattern
	}
	results := make([]domain.WebSearchResult, 0, len(item.Action.Sources))
	for _, source := range item.Action.Sources {
		if source.URL == "" {
			continue
		}
		results = append(results, domain.WebSearchResult{URL: source.URL})
	}
	return domain.WebSearchPart{
		CallID:   item.ID,
		Query:    query,
		Status:   string(item.Status),
		Results:  results,
		Provider: "openai",
	}
}

// openAIReasoningText 合并推理摘要和正文内容。
func openAIReasoningText(item responses.ResponseReasoningItem) string {
	var values []string
	for _, summary := range item.Summary {
		if summary.Text != "" {
			values = append(values, summary.Text)
		}
	}
	for _, content := range item.Content {
		if content.Text != "" {
			values = append(values, content.Text)
		}
	}
	return strings.Join(values, "\n")
}
