package server

import (
	"context"
	"errors"
	"strconv"
	"time"

	"connectrpc.com/connect"

	"github.com/jiawei666/egent/application/runtime"
	"github.com/jiawei666/egent/application/turns"
	agentturn "github.com/jiawei666/egent/domain/agent/turn"
	convmessage "github.com/jiawei666/egent/domain/conversation/message"
	egentv2 "github.com/jiawei666/egent/proto/egent/v2"
	"github.com/jiawei666/egent/proto/egent/v2/egentv2connect"
)

// waitPollInterval 是 WaitTurn 轮询终态的间隔。
const waitPollInterval = 20 * time.Millisecond

// turnRuntime 是本服务需要的内核能力。
type TurnRuntime interface {
	// StartTurn 启动一个轮次并返回句柄。
	StartTurn(context.Context, turns.StartTurnRequest) (*runtime.TurnHandle, error)
	// Interject 向运行中的轮次注入输入。
	Interject(context.Context, turns.InterjectRequest) error
	// CancelTurn 取消轮次。
	CancelTurn(context.Context, string) error
	// Todos 返回会话清单。
	Todos(context.Context, string) ([]agentturn.TodoItem, error)
}

// turnRecords 读取持久化的轮次记录。
type TurnRecords interface {
	// GetTurn 按标识读取单条记录。
	GetTurn(context.Context, string) (agentturn.TurnRecord, bool, error)
	// ListTurns 按序号返回会话的轮次记录。
	ListTurns(context.Context, string) ([]agentturn.TurnRecord, error)
}

// SkillExpander 按名称展开会话工作目录中的技能。
type SkillExpander interface {
	// Has 区分未知技能和正文不可用的技能。
	Has(name string) bool
	// Expand 返回点名技能的注入消息。
	Expand(name string) (convmessage.Message, bool)
}

// TurnService 实现轮次相关的协议方法。
//
// 终态既可以等事件流，也可以直接从持久记录读取：客户端断开不影响已接受的轮次。
type TurnService struct {
	// runtime 是内核运行时能力。
	runtime TurnRuntime
	// records 是轮次记录仓储。
	records TurnRecords
	// messages 回读最终消息正文；为空时 final_message 缺席。
	messages MessageSource
	// system 负责在展开技能前复核会话目录的可用性。
	system SystemInfo
	// skillsFor 按会话工作目录解析技能。
	skillsFor func(string) SkillExpander
}

// NewTurnService 创建轮次服务。
//
// system 用于展开技能前复核会话目录；skillsFor 按会话工作目录解析点名技能。
func NewTurnService(
	runtime TurnRuntime,
	records TurnRecords,
	messages MessageSource,
	system SystemInfo,
	skillsFor func(string) SkillExpander,
) *TurnService {
	return &TurnService{
		runtime:   runtime,
		records:   records,
		messages:  messages,
		system:    system,
		skillsFor: skillsFor,
	}
}

// 满足 Connect 生成的服务接口。
var _ egentv2connect.TurnServiceHandler = (*TurnService)(nil)

// StartTurn 接受并启动一个轮次。
func (s *TurnService) StartTurn(
	ctx context.Context,
	request *connect.Request[egentv2.StartTurnRequest],
) (*connect.Response[egentv2.StartTurnResponse], error) {
	sessionID := request.Msg.GetSessionId()
	if sessionID == "" {
		return nil, invalidArgument("session_id is required")
	}
	input, err := s.turnInput(ctx, sessionID, "", request.Msg.GetInputs())
	if err != nil {
		return nil, err
	}
	// 客户端断开不取消已接受的轮次：只有"接受"这一步与请求上下文绑定，
	// 之后的执行必须活在请求之外。
	handle, err := s.runtime.StartTurn(context.WithoutCancel(ctx), turns.StartTurnRequest{
		SessionID: sessionID,
		Input:     input,
		RequestID: request.Msg.GetCommand().GetRequestId(),
	})
	if err != nil {
		return nil, toConnectError(err)
	}
	info := handle.Info()
	// 响应只返回接受凭据：后续状态走 GetTurn 或 WaitTurn。
	return connect.NewResponse(&egentv2.StartTurnResponse{Turn: &egentv2.Turn{
		Id:        info.TurnID,
		SessionId: info.SessionID,
		Sequence:  info.TurnSequence,
		Status:    egentv2.TurnStatus_TURN_STATUS_ACCEPTED,
	}}), nil
}

