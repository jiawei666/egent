package llm

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/openai/openai-go/v3"
	"github.com/openai/openai-go/v3/option"
	"github.com/openai/openai-go/v3/packages/param"
	"github.com/openai/openai-go/v3/responses"
	"github.com/openai/openai-go/v3/shared"

	"github.com/jiawei666/egent/application/model"
	"github.com/jiawei666/egent/config"
	agentmodel "github.com/jiawei666/egent/domain/agent/model"
	agenttool "github.com/jiawei666/egent/domain/agent/tool"
	convmessage "github.com/jiawei666/egent/domain/conversation/message"
	"github.com/jiawei666/egent/domain/conversation/modelcontext"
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
var _ model.LLM = (*OpenAI)(nil)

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
func (client *OpenAI) Generate(ctx context.Context, request agentmodel.LLMRequest) (out model.LLMResponse, err error) {
	params, err := client.params(request)
	if err != nil {
		return model.LLMResponse{}, err
	}

	capture := requestCapture{enabled: request.CaptureRawRequest}
	defer capture.attach(&out)
	response, err := client.client.Responses.New(ctx, params, option.WithMiddleware(capture.record))
	if err != nil {
		requestErr := fmt.Errorf("openai: generate response: %w", err)
		return model.LLMResponse{}, classifyLLMRequestError(
			ctx,
			requestErr,
			openAIStatusCode(err),
		)
	}
	result, err := openAIDomainResponse(response, client.location)
	if err != nil {
		return model.LLMResponse{}, err
	}
	if !hasAnswerParts(result.Message.Parts) &&
		result.StopReason != agentmodel.LLMStopReasonMaxTokens {
		return model.LLMResponse{}, emptyAnswerError("openai", response.ID)
	}
	return result, nil
}

