package server

import (
	"context"
	"errors"
	"strings"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/jiawei666/egent/application/sessions"
	agentsession "github.com/jiawei666/egent/domain/agent/session"
	agentturn "github.com/jiawei666/egent/domain/agent/turn"
	egentv2 "github.com/jiawei666/egent/proto/egent/v2"
	"github.com/jiawei666/egent/proto/egent/v2/egentv2connect"
)

// defaultPageSize 是未指定页大小时返回的条数。
const defaultPageSize = 50

// maxPageSize 是调用方可请求的最大页大小。
const maxPageSize = 200

// sessionStore 是本服务真正需要的内核能力。
//
// 按消费方定义端口：协议实现只要这几件事，不依赖运行时外观的其余部分。
type SessionStore interface {
	// CreateSession 创建会话。
	CreateSession(context.Context, sessions.CreateSessionRequest) (agentsession.Session, error)
	// ListSessionEntries 返回最近更新的会话。
	ListSessionEntries(context.Context, int) ([]agentturn.SessionEntry, error)
	// LoadSession 返回会话快照。
	LoadSession(context.Context, string) (agentsession.SessionSnapshot, error)
	// HoldSession 校验会话是否可持有。
	HoldSession(context.Context, string) error
	// SessionTree 返回会话树。
	SessionTree(context.Context, string) ([]agentturn.SessionEntry, error)
	// CloseSession 关闭会话。
	CloseSession(context.Context, string) error
}

// SessionService 实现会话相关的协议方法。
type SessionService struct {
	// system 提供默认工作目录及宿主访问检查。
	system SystemInfo
	// control 由同一内核的协议处理器共享。
	control *SessionControl
	// runtime 是内核运行时外观。
	runtime SessionStore
}

// NewSessionService 创建会话服务。
func NewSessionService(runtime SessionStore, system SystemInfo, control *SessionControl) *SessionService {
	return &SessionService{runtime: runtime, system: system, control: control}
}

// 满足 Connect 生成的服务接口。
var _ egentv2connect.SessionServiceHandler = (*SessionService)(nil)

// CreateSession 创建会话。
func (s *SessionService) CreateSession(
	ctx context.Context,
	request *connect.Request[egentv2.CreateSessionRequest],
) (*connect.Response[egentv2.CreateSessionResponse], error) {
	directory, err := s.system.directory(strings.TrimSpace(request.Msg.GetWorkingDir()))
	if err != nil {
		return nil, err
	}
	// 主会话的类型由内核决定：客户端不提交 Agent 类型，子会话只由委派创建。
	session, err := s.runtime.CreateSession(ctx, sessions.CreateSessionRequest{
		AgentType:  agentsession.AgentTypeMain,
		Title:      request.Msg.GetTitle(),
		WorkingDir: directory,
	})
	if err != nil {
		return nil, toConnectError(err)
	}
	return connect.NewResponse(&egentv2.CreateSessionResponse{Session: sessionMessage(session)}), nil
}

// ListSessions 返回最近更新的会话。
func (s *SessionService) ListSessions(
	ctx context.Context,
	request *connect.Request[egentv2.ListSessionsRequest],
) (*connect.Response[egentv2.ListSessionsResponse], error) {
	size, err := pageSize(request.Msg.GetPage())
	if err != nil {
		return nil, err
	}
	cursor, err := decodePageToken(request.Msg.GetPage().GetToken())
	if err != nil {
		return nil, invalidArgument("page token is invalid")
	}
	entries, err := s.listSessionsAfter(ctx, size, cursor)
	if err != nil {
		return nil, toConnectError(err)
	}
	response := &egentv2.ListSessionsResponse{}
	for index, entry := range entries {
		if index >= size {
			last := entries[size-1]
			response.NextPageToken = encodePageToken(pageCursor{
				UpdatedAt: last.Session.UpdatedAt, ID: last.Session.ID,
			})
			break
		}
		response.Sessions = append(response.Sessions, sessionSummary(entry))
	}
	return connect.NewResponse(response), nil
}