// GetTurn 返回轮次记录。
func (s *TurnService) GetTurn(
	ctx context.Context,
	request *connect.Request[egentv2.GetTurnRequest],
) (*connect.Response[egentv2.GetTurnResponse], error) {
	record, err := s.turnRecord(ctx, request.Msg.GetTurnId())
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&egentv2.GetTurnResponse{
		Turn:         turnMessage(record),
		FinalMessage: s.finalMessage(ctx, record),
	}), nil
}

// ListTurns 返回会话的轮次记录。
func (s *TurnService) ListTurns(
	ctx context.Context,
	request *connect.Request[egentv2.ListTurnsRequest],
) (*connect.Response[egentv2.ListTurnsResponse], error) {
	sessionID := request.Msg.GetSessionId()
	if sessionID == "" {
		return nil, invalidArgument("session_id is required")
	}
	size, err := pageSize(request.Msg.GetPage())
	if err != nil {
		return nil, err
	}
	records, err := s.records.ListTurns(ctx, sessionID)
	if err != nil {
		return nil, toConnectError(err)
	}
	// 令牌是上一页最后一条的序号；降序翻页只看序号更小的记录。
	before := uint64(0)
	if token := request.Msg.GetPage().GetToken(); token != "" {
		parsed, err := strconv.ParseUint(token, 10, 64)
		if err != nil {
			return nil, invalidArgument("page token is invalid")
		}
		before = parsed
	}
	turns := make([]*egentv2.Turn, 0, size)
	for index := len(records) - 1; index >= 0 && len(turns) < size; index-- {
		record := records[index]
		if before != 0 && record.TurnSequence >= before {
			continue
		}
		turns = append(turns, turnMessage(record))
	}
	response := &egentv2.ListTurnsResponse{Turns: turns}
	if len(turns) == size && len(turns) > 0 {
		response.NextPageToken = strconv.FormatUint(turns[len(turns)-1].GetSequence(), 10)
	}
	return connect.NewResponse(response), nil
}

// WaitTurn 等待轮次到达终态；已结束的轮次立即返回。
func (s *TurnService) WaitTurn(
	ctx context.Context,
	request *connect.Request[egentv2.WaitTurnRequest],
) (*connect.Response[egentv2.WaitTurnResponse], error) {
	turnID := request.Msg.GetTurnId()
	if turnID == "" {
		return nil, invalidArgument("turn_id is required")
	}
	for {
		record, err := s.turnRecord(ctx, turnID)
		if err != nil {
			return nil, err
		}
		if terminalTurnStatus(record.Status) {
			return connect.NewResponse(&egentv2.WaitTurnResponse{
				Turn:         turnMessage(record),
				FinalMessage: s.finalMessage(ctx, record),
			}), nil
		}
		select {
		case <-ctx.Done():
			// 等待到期只结束等待，不改变轮次状态。
			return nil, connect.NewError(connect.CodeDeadlineExceeded, ctx.Err())
		case <-time.After(waitPollInterval):
		}
	}
}

// InjectInput 向运行中的轮次注入输入。
func (s *TurnService) InjectInput(
	ctx context.Context,
	request *connect.Request[egentv2.InjectInputRequest],
) (*connect.Response[egentv2.InjectInputResponse], error) {
	turnID := request.Msg.GetTurnId()
	if turnID == "" {
		return nil, invalidArgument("turn_id is required")
	}
	input, err := s.turnInput(ctx, "", turnID, request.Msg.GetInputs())
	if err != nil {
		return nil, err
	}
	if err := s.runtime.Interject(ctx, turns.InterjectRequest{
		TurnID: turnID,
		Input:  input,
		Target: inboxTarget(request.Msg.GetTarget()),
	}); err != nil {
		return nil, toConnectError(err)
	}
	return connect.NewResponse(&egentv2.InjectInputResponse{}), nil
}

// CancelTurn 取消轮次并返回当时状态。
func (s *TurnService) CancelTurn(
	ctx context.Context,
	request *connect.Request[egentv2.CancelTurnRequest],
) (*connect.Response[egentv2.CancelTurnResponse], error) {
	turnID := request.Msg.GetTurnId()
	if turnID == "" {
		return nil, invalidArgument("turn_id is required")
	}
	if err := s.runtime.CancelTurn(ctx, turnID); err != nil {
		return nil, toConnectError(err)
	}
	record, err := s.turnRecord(ctx, turnID)
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&egentv2.CancelTurnResponse{Turn: turnMessage(record)}), nil
}

