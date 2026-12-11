package app

import (
	"context"

	"github.com/jiawei666/egent/contract"
	"github.com/jiawei666/egent/core/runtime"
	"github.com/jiawei666/egent/domain"
)

// TUIClient 把 Runtime 适配成界面使用的契约。
//
// 适配而不是直接传 Manager：消费层只认 contract.Client，Runtime 的句柄与订阅是
// 进程内对象（含通道和闭包），跨进程传输时它们必然换成别的形状。把这层
// 转换留在装配层，界面就不用因为传输方式改变而重写。
type TUIClient struct {
	// manager 是提供全部能力的 Runtime。
	manager *runtime.Manager
}

// NewTUIClient 返回界面使用的 Runtime 适配器。
func NewTUIClient(manager *runtime.Manager) *TUIClient {
	return &TUIClient{manager: manager}
}

// CreateSession 创建会话。
func (c *TUIClient) CreateSession(
	ctx context.Context,
	request runtime.CreateSessionRequest,
) (domain.Session, error) {
	return c.manager.CreateSession(ctx, request)
}

// SubscribeSession 订阅会话事件。
func (c *TUIClient) SubscribeSession(
	ctx context.Context,
	sessionID string,
) (contract.EventStream, error) {
	return c.manager.SubscribeSession(ctx, sessionID)
}

// ListSessionEntries 返回可切换的会话。
func (c *TUIClient) ListSessionEntries(
	ctx context.Context,
	limit int,
) ([]runtime.SessionEntry, error) {
	return c.manager.ListSessionEntries(ctx, limit)
}

// CloseSession 关闭会话。
func (c *TUIClient) CloseSession(ctx context.Context, sessionID string) error {
	return c.manager.CloseSession(ctx, sessionID)
}

// HoldSession 持有会话占用。
func (c *TUIClient) HoldSession(ctx context.Context, sessionID string) error {
	return c.manager.HoldSession(ctx, sessionID)
}

// SessionOccupancy 返回会话占用状态。
func (c *TUIClient) SessionOccupancy(
	ctx context.Context,
	sessionID string,
) (runtime.SessionOccupancy, error) {
	return c.manager.SessionOccupancy(ctx, sessionID)
}

// LoadSession 返回历史会话及其原始消息。
func (c *TUIClient) LoadSession(
	ctx context.Context,
	sessionID string,
) (runtime.SessionSnapshot, error) {
	return c.manager.LoadSession(ctx, sessionID)
}

// StartTurn 启动轮次，只把轮次身份信息交给界面。
//
// 界面只需要 TurnID 来标记当前轮次；等待结果、取消、注入都另有入口，
// 所以不必把带事件流和收件箱的句柄递进界面层。
func (c *TUIClient) StartTurn(
	ctx context.Context,
	request runtime.StartTurnRequest,
) (runtime.TurnInfo, error) {
	handle, err := c.manager.StartTurn(ctx, request)
	if err != nil {
		return runtime.TurnInfo{}, err
	}
	if handle == nil {
		return runtime.TurnInfo{}, nil
	}
	return handle.Info(), nil
}

// Interject 向运行中的轮次注入输入。
func (c *TUIClient) Interject(
	ctx context.Context,
	request runtime.InterjectRequest,
) error {
	return c.manager.Interject(ctx, request)
}

// CancelTurn 取消运行中的轮次。
func (c *TUIClient) CancelTurn(ctx context.Context, turnID string) error {
	return c.manager.CancelTurn(ctx, turnID)
}

// Goal 返回会话当前目标。
func (c *TUIClient) Goal(
	ctx context.Context,
	sessionID string,
) (*domain.Goal, error) {
	return c.manager.Goal(ctx, sessionID)
}

// Todos 返回会话当前清单。
func (c *TUIClient) Todos(
	ctx context.Context,
	sessionID string,
) ([]domain.TodoItem, error) {
	return c.manager.Todos(ctx, sessionID)
}

// PauseGoal 停止自动续行。
func (c *TUIClient) PauseGoal(
	ctx context.Context,
	sessionID string,
) (*domain.Goal, error) {
	return c.manager.PauseGoal(ctx, sessionID)
}

// ResumeGoal 重新开始自动续行。
func (c *TUIClient) ResumeGoal(
	ctx context.Context,
	sessionID string,
) (*domain.Goal, error) {
	return c.manager.ResumeGoal(ctx, sessionID)
}

// ClearGoal 删除会话目标。
func (c *TUIClient) ClearGoal(ctx context.Context, sessionID string) error {
	return c.manager.ClearGoal(ctx, sessionID)
}

// CreateGoal 为会话建立目标。
func (c *TUIClient) CreateGoal(
	ctx context.Context,
	sessionID string,
	objective string,
) (*domain.Goal, error) {
	return c.manager.CreateGoal(ctx, sessionID, objective)
}

// UpdateGoalObjective 替换目标的完成标准。
func (c *TUIClient) UpdateGoalObjective(
	ctx context.Context,
	sessionID string,
	objective string,
) (*domain.Goal, error) {
	return c.manager.UpdateGoalObjective(ctx, sessionID, objective)
}

// CompactSession 主动压缩会话历史。
func (c *TUIClient) CompactSession(
	ctx context.Context,
	sessionID string,
) (*domain.ContextCompaction, error) {
	return c.manager.CompactSession(ctx, sessionID)
}

// Shutdown 结束运行并释放会话占用。
func (c *TUIClient) Shutdown(ctx context.Context) error {
	return c.manager.Shutdown(ctx)
}
