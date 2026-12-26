package server

import (
	"context"
	"errors"
	"io"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/types/known/durationpb"

	"github.com/jiawei666/egent/application/events"
	agenttool "github.com/jiawei666/egent/domain/agent/tool"
	agentturn "github.com/jiawei666/egent/domain/agent/turn"
	"github.com/jiawei666/egent/domain/conversation/modelcontext"
	egentv2 "github.com/jiawei666/egent/proto/egent/v2"
	"github.com/jiawei666/egent/proto/egent/v2/egentv2connect"
)

// EventSubscriber 是事件服务需要的订阅能力。
type EventSubscriber interface {
	// SubscribeSession 订阅会话在此调用之后发布的事件。
	SubscribeSession(context.Context, string) (*events.SessionSubscription, error)
}

// eventInputs 组合订阅与首帧快照读取。
type eventInputs struct {
	EventSubscriber
	MessageSource
}

// EventService 把运行时事件流转发成服务端流。
//
// 转发是单向的：客户端读取或断开都不影响轮次执行；断开只是结束本次订阅。
type EventService struct {
	// control 供首帧按客户端展示持有权。
	control *SessionControl
	// source 是事件来源：订阅与会话快照。
	source eventInputs
}

// NewEventService 创建事件服务。
func NewEventService(
	subscriber EventSubscriber,
	messages MessageSource,
	control *SessionControl,
) *EventService {
	return &EventService{
		source:  eventInputs{EventSubscriber: subscriber, MessageSource: messages},
		control: control,
	}
}

// 满足 Connect 生成的服务接口。
var _ egentv2connect.EventServiceHandler = (*EventService)(nil)

// WatchEvents 订阅一个会话的事件流。
func (s *EventService) WatchEvents(
	ctx context.Context,
	request *connect.Request[egentv2.WatchEventsRequest],
	stream *connect.ServerStream[egentv2.WatchEventsResponse],
) error {
	sessionID := request.Msg.GetSessionId()
	if sessionID == "" {
		return invalidArgument("session_id is required")
	}
	// 先订阅再读快照：两帧之间的新事件不会丢。
	subscription, err := s.source.SubscribeSession(ctx, sessionID)
	if err != nil {
		return toConnectError(err)
	}
	defer subscription.Close()

	snapshot, err := s.source.LoadSession(ctx, sessionID)
	if err != nil {
		return toConnectError(err)
	}
	if err := stream.Send(&egentv2.WatchEventsResponse{
		Frame: &egentv2.WatchEventsResponse_Ready{Ready: &egentv2.SessionSnapshot{
			Session:   sessionMessage(snapshot.Session),
			Occupancy: s.control.occupancy(sessionID, request.Header().Get(clientIDHeader)),
		}},
	}); err != nil {
		return err
	}

	for {
		select {
		case <-ctx.Done():
			// 客户端断开：只结束订阅，已接受的轮次继续执行。
			return nil
		case event, open := <-subscription.Events():
			if !open {
				if reason := subscription.Err(); reason != nil &&
					!errors.Is(reason, context.Canceled) &&
					!errors.Is(reason, io.EOF) {
					return toConnectError(reason)
				}
				return nil
			}
			if err := stream.Send(&egentv2.WatchEventsResponse{
				Frame: &egentv2.WatchEventsResponse_Event{Event: sessionEvent(event)},
			}); err != nil {
				return err
			}
		}
	}
}