// Stream 执行 Responses 流式请求并转发文本与推理增量。
//
// 按协议，response.completed 携带的完整响应才是最终结果，但部分网关会在收尾
// 事件里丢掉 output。这里同时累积流内的输出项与已转发文本，只在最终响应没有
// 可交付内容时用它补齐，避免已经流出的正文和工具调用被整轮丢弃。
func (client *OpenAI) Stream(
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
	stream := client.client.Responses.NewStreaming(ctx, params, option.WithMiddleware(capture.record))
	defer stream.Close()

	var final *responses.Response
	streamed := newOpenAIStreamResult()
	for stream.Next() {
		event := stream.Current()
		switch value := event.AsAny().(type) {
		case responses.ResponseTextDeltaEvent:
			if err := emitOpenAIDelta(onDelta, agentmodel.LLMDelta{Text: value.Delta}); err != nil {
				return model.LLMResponse{}, err
			}
			streamed.addText(value.Delta)
		case responses.ResponseReasoningSummaryTextDeltaEvent:
			if err := emitOpenAIDelta(
				onDelta,
				agentmodel.LLMDelta{ReasoningSummary: value.Delta},
			); err != nil {
				return model.LLMResponse{}, err
			}
		case responses.ResponseReasoningTextDeltaEvent:
			if err := emitOpenAIDelta(onDelta, agentmodel.LLMDelta{Reasoning: value.Delta}); err != nil {
				return model.LLMResponse{}, err
			}
		case responses.ResponseOutputItemDoneEvent:
			streamed.addItem(value.OutputIndex, value.Item)
		case responses.ResponseCompletedEvent:
			response := value.Response
			final = &response
		case responses.ResponseIncompleteEvent:
			response := value.Response
			final = &response
		case responses.ResponseFailedEvent:
			if err := openAIResponseError(value.Response); err != nil {
				return model.LLMResponse{}, err
			}
			return model.LLMResponse{}, markRetryableLLMError(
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
			return model.LLMResponse{}, streamErr
		}
	}
	if err := stream.Err(); err != nil {
		requestErr := fmt.Errorf("openai: stream response: %w", err)
		return model.LLMResponse{}, classifyLLMRequestError(
			ctx,
			requestErr,
			openAIStatusCode(err),
		)
	}
	if final == nil {
		return model.LLMResponse{}, markRetryableLLMError(fmt.Errorf(
			"openai: stream ended before response.completed",
		))
	}
	if err := openAIResponseError(*final); err != nil {
		return model.LLMResponse{}, err
	}

	response := *final
	if len(response.Output) == 0 {
		response.Output = streamed.items()
	}
	result, err := openAIDomainResponse(&response, client.location)
	if err != nil {
		return model.LLMResponse{}, err
	}
	if !hasAnswerParts(result.Message.Parts) {
		if text := streamed.textValue(); text != "" {
			result.Message.Parts = append(
				result.Message.Parts,
				convmessage.TextPart{Text: text},
			)
		}
	}
	// 截断（max_tokens）保留原有处理：由 Agent 注入运行时反馈。
	if !hasAnswerParts(result.Message.Parts) &&
		result.StopReason != agentmodel.LLMStopReasonMaxTokens {
		return model.LLMResponse{}, emptyAnswerError("openai", response.ID)
	}
	return result, nil
}

// openAIStreamResult 累积流式输出，用于最终响应缺少输出时补齐内容。
type openAIStreamResult struct {
	// itemsByIndex 按输出序号保存 response.output_item.done 给出的完整输出项。
	itemsByIndex map[int64]responses.ResponseOutputItemUnion
	// text 保存已经转发给调用方的文本增量。
	text strings.Builder
}

// newOpenAIStreamResult 创建流式输出累积器。
func newOpenAIStreamResult() *openAIStreamResult {
	return &openAIStreamResult{
		itemsByIndex: make(map[int64]responses.ResponseOutputItemUnion),
	}
}

// addText 追加一段已经转发的文本增量。
func (result *openAIStreamResult) addText(delta string) {
	result.text.WriteString(delta)
}

// addItem 记录一个已完成的输出项。
func (result *openAIStreamResult) addItem(
	index int64,
	item responses.ResponseOutputItemUnion,
) {
	result.itemsByIndex[index] = item
}

// items 按输出序号返回累积到的输出项，保持与模型输出一致的原顺序。
func (result *openAIStreamResult) items() []responses.ResponseOutputItemUnion {
	if len(result.itemsByIndex) == 0 {
		return nil
	}
	indexes := make([]int64, 0, len(result.itemsByIndex))
	for index := range result.itemsByIndex {
		indexes = append(indexes, index)
	}
	sort.Slice(indexes, func(left, right int) bool {
		return indexes[left] < indexes[right]
	})
	items := make([]responses.ResponseOutputItemUnion, 0, len(indexes))
	for _, index := range indexes {
		items = append(items, result.itemsByIndex[index])
	}
	return items
}

// textValue 返回累积到的完整文本。
func (result *openAIStreamResult) textValue() string {
	return result.text.String()
}

// params 把领域请求转换为 OpenAI Responses 参数。
func (client *OpenAI) params(request agentmodel.LLMRequest) (responses.ResponseNewParams, error) {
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
func emitOpenAIDelta(onDelta model.LLMStreamHandler, delta agentmodel.LLMDelta) error {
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
) (model.LLMResponse, error) {
	if response == nil {
		return model.LLMResponse{}, fmt.Errorf("openai: response is nil")
	}
	stopReason := openAIStopReason(response)
	parts, stopReason, err := openAIOutput(response, stopReason)
	if err != nil {
		return model.LLMResponse{}, fmt.Errorf("openai: decode output: %w", err)
	}
	usage := modelcontext.LLMUsage{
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

	return model.LLMResponse{
		ID: response.ID,
		Message: convmessage.Message{
			ID:        response.ID,
			Role:      convmessage.RoleAssistant,
			Parts:     parts,
			CreatedAt: createdAt,
		},
		StopReason: stopReason,
		Usage:      usage,
	}, nil
}

// openAITools 把领域工具定义转换为 OpenAI 函数工具参数。
func openAITools(definitions []agenttool.ToolDefinition) ([]responses.ToolUnionParam, error) {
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
	messages []convmessage.Message,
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
		if message.Role == convmessage.RoleTool {
			for _, part := range message.Parts {
				item, err := openAIToolResultItem(part)
				if err != nil {
					return nil, fmt.Errorf("message %q: %w", message.ID, err)
				}
				input = append(input, item)
			}
			continue
		}

		var text strings.Builder
		content := make([]responses.ResponseInputContentUnionParam, 0, len(message.Parts))
		flushText := func() {
			if text.Len() == 0 {
				return
			}
			content = append(
				content,
				responses.ResponseInputContentParamOfInputText(text.String()),
			)
			text.Reset()
		}
		flushMessage := func() {
			flushText()
			if len(content) == 0 {
				return
			}
			role := responses.EasyInputMessageRole(message.Role)
			if len(content) == 1 && content[0].OfInputText != nil {
				input = append(
					input,
					responses.ResponseInputItemParamOfMessage(
						content[0].OfInputText.Text,
						role,
					),
				)
			} else {
				input = append(
					input,
					responses.ResponseInputItemParamOfMessage(
						responses.ResponseInputMessageContentListParam(content),
						role,
					),
				)
			}
			content = nil
		}

		for _, part := range message.Parts {
			switch value := part.(type) {
			case convmessage.TextPart:
				text.WriteString(value.Text)
			case *convmessage.TextPart:
				if value == nil {
					return nil, fmt.Errorf("message %q contains a nil text part", message.ID)
				}
				text.WriteString(value.Text)
			case convmessage.ImagePart:
				if message.Role != convmessage.RoleUser {
					return nil, fmt.Errorf("message %q has an image part with role %q", message.ID, message.Role)
				}
				flushText()
				image, err := openAIInputImage(value)
				if err != nil {
					return nil, fmt.Errorf("message %q: %w", message.ID, err)
				}
				content = append(content, image)
			case *convmessage.ImagePart:
				if value == nil {
					return nil, fmt.Errorf("message %q contains a nil image part", message.ID)
				}
				if message.Role != convmessage.RoleUser {
					return nil, fmt.Errorf("message %q has an image part with role %q", message.ID, message.Role)
				}
				flushText()
				image, err := openAIInputImage(*value)
				if err != nil {
					return nil, fmt.Errorf("message %q: %w", message.ID, err)
				}
				content = append(content, image)
			case convmessage.DocumentPart:
				if message.Role != convmessage.RoleUser {
					return nil, fmt.Errorf("message %q has a document part with role %q", message.ID, message.Role)
				}
				flushText()
				document, err := openAIInputDocument(value)
				if err != nil {
					return nil, fmt.Errorf("message %q: %w", message.ID, err)
				}
				content = append(content, document)
			case *convmessage.DocumentPart:
				if value == nil {
					return nil, fmt.Errorf("message %q contains a nil document part", message.ID)
				}
				if message.Role != convmessage.RoleUser {
					return nil, fmt.Errorf("message %q has a document part with role %q", message.ID, message.Role)
				}
				flushText()
				document, err := openAIInputDocument(*value)
				if err != nil {
					return nil, fmt.Errorf("message %q: %w", message.ID, err)
				}
				content = append(content, document)
			default:
				flushMessage()
				switch value := part.(type) {
				case convmessage.ToolCallPart:
					if message.Role != convmessage.RoleAssistant {
						return nil, fmt.Errorf("message %q has a tool call with role %q", message.ID, message.Role)
					}
					item, err := openAIToolCallItem(value)
					if err != nil {
						return nil, fmt.Errorf("message %q: %w", message.ID, err)
					}
					input = append(input, item)
				case *convmessage.ToolCallPart:
					if value == nil {
						return nil, fmt.Errorf("message %q contains a nil tool call part", message.ID)
					}
					if message.Role != convmessage.RoleAssistant {
						return nil, fmt.Errorf("message %q has a tool call with role %q", message.ID, message.Role)
					}
					item, err := openAIToolCallItem(*value)
					if err != nil {
						return nil, fmt.Errorf("message %q: %w", message.ID, err)
					}
					input = append(input, item)
				case convmessage.ToolResultPart:
					return nil, fmt.Errorf("message %q has a tool result outside a tool message", message.ID)
				case *convmessage.ToolResultPart:
					if value == nil {
						return nil, fmt.Errorf("message %q contains a nil tool result part", message.ID)
					}
					return nil, fmt.Errorf("message %q has a tool result outside a tool message", message.ID)
				case convmessage.ReasoningPart:
					item, err := openAIReasoningItem(value)
					if err != nil {
						return nil, fmt.Errorf("message %q: %w", message.ID, err)
					}
					if item != nil {
						input = append(input, *item)
					}
				case *convmessage.ReasoningPart:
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
				case convmessage.WebSearchPart, *convmessage.WebSearchPart:
					// 服务端搜索已由提供商完成，回传时跳过，避免跨轮重复搜索。
				case nil:
					return nil, fmt.Errorf("message %q contains a nil content part", message.ID)
				default:
					return nil, fmt.Errorf("message %q contains unsupported content part %T", message.ID, part)
				}
			}
		}
		flushMessage()
	}
	return input, nil
}

// openAIInputImage 把领域图片 URL 转换为 Responses 图片输入内容。
func openAIInputImage(
	part convmessage.ImagePart,
) (responses.ResponseInputContentUnionParam, error) {
	if strings.TrimSpace(part.URL) == "" {
		return responses.ResponseInputContentUnionParam{},
			fmt.Errorf("image part has no url")
	}
	image := responses.ResponseInputImageParam{
		Detail:   responses.ResponseInputImageDetailAuto,
		ImageURL: param.NewOpt(part.URL),
	}
	return responses.ResponseInputContentUnionParam{OfInputImage: &image}, nil
}

// openAIInputDocument 把领域文档转换为 Responses 文件输入内容。
func openAIInputDocument(
	part convmessage.DocumentPart,
) (responses.ResponseInputContentUnionParam, error) {
	file, err := openAIFileParam(part)
	if err != nil {
		return responses.ResponseInputContentUnionParam{}, err
	}
	return responses.ResponseInputContentUnionParam{OfInputFile: &file}, nil
}

// openAIFileParam 把领域文档转换为 Responses 输入文件参数。
func openAIFileParam(part convmessage.DocumentPart) (responses.ResponseInputFileParam, error) {
	var file responses.ResponseInputFileParam
	if part.Base64Data != "" {
		if _, err := base64.StdEncoding.DecodeString(part.Base64Data); err != nil {
			return responses.ResponseInputFileParam{}, fmt.Errorf("decode document base64 data: %w", err)
		}
		file.FileData = param.NewOpt(part.Base64Data)
	} else if part.URL != "" {
		file.FileURL = param.NewOpt(part.URL)
	} else {
		return responses.ResponseInputFileParam{}, fmt.Errorf("document part has no data or url")
	}
	if part.FileName != "" {
		file.Filename = param.NewOpt(part.FileName)
	}
	return file, nil
}

// openAIToolResultItem 把工具结果及其附件转换为函数输出项。
func openAIToolResultItem(
	part convmessage.ContentPart,
) (responses.ResponseInputItemUnionParam, error) {
	var result convmessage.ToolResultPart
	switch value := part.(type) {
	case convmessage.ToolResultPart:
		result = value
	case *convmessage.ToolResultPart:
		if value == nil {
			return responses.ResponseInputItemUnionParam{}, fmt.Errorf("contains a nil tool result part")
		}
		result = *value
	default:
		return responses.ResponseInputItemUnionParam{}, fmt.Errorf(
			"contains unsupported tool message part %T",
			part,
		)
	}
	if len(result.ContentParts) == 0 {
		return responses.ResponseInputItemParamOfFunctionCallOutput(
			result.CallID,
			result.Content,
		), nil
	}

	output := make(
		responses.ResponseFunctionCallOutputItemListParam,
		0,
		len(result.ContentParts)+1,
	)
	if result.Content != "" {
		output = append(
			output,
			responses.ResponseFunctionCallOutputItemParamOfInputText(result.Content),
		)
	}
	for _, contentPart := range result.ContentParts {
		item, err := openAIToolResultContent(contentPart)
		if err != nil {
			return responses.ResponseInputItemUnionParam{}, fmt.Errorf(
				"tool result %q: %w",
				result.CallID,
				err,
			)
		}
		output = append(output, item)
	}
	if len(output) == 0 {
		return responses.ResponseInputItemParamOfFunctionCallOutput(
			result.CallID,
			result.Content,
		), nil
	}
	return responses.ResponseInputItemParamOfFunctionCallOutput(
		result.CallID,
		output,
	), nil
}

// openAIToolResultContent 把工具结果附带的图片或文档转换为函数输出内容。
func openAIToolResultContent(
	part convmessage.ContentPart,
) (responses.ResponseFunctionCallOutputItemUnionParam, error) {
	switch value := part.(type) {
	case convmessage.ImagePart:
		if strings.TrimSpace(value.URL) == "" {
			return responses.ResponseFunctionCallOutputItemUnionParam{},
				fmt.Errorf("tool result image part has no url")
		}
		image := responses.ResponseInputImageContentParam{
			Detail:   responses.ResponseInputImageContentDetailAuto,
			ImageURL: param.NewOpt(value.URL),
		}
		return responses.ResponseFunctionCallOutputItemUnionParam{
			OfInputImage: &image,
		}, nil
	case *convmessage.ImagePart:
		if value == nil {
			return responses.ResponseFunctionCallOutputItemUnionParam{}, fmt.Errorf(
				"tool result contains a nil image part",
			)
		}
		return openAIToolResultContent(*value)
	case convmessage.DocumentPart:
		file, err := openAIToolResultFile(value)
		if err != nil {
			return responses.ResponseFunctionCallOutputItemUnionParam{}, err
		}
		return responses.ResponseFunctionCallOutputItemUnionParam{
			OfInputFile: &file,
		}, nil
	case *convmessage.DocumentPart:
		if value == nil {
			return responses.ResponseFunctionCallOutputItemUnionParam{}, fmt.Errorf(
				"tool result contains a nil document part",
			)
		}
		return openAIToolResultContent(*value)
	default:
		return responses.ResponseFunctionCallOutputItemUnionParam{}, fmt.Errorf(
			"unsupported tool result content part %T",
			part,
		)
	}
}

// openAIToolResultFile 把领域文档转换为函数输出中的文件内容。
func openAIToolResultFile(
	part convmessage.DocumentPart,
) (responses.ResponseInputFileContentParam, error) {
	var file responses.ResponseInputFileContentParam
	if part.Base64Data != "" {
		if _, err := base64.StdEncoding.DecodeString(part.Base64Data); err != nil {
			return responses.ResponseInputFileContentParam{},
				fmt.Errorf("decode document base64 data: %w", err)
		}
		file.FileData = param.NewOpt(part.Base64Data)
	} else if part.URL != "" {
		file.FileURL = param.NewOpt(part.URL)
	} else {
		return responses.ResponseInputFileContentParam{},
			fmt.Errorf("tool result document part has no data or url")
	}
	if part.FileName != "" {
		file.Filename = param.NewOpt(part.FileName)
	}
	return file, nil
}

// openAIToolCallItem 把领域工具调用转换为 OpenAI 函数调用输入项。
func openAIToolCallItem(part convmessage.ToolCallPart) (responses.ResponseInputItemUnionParam, error) {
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
func openAIReasoningItem(part convmessage.ReasoningPart) (*responses.ResponseInputItemUnionParam, error) {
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
func openAIStopReason(response *responses.Response) agentmodel.LLMStopReason {
	if response.JSON.IncompleteDetails.Valid() {
		switch response.IncompleteDetails.Reason {
		case "max_output_tokens":
			return agentmodel.LLMStopReasonMaxTokens
		case "content_filter":
			return agentmodel.LLMStopReasonRefusal
		default:
			return agentmodel.LLMStopReasonOther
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
		return agentmodel.LLMStopReasonToolCalls
	case hasRefusal:
		return agentmodel.LLMStopReasonRefusal
	default:
		return agentmodel.LLMStopReasonEndTurn
	}
}

// openAIOutput 解码 OpenAI 输出项；只有正常请求工具时才解析工具参数。
func openAIOutput(
	response *responses.Response,
	stopReason agentmodel.LLMStopReason,
) ([]convmessage.ContentPart, agentmodel.LLMStopReason, error) {
	parts := make([]convmessage.ContentPart, 0, len(response.Output))
	invalidToolCalls := false

	for _, item := range response.Output {
		switch value := item.AsAny().(type) {
		case responses.ResponseOutputMessage:
			for _, content := range value.Content {
				switch block := content.AsAny().(type) {
				case responses.ResponseOutputText:
					if block.Text != "" {
						parts = append(parts, convmessage.TextPart{Text: block.Text})
					}
				case responses.ResponseOutputRefusal:
					if block.Refusal != "" {
						parts = append(parts, convmessage.TextPart{Text: block.Refusal})
					}
				default:
					return nil, "", fmt.Errorf(
						"unsupported message content type %q",
						content.Type,
					)
				}
			}
		case responses.ResponseFunctionToolCall:
			if stopReason != agentmodel.LLMStopReasonToolCalls {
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
			parts = append(parts, convmessage.ToolCallPart{
				CallID:    value.CallID,
				Name:      value.Name,
				Arguments: encodedArguments,
			})
		case responses.ResponseReasoningItem:
			parts = append(parts, convmessage.ReasoningPart{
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
		return withoutToolCalls(parts), agentmodel.LLMStopReasonInvalidOutput, nil
	}
	return parts, stopReason, nil
}

// openAIWebSearchPart 把 Responses API 的服务端搜索项转换为领域分段。
func openAIWebSearchPart(
	item responses.ResponseFunctionWebSearch,
) convmessage.WebSearchPart {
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
	results := make([]convmessage.WebSearchResult, 0, len(item.Action.Sources))
	for _, source := range item.Action.Sources {
		if source.URL == "" {
			continue
		}
		results = append(results, convmessage.WebSearchResult{URL: source.URL})
	}
	return convmessage.WebSearchPart{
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

// ListModels 列出 OpenAI 账号可用的模型标识。
func (client *OpenAI) ListModels(ctx context.Context) ([]string, error) {
	ids := make([]string, 0, 64)
	pager := client.client.Models.ListAutoPaging(ctx)
	for pager.Next() {
		ids = append(ids, pager.Current().ID)
		if len(ids) >= modelListMax {
			break
		}
	}
	if err := pager.Err(); err != nil {
		return nil, fmt.Errorf("openai: list models: %w", err)
	}
	return filterChatModels(ids), nil
}

// 确保 OpenAI 实现了模型目录能力。
var _ modelCatalog = (*OpenAI)(nil)

// ModelContextWindows 读取网关在模型列表里上报的上下文窗口。
func (client *OpenAI) ModelContextWindows(ctx context.Context) (map[string]int, error) {
	return modelWindowsFromGateway(ctx, func(request *http.Request) {
		if key := strings.TrimSpace(config.Default.LLM.APIKey); key != "" {
			request.Header.Set("Authorization", "Bearer "+key)
		}
	})
}
