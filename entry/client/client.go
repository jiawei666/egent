// Package client 是协议客户端库：发现或启动本地内核，通过 Connect 收发协议生成的消息。
//
// 这一层只认 proto 与连接生命周期：不依赖内核的领域、应用与基础设施类型。
// 终端客户端（entry/tui、entry/cli）与将来的其他客户端都经它接入共享内核。
package client

import (
	"context"
	"crypto/rand"
	"net/http"

	"connectrpc.com/connect"

	egentv2 "github.com/jiawei666/egent/proto/egent/v2"
	"github.com/jiawei666/egent/proto/egent/v2/egentv2connect"
)

// Client 通过 Connect 使用内核。
type Client struct {
	// control 管理客户端实例的持有权和退出通知。
	control *sessionControl

	// sessions 是会话服务客户端。
	sessions egentv2connect.SessionServiceClient
	// conversation 是历史服务客户端。
	conversation egentv2connect.ConversationServiceClient
	// turns 是轮次服务客户端。
	turns egentv2connect.TurnServiceClient
	// goals 是目标服务客户端。
	goals egentv2connect.GoalServiceClient
	// contexts 是模型上下文服务客户端。
	contexts egentv2connect.ModelContextServiceClient
	// events 是事件服务客户端。
	events egentv2connect.EventServiceClient
	// system 是系统服务客户端。
	system egentv2connect.SystemServiceClient
}

// New 创建连接指定地址的客户端；httpClient 为空时使用默认客户端。
func New(
	httpClient connect.HTTPClient,
	baseURL string,
	options ...connect.ClientOption,
) *Client {
	if httpClient == nil {
		httpClient = http.DefaultClient
	}
	control := &sessionControl{
		id: rand.Text(), done: make(chan struct{}),
		system: egentv2connect.NewSystemServiceClient(httpClient, baseURL, options...),
	}
	options = append(options[:len(options):len(options)], connect.WithInterceptors(connect.UnaryInterceptorFunc(control.intercept)))
	return &Client{
		control:      control,
		sessions:     egentv2connect.NewSessionServiceClient(httpClient, baseURL, options...),
		conversation: egentv2connect.NewConversationServiceClient(httpClient, baseURL, options...),
		turns:        egentv2connect.NewTurnServiceClient(httpClient, baseURL, options...),
		goals:        egentv2connect.NewGoalServiceClient(httpClient, baseURL, options...),
		contexts:     egentv2connect.NewModelContextServiceClient(httpClient, baseURL, options...),
		events:       egentv2connect.NewEventServiceClient(httpClient, baseURL, options...),
		system:       egentv2connect.NewSystemServiceClient(httpClient, baseURL, options...),
	}
}

// CreateSession 创建会话并返回持久化后的会话。
func (c *Client) CreateSession(
	ctx context.Context,
	request *egentv2.CreateSessionRequest,
) (*egentv2.Session, error) {
	response, err := c.sessions.CreateSession(ctx, connect.NewRequest(request))
	if err != nil {
		return nil, err
	}
	return response.Msg.GetSession(), nil
}

// ListSessionEntries 返回最近更新的会话摘要。
func (c *Client) ListSessionEntries(
	ctx context.Context,
	limit int,
) ([]*egentv2.SessionSummary, error) {
	response, err := c.sessions.ListSessions(ctx, connect.NewRequest(&egentv2.ListSessionsRequest{
		Page: &egentv2.Page{Size: uint32(limit)},
	}))
	if err != nil {
		return nil, err
	}
	return response.Msg.GetSessions(), nil
}

// SessionTree 返回会话所在根会话与未关闭的子代理会话，先是根会话。
func (c *Client) SessionTree(
	ctx context.Context,
	sessionID string,
) ([]*egentv2.SessionSummary, error) {
	response, err := c.sessions.ListSubagents(ctx, connect.NewRequest(&egentv2.ListSubagentsRequest{
		SessionId: sessionID,
	}))
	if err != nil {
		return nil, err
	}
	entries := make([]*egentv2.SessionSummary, 0, len(response.Msg.GetChildren())+1)
	if root := response.Msg.GetRoot(); root != nil {
		entries = append(entries, root)
	}
	entries = append(entries, response.Msg.GetChildren()...)
	return entries, nil
}

// CloseSession 关闭会话。
func (c *Client) CloseSession(ctx context.Context, sessionID string) error {
	_, err := c.sessions.CloseSession(ctx, connect.NewRequest(&egentv2.CloseSessionRequest{
		SessionId: sessionID,
	}))
	return err
}