// sessionEvent 把运行时事件翻译成协议事件。
func sessionEvent(event agentturn.SessionEvent) *egentv2.SessionEvent {
	message := &egentv2.SessionEvent{
		SessionId:         event.SessionID,
		EventSequence:     event.DeliverySeq,
		OccurredAt:        timestamp(event.Event.OccurredAt),
		TurnId:            event.Info.TurnID,
		TurnEventSequence: event.Event.Sequence,
	}
	if event.Event.StepIndex > 0 {
		message.StepSequence = uint32(event.Event.StepIndex)
	}
	switch event.Event.Type {
	case agentturn.EventTurnStarted:
		started := &egentv2.TurnStarted{
			Turn: turnInfoMessage(event.Info, event.Event.OccurredAt),
		}
		for index := range event.Event.NewMessages {
			started.NewMessages = append(started.NewMessages, messageValue(event.Event.NewMessages[index]))
		}
		message.Payload = &egentv2.SessionEvent_TurnStarted{TurnStarted: started}
	case agentturn.EventStepStarted:
		message.Payload = &egentv2.SessionEvent_StepStarted{StepStarted: &egentv2.StepStarted{}}
	case agentturn.EventInputInjected:
		if event.Event.Message != nil {
			// 注入事件要让客户端能直接渲染这条消息，因此带完整消息而不是只带标识。
			message.Payload = &egentv2.SessionEvent_InputInjected{
				InputInjected: messageValue(*event.Event.Message),
			}
		}
	case agentturn.EventModelDelta:
		if event.Event.Delta != nil {
			message.Payload = &egentv2.SessionEvent_ModelDelta{ModelDelta: &egentv2.ModelDelta{
				Text:             event.Event.Delta.Text,
				Reasoning:        event.Event.Delta.Reasoning,
				ReasoningSummary: event.Event.Delta.ReasoningSummary,
			}}
		}
	case agentturn.EventModelCompleted:
		completed := &egentv2.ModelCompleted{}
		if event.Event.Message != nil {
			completed.Message = messageValue(*event.Event.Message)
		}
		if usage := event.Event.Usage; usage != nil {
			completed.Usage = usageMessage(*usage)
		}
		message.Payload = &egentv2.SessionEvent_ModelCompleted{ModelCompleted: completed}
	case agentturn.EventModelRetry:
		if event.Event.Retry != nil {
			message.Payload = &egentv2.SessionEvent_ModelRetry{ModelRetry: &egentv2.ModelRetry{
				Attempt:     uint32(event.Event.Retry.Attempt),
				MaxAttempts: uint32(event.Event.Retry.MaxAttempts),
				Delay:       duration(event.Event.Retry.Delay),
				Failure:     failureMessage(event.Event.Retry.Err),
			}}
		}
	case agentturn.EventContextCompacted:
		message.Payload = &egentv2.SessionEvent_ContextCompacted{
			ContextCompacted: compactionMessage(event.Event.Compaction),
		}
	case agentturn.EventContextCompactionFailed:
		message.Payload = &egentv2.SessionEvent_ContextCompactionFailed{
			ContextCompactionFailed: failureMessage(event.Event.Err),
		}
	case agentturn.EventToolStarted:
		if event.Event.ToolCall != nil {
			message.Payload = &egentv2.SessionEvent_ToolStarted{
				ToolStarted: toolCallMessage(*event.Event.ToolCall),
			}
		}
	case agentturn.EventToolCompleted:
		if event.Event.ToolResult != nil {
			message.Payload = &egentv2.SessionEvent_ToolCompleted{
				ToolCompleted: toolResultValue(*event.Event.ToolResult),
			}
		}
	case agentturn.EventStepFailed:
		message.Payload = &egentv2.SessionEvent_StepFailed{StepFailed: failureMessage(event.Event.Err)}
	case agentturn.EventStepCompleted:
		message.Payload = &egentv2.SessionEvent_StepCompleted{StepCompleted: &egentv2.StepCompleted{}}
	case agentturn.EventTurnFailed:
		// 失败原因只在事件上，终态轮次要带着它，客户端才能不靠猜地展示原因。
		finished := finishedTurn(event.Info, egentv2.TurnStatus_TURN_STATUS_FAILED, event.Event.OccurredAt)
		finished.Failure = failureMessage(event.Event.Err)
		message.Payload = &egentv2.SessionEvent_TurnFinished{TurnFinished: finished}
	case agentturn.EventTurnCompleted:
		finished := finishedTurn(event.Info, egentv2.TurnStatus_TURN_STATUS_COMPLETED, event.Event.OccurredAt)
		if result := event.Event.Result; result != nil {
			if result.Usage.InputTokens != 0 || result.Usage.OutputTokens != 0 ||
				result.Usage.TotalTokens != 0 {
				finished.Usage = usageMessage(result.Usage)
			}
			finished.Model = result.Model
			finished.FinalMessageId = result.Message.ID
		}
		message.Payload = &egentv2.SessionEvent_TurnFinished{TurnFinished: finished}
	}
	return message
}