// GetTurnPlan 返回会话当前清单。
func (s *TurnService) GetTurnPlan(
	ctx context.Context,
	request *connect.Request[egentv2.GetTurnPlanRequest],
) (*connect.Response[egentv2.GetTurnPlanResponse], error) {
	sessionID := request.Msg.GetSessionId()
	if sessionID == "" {
		return nil, invalidArgument("session_id is required")
	}
	items, err := s.runtime.Todos(ctx, sessionID)
	if err != nil {
		return nil, toConnectError(err)
	}
	response := &egentv2.GetTurnPlanResponse{}
	for _, item := range items {
		response.Items = append(response.Items, &egentv2.TodoItem{
			Text:   item.Text,
			Status: todoStatusValue(item.Status),
		})
	}
	return connect.NewResponse(response), nil
}

// turnRecord 读取一条轮次记录，缺失时返回 NotFound。
func (s *TurnService) turnRecord(ctx context.Context, turnID string) (agentturn.TurnRecord, error) {
	if turnID == "" {
		return agentturn.TurnRecord{}, invalidArgument("turn_id is required")
	}
	record, notFound, err := s.records.GetTurn(ctx, turnID)
	if err != nil {
		return agentturn.TurnRecord{}, toConnectError(err)
	}
	if notFound {
		return agentturn.TurnRecord{}, connect.NewError(connect.CodeNotFound,
			errors.New("turn not found"))
	}
	return record, nil
}

// skillCatalog 仅在客户端点名技能时定位会话，插话的会话由轮次记录确定。
func (s *TurnService) skillCatalog(ctx context.Context, sessionID, turnID string) (SkillExpander, error) {
	if s.skillsFor == nil || s.messages == nil {
		return nil, connect.NewError(connect.CodeUnimplemented, errNotImplemented("skill selection"))
	}
	if sessionID == "" {
		record, err := s.turnRecord(ctx, turnID)
		if err != nil {
			return nil, err
		}
		sessionID = record.SessionID
	}
	snapshot, err := s.messages.LoadSession(ctx, sessionID)
	if err != nil {
		return nil, toConnectError(err)
	}
	directory, err := s.system.directory(snapshot.Session.WorkingDir)
	if err != nil {
		return nil, err
	}
	return s.skillsFor(directory), nil
}

// turnInput 按输入顺序构造用户消息，每条用户消息后追加服务端展开的技能。
func (s *TurnService) turnInput(ctx context.Context, sessionID, turnID string, inputs []*egentv2.UserInput) (agentturn.TurnInput, error) {
	var messages []convmessage.Message
	var catalog SkillExpander
	for _, input := range inputs {
		var parts []convmessage.ContentPart
		var expanded []convmessage.Message
		for _, part := range input.GetParts() {
			switch value := part.GetValue().(type) {
			case *egentv2.InputPart_Text:
				if value.Text == "" {
					continue
				}
				parts = append(parts, convmessage.TextPart{Text: value.Text})
			case *egentv2.InputPart_Attachment:
				file, ok := decodeAttachment(value.Attachment)
				if !ok {
					return agentturn.TurnInput{}, invalidArgument("invalid attachment")
				}
				parts = append(parts, file)
			case *egentv2.InputPart_SkillName:
				if catalog == nil {
					var err error
					catalog, err = s.skillCatalog(ctx, sessionID, turnID)
					if err != nil {
						return agentturn.TurnInput{}, err
					}
				}
				if !catalog.Has(value.SkillName) {
					return agentturn.TurnInput{}, invalidArgument("unknown skill")
				}
				skill, ok := catalog.Expand(value.SkillName)
				if !ok || skill.Source.SkillName != value.SkillName {
					return agentturn.TurnInput{}, invalidArgument("skill unavailable")
				}
				expanded = append(expanded, skill)
			default:
				return agentturn.TurnInput{}, invalidArgument("unsupported input part")
			}
		}
		if len(parts) > 0 {
			messages = append(messages, convmessage.Message{
				Role:   convmessage.RoleUser,
				Source: convmessage.MessageSource{Kind: convmessage.MessageSourceUser},
				Parts:  parts,
			})
		}
		messages = append(messages, expanded...)
	}
	if len(messages) == 0 {
		return agentturn.TurnInput{}, invalidArgument("at least one non-empty input is required")
	}
	return agentturn.TurnInput{Messages: messages}, nil
}