// HoldSession 让当前客户端持有会话。
func (c *Client) HoldSession(ctx context.Context, sessionID string) error {
	return c.holdSession(ctx, sessionID, false)
}

// TakeoverSession 只用于用户明确要求接管其他客户端持有的会话。
func (c *Client) TakeoverSession(ctx context.Context, sessionID string) error {
	return c.holdSession(ctx, sessionID, true)
}

// holdSession 复用持有请求，普通持有不发送接管指令。
func (c *Client) holdSession(ctx context.Context, sessionID string, takeover bool) error {
	req := connect.NewRequest(&egentv2.HoldSessionRequest{SessionId: sessionID})
	if takeover {
		req.Header().Set(controlHeader, "takeover")
	}
	_, err := c.sessions.HoldSession(ctx, req)
	return err
}

// SessionOccupancy 返回会话占用状态。
func (c *Client) SessionOccupancy(ctx context.Context, sessionID string) (egentv2.Occupancy, error) {
	response, err := c.sessions.GetSession(ctx, connect.NewRequest(&egentv2.GetSessionRequest{
		SessionId: sessionID,
	}))
	if err != nil {
		return egentv2.Occupancy_OCCUPANCY_UNSPECIFIED, err
	}
	return response.Msg.GetSnapshot().GetOccupancy(), nil
}

// LoadSession 返回会话快照与全部原始消息。
func (c *Client) LoadSession(
	ctx context.Context,
	sessionID string,
) (*egentv2.SessionSnapshot, []*egentv2.Message, error) {
	response, err := c.sessions.GetSession(ctx, connect.NewRequest(&egentv2.GetSessionRequest{
		SessionId: sessionID,
	}))
	if err != nil {
		return nil, nil, err
	}
	snapshot := response.Msg.GetSnapshot()
	if snapshot == nil {
		return nil, nil, nil
	}
	messages, err := c.ListMessages(ctx, sessionID)
	if err != nil {
		return nil, nil, err
	}
	return snapshot, messages, nil
}

// StartTurn 启动一个轮次并返回接受的轮次。
func (c *Client) StartTurn(
	ctx context.Context,
	request *egentv2.StartTurnRequest,
) (*egentv2.Turn, error) {
	response, err := c.turns.StartTurn(ctx, connect.NewRequest(request))
	if err != nil {
		return nil, err
	}
	return response.Msg.GetTurn(), nil
}

// Turn 返回一条轮次记录与最终消息。
func (c *Client) Turn(ctx context.Context, turnID string) (*egentv2.GetTurnResponse, error) {
	response, err := c.turns.GetTurn(ctx, connect.NewRequest(&egentv2.GetTurnRequest{TurnId: turnID}))
	if err != nil {
		return nil, err
	}
	return response.Msg, nil
}

// WaitTurn 等待轮次到达终态，返回轮次记录与最终消息。
func (c *Client) WaitTurn(ctx context.Context, turnID string) (*egentv2.WaitTurnResponse, error) {
	response, err := c.turns.WaitTurn(ctx, connect.NewRequest(&egentv2.WaitTurnRequest{TurnId: turnID}))
	if err != nil {
		return nil, err
	}
	return response.Msg, nil
}

// ModelContext 返回会话可见历史的估算与最近检查点。
func (c *Client) ModelContext(
	ctx context.Context,
	sessionID string,
) (*egentv2.GetModelContextResponse, error) {
	response, err := c.contexts.GetModelContext(ctx, connect.NewRequest(&egentv2.GetModelContextRequest{
		SessionId: sessionID,
	}))
	if err != nil {
		return nil, err
	}
	return response.Msg, nil
}

// InjectInput 向运行中的轮次注入输入。
func (c *Client) InjectInput(ctx context.Context, request *egentv2.InjectInputRequest) error {
	_, err := c.turns.InjectInput(ctx, connect.NewRequest(request))
	return err
}

// CancelTurn 取消运行中的轮次。
func (c *Client) CancelTurn(ctx context.Context, turnID string) error {
	_, err := c.turns.CancelTurn(ctx, connect.NewRequest(&egentv2.CancelTurnRequest{TurnId: turnID}))
	return err
}

// Goal 返回会话目标；没有目标时返回 nil。
func (c *Client) Goal(ctx context.Context, sessionID string) (*egentv2.Goal, error) {
	response, err := c.goals.GetGoal(ctx, connect.NewRequest(&egentv2.GetGoalRequest{
		SessionId: sessionID,
	}))
	if err != nil {
		return nil, err
	}
	return response.Msg.GetGoal(), nil
}