// turnInfoMessage 用轮次身份与开始时间构造协议轮次。
func turnInfoMessage(info agentturn.TurnInfo, startedAt time.Time) *egentv2.Turn {
	return &egentv2.Turn{
		Id:           info.TurnID,
		SessionId:    info.SessionID,
		Sequence:     info.TurnSequence,
		ParentTurnId: info.ParentTurnID,
		Status:       egentv2.TurnStatus_TURN_STATUS_RUNNING,
		StartedAt:    timestamp(startedAt),
	}
}

// finishedTurn 构造终态轮次。
func finishedTurn(
	info agentturn.TurnInfo,
	status egentv2.TurnStatus,
	endedAt time.Time,
) *egentv2.Turn {
	turn := turnInfoMessage(info, endedAt)
	turn.Status = status
	turn.EndedAt = timestamp(endedAt)
	return turn
}

// toolResultValue 翻译一次工具执行结果，带输出分段与文件改动。
func toolResultValue(result agenttool.ToolResult) *egentv2.ToolResult {
	return &egentv2.ToolResult{
		CallId:      result.CallID,
		Content:     result.Content,
		IsError:     result.IsError,
		Parts:       resultPartsValue(result.ContentParts),
		FileChanges: fileChangesValue(result.FileChanges),
	}
}

// fileChangesValue 翻译工具产生的文件改动。
//
// diff 原样携带：客户端直接渲染统一 diff，不在内核里预先裁剪。
func fileChangesValue(changes []agenttool.FileChange) []*egentv2.FileChange {
	if len(changes) == 0 {
		return nil
	}
	translated := make([]*egentv2.FileChange, 0, len(changes))
	for _, change := range changes {
		translated = append(translated, &egentv2.FileChange{
			Path:         change.Path,
			Kind:         fileChangeKindValue(change.Kind),
			UnifiedDiff:  change.UnifiedDiff,
			AddedLines:   int32(change.AddedLines),
			RemovedLines: int32(change.RemovedLines),
		})
	}
	return translated
}

// fileChangeKindValue 翻译文件改动种类。
func fileChangeKindValue(kind agenttool.FileChangeKind) egentv2.FileChangeKind {
	switch kind {
	case agenttool.FileChangeAdded:
		return egentv2.FileChangeKind_FILE_CHANGE_KIND_ADDED
	case agenttool.FileChangeUpdated:
		return egentv2.FileChangeKind_FILE_CHANGE_KIND_UPDATED
	case agenttool.FileChangeDeleted:
		return egentv2.FileChangeKind_FILE_CHANGE_KIND_DELETED
	default:
		return egentv2.FileChangeKind_FILE_CHANGE_KIND_UNSPECIFIED
	}
}

// usageMessage 翻译一次模型调用的 token 用量。
func usageMessage(usage modelcontext.LLMUsage) *egentv2.Usage {
	return &egentv2.Usage{
		InputTokens:       uint64(usage.InputTokens),
		OutputTokens:      uint64(usage.OutputTokens),
		TotalTokens:       uint64(usage.TotalTokens),
		CachedInputTokens: uint64(usage.CachedInputTokens),
	}
}

// failureMessage 构造协议失败详情。
func failureMessage(err error) *egentv2.Failure {
	if err == nil {
		return &egentv2.Failure{}
	}
	return &egentv2.Failure{Message: err.Error()}
}

// duration 把时长翻译成协议时长。
func duration(value time.Duration) *durationpb.Duration {
	if value <= 0 {
		return nil
	}
	return durationpb.New(value)
}