// GetSession 返回会话快照。
func (s *SessionService) GetSession(
	ctx context.Context,
	request *connect.Request[egentv2.GetSessionRequest],
) (*connect.Response[egentv2.GetSessionResponse], error) {
	sessionID := request.Msg.GetSessionId()
	if sessionID == "" {
		return nil, invalidArgument("session_id is required")
	}
	snapshot, err := s.runtime.LoadSession(ctx, sessionID)
	if err != nil {
		return nil, toConnectError(err)
	}
	return connect.NewResponse(&egentv2.GetSessionResponse{
		Snapshot: &egentv2.SessionSnapshot{
			Session:       sessionMessage(snapshot.Session),
			Occupancy:     s.control.occupancy(sessionID, request.Header().Get(clientIDHeader)),
			EventSequence: 0,
		},
	}), nil
}

// HoldSession 让当前客户端持有会话。
func (s *SessionService) HoldSession(
	ctx context.Context,
	request *connect.Request[egentv2.HoldSessionRequest],
) (*connect.Response[egentv2.HoldSessionResponse], error) {
	sessionID := request.Msg.GetSessionId()
	if sessionID == "" {
		return nil, invalidArgument("session_id is required")
	}
	if err := s.runtime.HoldSession(ctx, sessionID); err != nil {
		return nil, toConnectError(err)
	}
	return connect.NewResponse(&egentv2.HoldSessionResponse{Occupancy: egentv2.Occupancy_OCCUPANCY_LOCAL}), nil
}

// CloseSession 关闭会话。
func (s *SessionService) CloseSession(
	ctx context.Context,
	request *connect.Request[egentv2.CloseSessionRequest],
) (*connect.Response[egentv2.CloseSessionResponse], error) {
	sessionID := request.Msg.GetSessionId()
	if sessionID == "" {
		return nil, invalidArgument("session_id is required")
	}
	if err := s.runtime.CloseSession(ctx, sessionID); err != nil {
		return nil, toConnectError(err)
	}
	snapshot, err := s.runtime.LoadSession(ctx, sessionID)
	if err != nil {
		return nil, toConnectError(err)
	}
	return connect.NewResponse(&egentv2.CloseSessionResponse{Session: sessionMessage(snapshot.Session)}), nil
}

// ListSubagents 返回会话树中的根与未关闭的子会话。
func (s *SessionService) ListSubagents(
	ctx context.Context,
	request *connect.Request[egentv2.ListSubagentsRequest],
) (*connect.Response[egentv2.ListSubagentsResponse], error) {
	sessionID := request.Msg.GetSessionId()
	if sessionID == "" {
		return nil, invalidArgument("session_id is required")
	}
	size, err := pageSize(request.Msg.GetPage())
	if err != nil {
		return nil, err
	}
	cursor, err := decodePageToken(request.Msg.GetPage().GetToken())
	if err != nil {
		return nil, invalidArgument("page token is invalid")
	}
	entries, err := s.runtime.SessionTree(ctx, sessionID)
	if err != nil {
		return nil, toConnectError(err)
	}
	response := &egentv2.ListSubagentsResponse{}
	if len(entries) > 0 {
		response.Root = sessionSummary(entries[0])
	}
	children, _ := afterCursorPosition(entries[1:], cursor)
	for index, entry := range children {
		if index >= size {
			last := children[size-1]
			response.NextPageToken = encodePageToken(pageCursor{
				UpdatedAt: last.Session.CreatedAt, ID: last.Session.ID,
			})
			break
		}
		response.Children = append(response.Children, sessionSummary(entry))
	}
	return connect.NewResponse(response), nil
}

// pageSize 解析并校验页大小。
func pageSize(page *egentv2.Page) (int, error) {
	if page == nil || page.GetSize() == 0 {
		return defaultPageSize, nil
	}
	if page.GetSize() > maxPageSize {
		return 0, invalidArgument("page size must not exceed 200")
	}
	return int(page.GetSize()), nil
}

// sessionMessage 把会话元数据翻译成协议类型。
func sessionMessage(session agentsession.Session) *egentv2.Session {
	message := &egentv2.Session{
		Id:              session.ID,
		Title:           session.Title,
		WorkingDir:      session.WorkingDir,
		ParentSessionId: session.ParentSessionID,
		AgentType:       agentTypeValue(session.AgentType),
		TurnCount:       session.TurnCount,
		CreatedAt:       timestamp(session.CreatedAt),
		UpdatedAt:       timestamp(session.UpdatedAt),
	}
	if !session.ClosedAt.IsZero() {
		message.ClosedAt = timestamp(session.ClosedAt)
	}
	return message
}

