package turn

import (
	"fmt"
	"sync"

	convmessage "github.com/jiawei666/egent/domain/conversation/message"
	apperrors "github.com/jiawei666/egent/pkg/errors"
)

// InboxTarget 指定注入输入在哪个边界被消费。
type InboxTarget string

const (
	// InboxNextStep 表示在下一次模型步骤前投递输入。
	InboxNextStep InboxTarget = "next_step"
	// InboxNextTurn 表示由 Runtime 在后续轮次中投递输入。
	InboxNextTurn InboxTarget = "next_turn"
)

// Inbox 返回本轮执行器消费的收件箱。投递统一经过轮次状态检查。
func (t *Turn) Inbox() *MessageInbox { return &t.inbox }

// CheckInput 检查本轮是否还能接收输入，包括单独持久化的下一轮输入。
func (t *Turn) CheckInput(target InboxTarget) error {
	if target != "" && target != InboxNextStep && target != InboxNextTurn {
		return fmt.Errorf("runtime: invalid inbox target %q", target)
	}
	if t.Status() != TurnStatusRunning {
		return fmt.Errorf("%w: %s", apperrors.ErrRuntimeTurnNotRunning, t.Info().TurnID)
	}
	return nil
}

// Enqueue 向运行中的轮次投递输入。调用方将投递与取消、结算互斥。
func (t *Turn) Enqueue(target InboxTarget, messages ...convmessage.Message) error {
	if err := t.CheckInput(target); err != nil {
		return err
	}
	t.inbox.push(target, messages...)
	return nil
}

// MessageInbox 保存单轮输入。执行器只在推理步骤之间消费下一步消息。
type MessageInbox struct {
	// mu 保护两个内部队列，使多个生产者可以安全地并发投递输入。
	mu sync.Mutex
	// nextStep 保存下一次模型步骤开始前要消费的消息。
	nextStep []convmessage.Message
	// nextTurn 保存应由 Runtime 开启新轮次消费的消息。
	nextTurn []convmessage.Message
}

// NewMessageInbox 创建一个空的单轮输入队列。
func NewMessageInbox() *MessageInbox {
	return &MessageInbox{}
}

// push 默认加入下一步队列。
func (q *MessageInbox) push(target InboxTarget, messages ...convmessage.Message) {
	if q == nil || len(messages) == 0 {
		return
	}
	if target == "" {
		target = InboxNextStep
	}

	q.mu.Lock()
	defer q.mu.Unlock()

	switch target {
	case InboxNextTurn:
		q.nextTurn = append(q.nextTurn, messages...)
	default:
		q.nextStep = append(q.nextStep, messages...)
	}
}

// DrainNextStep 返回并清空下一步队列中的全部消息。
func (q *MessageInbox) DrainNextStep() []convmessage.Message {
	if q == nil {
		return nil
	}
	q.mu.Lock()
	defer q.mu.Unlock()

	return takeMessages(&q.nextStep)
}

// DrainNextTurn 返回并清空下一轮队列中的全部消息。
func (q *MessageInbox) DrainNextTurn() []convmessage.Message {
	if q == nil {
		return nil
	}
	q.mu.Lock()
	defer q.mu.Unlock()

	return takeMessages(&q.nextTurn)
}

// HasNextStep 报告下一步队列中是否还有待消费消息。
func (q *MessageInbox) HasNextStep() bool {
	if q == nil {
		return false
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	return len(q.nextStep) > 0
}

// HasNextTurn 报告下一轮队列中是否还有待消费消息。
func (q *MessageInbox) HasNextTurn() bool {
	if q == nil {
		return false
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	return len(q.nextTurn) > 0
}

// HasPending 报告任一内部队列是否仍有待消费输入。
func (q *MessageInbox) HasPending() bool {
	if q == nil {
		return false
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	return len(q.nextStep) > 0 || len(q.nextTurn) > 0
}

// takeMessages 原子地取出并清空切片中的消息。
func takeMessages(source *[]convmessage.Message) []convmessage.Message {
	if len(*source) == 0 {
		return nil
	}
	messages := *source
	*source = nil
	return messages
}