// Todos 返回会话清单。
func (c *Client) Todos(ctx context.Context, sessionID string) ([]*egentv2.TodoItem, error) {
	response, err := c.turns.GetTurnPlan(ctx, connect.NewRequest(&egentv2.GetTurnPlanRequest{
		SessionId: sessionID,
	}))
	if err != nil {
		return nil, err
	}
	return response.Msg.GetItems(), nil
}

// PauseGoal 暂停自动续行。
func (c *Client) PauseGoal(ctx context.Context, sessionID string) (*egentv2.Goal, error) {
	response, err := c.goals.PauseGoal(ctx, connect.NewRequest(&egentv2.PauseGoalRequest{
		SessionId: sessionID,
	}))
	if err != nil {
		return nil, err
	}
	return response.Msg.GetGoal(), nil
}

// ResumeGoal 恢复自动续行。
func (c *Client) ResumeGoal(ctx context.Context, sessionID string) (*egentv2.Goal, error) {
	response, err := c.goals.ResumeGoal(ctx, connect.NewRequest(&egentv2.ResumeGoalRequest{
		SessionId: sessionID,
	}))
	if err != nil {
		return nil, err
	}
	return response.Msg.GetGoal(), nil
}

// ClearGoal 删除会话目标。
func (c *Client) ClearGoal(ctx context.Context, sessionID string) error {
	_, err := c.goals.ClearGoal(ctx, connect.NewRequest(&egentv2.ClearGoalRequest{
		SessionId: sessionID,
	}))
	return err
}

// CreateGoal 为会话建立目标，返回新建的目标与续行结果说明。
func (c *Client) CreateGoal(
	ctx context.Context,
	sessionID string,
	objective string,
) (*egentv2.CreateGoalResponse, error) {
	response, err := c.goals.CreateGoal(ctx, connect.NewRequest(&egentv2.CreateGoalRequest{
		SessionId: sessionID,
		Objective: objective,
	}))
	if err != nil {
		return nil, err
	}
	return response.Msg, nil
}

// UpdateGoalObjective 替换完成标准。
func (c *Client) UpdateGoalObjective(
	ctx context.Context,
	sessionID string,
	objective string,
) (*egentv2.Goal, error) {
	response, err := c.goals.UpdateGoalObjective(ctx, connect.NewRequest(&egentv2.UpdateGoalObjectiveRequest{
		SessionId: sessionID,
		Objective: objective,
	}))
	if err != nil {
		return nil, err
	}
	return response.Msg.GetGoal(), nil
}

// CompactSession 主动压缩会话历史；没有收益时返回 nil。
func (c *Client) CompactSession(
	ctx context.Context,
	sessionID string,
) (*egentv2.Compaction, error) {
	response, err := c.contexts.CompactSession(ctx, connect.NewRequest(&egentv2.CompactSessionRequest{
		SessionId: sessionID,
	}))
	if err != nil {
		return nil, err
	}
	return response.Msg.GetCompaction(), nil
}

// ListSkills 返回工作目录下可用的技能目录。
func (c *Client) ListSkills(
	ctx context.Context,
	workingDirectory string,
) ([]*egentv2.SkillInfo, error) {
	response, err := c.system.ListSkills(ctx, connect.NewRequest(&egentv2.ListSkillsRequest{
		Scope: &egentv2.ListSkillsRequest_WorkingDir{WorkingDir: workingDirectory},
	}))
	if err != nil {
		return nil, err
	}
	return response.Msg.GetSkills(), nil
}

// Shutdown 结束内核进程。
func (c *Client) Shutdown(ctx context.Context) error {
	info, err := c.system.GetInfo(ctx, connect.NewRequest(&egentv2.GetInfoRequest{}))
	if err != nil {
		return err
	}
	_, err = c.system.Shutdown(ctx, connect.NewRequest(&egentv2.ShutdownRequest{
		KernelInstanceId: info.Msg.GetKernelInstanceId(),
	}))
	return err
}

// ListMessages 拉取会话全部消息。
//
// 历史按序号升序分页；这里循环取到空页为止，调用方需要的是一次完整历史。
func (c *Client) ListMessages(ctx context.Context, sessionID string) ([]*egentv2.Message, error) {
	const pageSize = 200
	var messages []*egentv2.Message
	after := uint64(0)
	for {
		response, err := c.conversation.ListMessages(ctx, connect.NewRequest(&egentv2.ListMessagesRequest{
			SessionId:     sessionID,
			Page:          &egentv2.Page{Size: pageSize},
			AfterSequence: after,
		}))
		if err != nil {
			return nil, err
		}
		page := response.Msg.GetMessages()
		if len(page) == 0 {
			return messages, nil
		}
		messages = append(messages, page...)
		after = page[len(page)-1].GetSequence()
	}
}
