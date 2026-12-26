package turn

import (
	"context"
	"fmt"
	"strings"
)

// Turns 是轮次记录对应用层暴露的领域方法。
//
// 轮次接受事务不走这里：序号、轮次、输入与目标额度要一起提交，端口留在应用层。
type Turns struct {
	// store 是轮次记录的持久化端口。
	store TurnStore
}

// NewTurns 用轮次记录仓储端口构造领域方法。
func NewTurns(store TurnStore) *Turns {
	return &Turns{store: store}
}

// FinishOutcome 返回一次轮次结算要写进记录的终态事实。
//
// 状态、失败原因、最终消息、用量与模型都来自内存结算的结果；落库只记录这份
// 事实，不再回头判断轮次该不该结束。
func FinishOutcome(outcome TurnOutcome) TurnFinish {
	finish := TurnFinish{Status: outcome.Status, At: outcome.FinishedAt}
	if outcome.Err != nil {
		finish.FailureReason = outcome.Err.Error()
	}
	if outcome.Result != nil {
		finish.FinalMessageID = outcome.Result.Message.ID
		finish.Usage = outcome.Result.Usage
		finish.Model = outcome.Result.Model
	}
	return finish
}

// Settle 把轮次的终态事实写进轮次记录。
func (t *Turns) Settle(ctx context.Context, turnID string, finish TurnFinish) error {
	if t == nil || t.store == nil {
		return fmt.Errorf("runtime: turn acceptance store is not configured")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	turnID = strings.TrimSpace(turnID)
	if turnID == "" {
		return fmt.Errorf("runtime: turn id is required")
	}
	return t.store.FinishTurn(ctx, turnID, finish)
}

// Load 按标识读取轮次记录。
func (t *Turns) Load(ctx context.Context, turnID string) (TurnRecord, bool, error) {
	if t == nil || t.store == nil {
		return TurnRecord{}, false, fmt.Errorf("runtime: turn acceptance store is not configured")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return TurnRecord{}, false, err
	}
	return t.store.GetTurn(ctx, turnID)
}

// List 按序号返回会话的轮次记录。
func (t *Turns) List(ctx context.Context, sessionID string) ([]TurnRecord, error) {
	if t == nil || t.store == nil {
		return nil, fmt.Errorf("runtime: turn acceptance store is not configured")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return t.store.ListTurns(ctx, sessionID)
}
