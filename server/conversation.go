package server

import (
	"context"
	"strconv"

	"connectrpc.com/connect"

	agentsession "github.com/jiawei666/egent/domain/agent/session"
	convmessage "github.com/jiawei666/egent/domain/conversation/message"
	egentv2 "github.com/jiawei666/egent/proto/egent/v2"
	"github.com/jiawei666/egent/proto/egent/v2/egentv2connect"
)

// messageSource 是本服务需要的读取能力。
type MessageSource interface {
	// LoadSession 返回会话快照与原始消息。
	LoadSession(context.Context, string) (agentsession.SessionSnapshot, error)
}

// ConversationService 提供只读的会话历史。
//
// 读取的是持久化原始消息，不受压缩影响：压缩只改变模型可见范围，不改变历史。
type ConversationService struct {
	// source 是消息来源。
	source MessageSource
}

// NewConversationService 创建历史服务。
func NewConversationService(source MessageSource) *ConversationService {
	return &ConversationService{source: source}
}

// 满足 Connect 生成的服务接口。
var _ egentv2connect.ConversationServiceHandler = (*ConversationService)(nil)

// ListMessages 按序号升序返回会话消息。
func (s *ConversationService) ListMessages(
	ctx context.Context,
	request *connect.Request[egentv2.ListMessagesRequest],
) (*connect.Response[egentv2.ListMessagesResponse], error) {
	sessionID := request.Msg.GetSessionId()
	if sessionID == "" {
		return nil, invalidArgument("session_id is required")
	}
	size, err := pageSize(request.Msg.GetPage())
	if err != nil {
		return nil, err
	}
	snapshot, err := s.source.LoadSession(ctx, sessionID)
	if err != nil {
		return nil, toConnectError(err)
	}
	after := request.Msg.GetAfterSequence()
	var through uint64
	explicit := false
	// 显式给出上界（含零）时按它截取；缺省时由第一页固定为当前最大序号。
	if bound, ok := request.Msg.GetBound().(*egentv2.ListMessagesRequest_ThroughSequence); ok {
		through = bound.ThroughSequence
		explicit = true
	}
	messages := make([]*egentv2.Message, 0, size)
	for _, message := range snapshot.Messages {
		sequence := uint64(message.Sequence)
		if sequence <= after {
			continue
		}
		if !explicit && through == 0 {
			through = uint64(snapshot.Messages[len(snapshot.Messages)-1].Sequence)
		}
		if sequence > through {
			continue
		}
		if len(messages) >= size {
			break
		}
		messages = append(messages, messageValue(message))
	}
	response := &egentv2.ListMessagesResponse{Messages: messages, ThroughSequence: through}
	// 还有更多时给出续页令牌：客户端把它作为 after_sequence 传回即可。
	if len(messages) == size && len(messages) > 0 {
		response.NextPageToken = strconv.FormatUint(uint64(messages[len(messages)-1].GetSequence()), 10)
	}
	return connect.NewResponse(response), nil
}

// messageValue 把领域消息翻译成协议消息。
func messageValue(message convmessage.Message) *egentv2.Message {
	parts := make([]*egentv2.Part, 0, len(message.Parts))
	for _, part := range message.Parts {
		switch typed := part.(type) {
		case convmessage.TextPart:
			parts = append(parts, &egentv2.Part{Value: &egentv2.Part_Text{Text: typed.Text}})
		case convmessage.ImagePart, convmessage.DocumentPart:
			if file, ok := encodeAttachment(typed); ok {
				parts = append(parts, &egentv2.Part{Value: &egentv2.Part_Attachment{Attachment: file}})
			}
		case convmessage.ToolCallPart:
			parts = append(parts, &egentv2.Part{Value: &egentv2.Part_ToolCall{
				ToolCall: toolCallMessage(typed),
			}})
		}
	}
	return &egentv2.Message{
		Id:           message.ID,
		SessionId:    message.SessionID,
		Sequence:     uint64(message.Sequence),
		TurnId:       message.TurnID,
		StepSequence: uint32(message.StepSeq),
		Role:         roleValue(message.Role),
		Source:       sourceValue(message.Source),
		Parts:        parts,
		CreatedAt:    timestamp(message.CreatedAt),
	}
}

// toolCallMessage 翻译一次工具调用。
//
// 参数原样携带：客户端靠它展示调用的命令与路径，缺失时工具行只剩工具名。
func toolCallMessage(call convmessage.ToolCallPart) *egentv2.ToolCall {
	return &egentv2.ToolCall{
		CallId:        call.CallID,
		Name:          call.Name,
		ArgumentsJson: string(call.Arguments),
	}
}

// roleValue 翻译消息角色。
func roleValue(role convmessage.Role) egentv2.Role {
	switch role {
	case convmessage.RoleUser:
		return egentv2.Role_ROLE_USER
	case convmessage.RoleAssistant:
		return egentv2.Role_ROLE_ASSISTANT
	case convmessage.RoleTool:
		return egentv2.Role_ROLE_TOOL
	case convmessage.RoleSystem:
		return egentv2.Role_ROLE_SYSTEM
	default:
		return egentv2.Role_ROLE_UNSPECIFIED
	}
}

// sourceValue 翻译消息来源。
func sourceValue(source convmessage.MessageSource) *egentv2.Source {
	value := &egentv2.Source{
		ParentTurnId: source.ParentTurnID,
		ChildTurnId:  source.ChildTurnID,
		CompactionId: source.CompactionID,
	}
	switch source.Kind {
	case convmessage.MessageSourceUser:
		value.Kind = egentv2.SourceKind_SOURCE_KIND_USER
	case convmessage.MessageSourceAgent:
		value.Kind = egentv2.SourceKind_SOURCE_KIND_AGENT
	case convmessage.MessageSourceSubagent:
		value.Kind = egentv2.SourceKind_SOURCE_KIND_SUBAGENT
	case convmessage.MessageSourceGoal:
		value.Kind = egentv2.SourceKind_SOURCE_KIND_GOAL
	case convmessage.MessageSourceSkill:
		value.Kind = egentv2.SourceKind_SOURCE_KIND_SKILL
		value.SkillName = source.SkillName
	case convmessage.MessageSourceCompaction:
		value.Kind = egentv2.SourceKind_SOURCE_KIND_COMPACTION
	}
	return value
}