// inboxTarget 翻译注入目标。
func inboxTarget(target egentv2.InboxTarget) agentturn.InboxTarget {
	switch target {
	case egentv2.InboxTarget_INBOX_TARGET_NEXT_TURN:
		return agentturn.InboxNextTurn
	default:
		return agentturn.InboxNextStep
	}
}

// todoStatusValue 翻译清单状态。
func todoStatusValue(status agentturn.TodoStatus) egentv2.TodoStatus {
	switch status {
	case agentturn.TodoInProgress:
		return egentv2.TodoStatus_TODO_STATUS_IN_PROGRESS
	case agentturn.TodoDone:
		return egentv2.TodoStatus_TODO_STATUS_DONE
	default:
		return egentv2.TodoStatus_TODO_STATUS_PENDING
	}
}

// turnMessage 把轮次记录翻译成协议类型。
func turnMessage(record agentturn.TurnRecord) *egentv2.Turn {
	message := &egentv2.Turn{
		Id:         record.ID,
		SessionId:  record.SessionID,
		Sequence:   record.TurnSequence,
		Status:     turnStatusValue(record.Status),
		AcceptedAt: timestamp(record.StartedAt),
		StartedAt:  timestamp(record.StartedAt),
		Trigger:    triggerValue(record.Trigger),
		GoalTurn:   uint32(record.GoalTurn),
	}
	if record.ParentTurnID != "" {
		message.ParentTurnId = record.ParentTurnID
	}
	if record.FinishedAt != nil {
		message.EndedAt = timestamp(*record.FinishedAt)
	}
	if record.FinalMessageID != "" {
		message.FinalMessageId = record.FinalMessageID
	}
	if usage := record.Usage; usage.InputTokens != 0 || usage.OutputTokens != 0 ||
		usage.TotalTokens != 0 {
		message.Usage = &egentv2.Usage{
			InputTokens:  uint64(usage.InputTokens),
			OutputTokens: uint64(usage.OutputTokens),
			TotalTokens:  uint64(usage.TotalTokens),
		}
	}
	if record.Model != "" {
		message.Model = record.Model
	}
	if record.FailureReason != "" {
		message.Failure = &egentv2.Failure{
			Reason:  failureReason(record.Status, record.FailureReason),
			Message: record.FailureReason,
		}
	}
	return message
}

// terminalTurnStatus 报告轮次是否已经结算。
func terminalTurnStatus(status agentturn.TurnStatus) bool {
	switch status {
	case agentturn.TurnStatusCompleted, agentturn.TurnStatusFailed,
		agentturn.TurnStatusCanceled, agentturn.TurnStatusInterrupted:
		return true
	default:
		return false
	}
}

// triggerValue 翻译轮次触发原因。
func triggerValue(trigger agentturn.TurnTrigger) egentv2.Trigger {
	switch trigger {
	case agentturn.TurnTriggerGoal:
		return egentv2.Trigger_TRIGGER_GOAL
	case agentturn.TurnTriggerDelegated:
		return egentv2.Trigger_TRIGGER_DELEGATION
	case agentturn.TurnTriggerInput:
		return egentv2.Trigger_TRIGGER_USER
	default:
		return egentv2.Trigger_TRIGGER_UNSPECIFIED
	}
}

// failureReason 按终态给出失败分类。
func failureReason(status agentturn.TurnStatus, message string) egentv2.Reason {
	switch status {
	case agentturn.TurnStatusInterrupted:
		return egentv2.Reason_REASON_INTERRUPTED
	case agentturn.TurnStatusCanceled:
		return egentv2.Reason_REASON_INTERRUPTED
	default:
		if message == "" {
			return egentv2.Reason_REASON_UNSPECIFIED
		}
		return egentv2.Reason_REASON_EXECUTION_FAILED
	}
}

// finalMessage 按记录里的消息标识回读最终消息正文。
func (s *TurnService) finalMessage(ctx context.Context, record agentturn.TurnRecord) *egentv2.Message {
	if s.messages == nil || record.FinalMessageID == "" {
		return nil
	}
	snapshot, err := s.messages.LoadSession(ctx, record.SessionID)
	if err != nil {
		return nil
	}
	for _, message := range snapshot.Messages {
		if message.ID == record.FinalMessageID {
			return messageValue(message)
		}
	}
	return nil
}