// sessionSummary 组合会话元数据与最近轮次状态。
func sessionSummary(entry agentturn.SessionEntry) *egentv2.SessionSummary {
	summary := &egentv2.SessionSummary{Session: sessionMessage(entry.Session)}
	if entry.TurnID != "" {
		summary.LatestTurn = &egentv2.Turn{
			Id:        entry.TurnID,
			SessionId: entry.Session.ID,
			Status:    turnStatusValue(entry.Status),
			StartedAt: timestamp(entry.StartedAt),
		}
	}
	return summary
}

// agentTypeValue 翻译 Agent 类型。
func agentTypeValue(agentType agentsession.AgentType) egentv2.AgentType {
	switch agentType {
	case agentsession.AgentTypeMain:
		return egentv2.AgentType_AGENT_TYPE_MAIN
	case agentsession.AgentTypeSub:
		return egentv2.AgentType_AGENT_TYPE_SUB
	default:
		return egentv2.AgentType_AGENT_TYPE_UNSPECIFIED
	}
}

// turnStatusValue 翻译轮次状态。
func turnStatusValue(status agentturn.TurnStatus) egentv2.TurnStatus {
	switch status {
	case agentturn.TurnStatusAccepted:
		return egentv2.TurnStatus_TURN_STATUS_ACCEPTED
	case agentturn.TurnStatusRunning:
		return egentv2.TurnStatus_TURN_STATUS_RUNNING
	case agentturn.TurnStatusCompleted:
		return egentv2.TurnStatus_TURN_STATUS_COMPLETED
	case agentturn.TurnStatusFailed:
		return egentv2.TurnStatus_TURN_STATUS_FAILED
	case agentturn.TurnStatusCanceled:
		return egentv2.TurnStatus_TURN_STATUS_CANCELED
	default:
		return egentv2.TurnStatus_TURN_STATUS_UNSPECIFIED
	}
}

// timestamp 把时间翻译成协议时间戳，零值返回 nil。
func timestamp(value time.Time) *timestamppb.Timestamp {
	if value.IsZero() {
		return nil
	}
	return timestamppb.New(value.UTC())
}

// invalidArgument 返回参数错误。
func invalidArgument(message string) error {
	return connect.NewError(connect.CodeInvalidArgument, errors.New(message))
}

// afterCursorPosition 返回游标位置之后的会话，并报告游标是否落在窗口内。
//
// 仓储已经按列表顺序返回记录，因此只要在窗口里找到游标那一项、取它之后的尾部
// 即可——按时间与 ID 自行比较会把"同一时间戳"和"仓储的破同值顺序"搞混，
// 第一版就是这么丢掉第二页数据的。
func afterCursorPosition(
	entries []agentturn.SessionEntry,
	cursor pageCursor,
) ([]agentturn.SessionEntry, bool) {
	if cursor.ID == "" {
		return entries, true
	}
	for index, entry := range entries {
		if entry.Session.ID == cursor.ID {
			return entries[index+1:], true
		}
	}
	return entries, false
}

// listSessionsAfter 返回游标之后的一页会话。
//
// 仓储只能"从头取 N 条"，而游标可能在窗口之外；因此按倍增窗口重取，直到游标
// 落入窗口、取尽全部记录，或凑够 size+1 条为止。直接取 size+1 条再过滤会在
// 第二页起丢数据。
func (s *SessionService) listSessionsAfter(
	ctx context.Context,
	size int,
	cursor pageCursor,
) ([]agentturn.SessionEntry, error) {
	window := size + 1
	limit := size * 20
	if limit < 100 {
		limit = 100
	}
	for {
		entries, err := s.runtime.ListSessionEntries(ctx, window)
		if err != nil {
			return nil, err
		}
		filtered, found := afterCursorPosition(entries, cursor)
		exhausted := len(entries) < window
		if found && (exhausted || len(filtered) > size) {
			return filtered, nil
		}
		if exhausted && !found {
			// 游标已经不在列表里（会话被关闭或顺序刷新）：从最新一页重新开始。
			return entries, nil
		}
		if window >= limit {
			return filtered, nil
		}
		window *= 2
	}
}
