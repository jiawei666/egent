package domain

import "sync"

// InboxTarget 指定注入输入在哪个边界被消费。
type InboxTarget string

const (
	// InboxNextStep 表示在下一次模型步骤前投递输入。
	InboxNextStep InboxTarget = "next_step"
	// InboxNextTurn 表示由 Runtime 在后续轮次中投递输入。
	InboxNextTurn InboxTarget = "next_turn"
)

// MessageInbox 是 Runtime 持有的单轮输入队列。
//
// Agent 只在模型步骤之间取出下一步消息；把下一步消息升级为新轮次由
// Runtime 负责。
type MessageInbox struct {
	// mu 保护两个内部队列，使多个生产者可以安全地并发投递输入。
	mu sync.Mutex
	// nextStep 保存下一次模型步骤开始前要消费的消息。
	nextStep []Message
	// nextTurn 保存应由 Runtime 开启新轮次消费的消息。
	nextTurn []Message
}

// NewMessageInbox 创建一个空的单轮输入队列。
func NewMessageInbox() *MessageInbox {
	return &MessageInbox{}
}

// Push 把消息加入指定边界的队列；target 为空时默认加入下一步队列。
func (q *MessageInbox) Push(target InboxTarget, messages ...Message) {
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
func (q *MessageInbox) DrainNextStep() []Message {
	if q == nil {
		return nil
	}
	q.mu.Lock()
	defer q.mu.Unlock()

	return takeMessages(&q.nextStep)
}

// DrainNextTurn 返回并清空下一轮队列中的全部消息。
func (q *MessageInbox) DrainNextTurn() []Message {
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
func takeMessages(source *[]Message) []Message {
	if len(*source) == 0 {
		return nil
	}
	messages := *source
	*source = nil
	return messages
}
