package turns

import (
	"context"
	"fmt"
	"log/slog"
	"strings"

	agentturn "github.com/jiawei666/egent/domain/agent/turn"
	convmessage "github.com/jiawei666/egent/domain/conversation/message"
	apperrors "github.com/jiawei666/egent/pkg/errors"
)

// Interject 向运行中的轮次收件箱注入输入。
func (m *Turns) Interject(ctx context.Context, request InterjectRequest) error {
	if ctx == nil {
		return fmt.Errorf("runtime: context is nil")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if strings.TrimSpace(request.TurnID) == "" {
		return fmt.Errorf("runtime: turn id is required")
	}
	if len(request.Input.Messages) == 0 {
		return fmt.Errorf("runtime: at least one input message is required")
	}
	target := request.Target
	if target == "" {
		target = agentturn.InboxNextStep
	}

	m.state.Mu.RLock()
	handle, exists := m.state.TurnHandles[request.TurnID]
	m.state.Mu.RUnlock()
	if !exists {
		return fmt.Errorf("%w: %s", apperrors.ErrRuntimeTurnNotFound, request.TurnID)
	}

	messages := append([]convmessage.Message(nil), request.Input.Messages...)
	for index := range messages {
		if messages[index].Source.Kind == "" {
			messages[index].Source.Kind = convmessage.MessageSourceUser
		}
	}
	// 下一轮输入先落库：轮次进程崩溃或后续启动失败都不会丢，接受时原子消费。
	if target == agentturn.InboxNextTurn && m.pendingInputs.Persistent() {
		if err := handle.CheckInput(target); err != nil {
			return err
		}
		if _, err := m.pendingInputs.Append(ctx, handle.Info().SessionID, messages); err != nil {
			slog.Warn(
				"pending turn input rejected",
				"session_id", handle.Info().SessionID,
				"turn_id", request.TurnID,
				"error", err,
			)
			return fmt.Errorf("runtime: record pending input: %w", err)
		}
		slog.Info(
			"turn input queued",
			"session_id", handle.Info().SessionID,
			"turn_id", request.TurnID,
			"target", target,
			"pending", true,
		)
		return nil
	}
	if err := handle.Enqueue(target, messages...); err != nil {
		slog.Warn(
			"turn input rejected",
			"session_id", handle.Info().SessionID,
			"turn_id", request.TurnID,
			"target", target,
			"error", err,
		)
		return err
	}
	slog.Info(
		"turn input queued",
		"session_id", handle.Info().SessionID,
		"turn_id", request.TurnID,
		"target", target,
	)
	return nil
}
