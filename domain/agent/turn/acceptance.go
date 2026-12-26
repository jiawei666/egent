package turn

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	agentsession "github.com/jiawei666/egent/domain/agent/session"
	convmessage "github.com/jiawei666/egent/domain/conversation/message"
)

// TurnAcceptance 是一次轮次接受的完整请求。
//
// 事务提交成功才算轮次成立：在此之前不存在轮次记录、序号和已记录输入。
type TurnAcceptance struct {
	// SessionID 是接受轮次的会话。
	SessionID string
	// TurnID 是本次轮次的标识，由调用方生成。
	TurnID string
	// ParentTurnID 是委派或续行的父轮次标识，没有时为空。
	ParentTurnID string
	// agentsession.AgentType 是执行本轮次的 Agent 类型。
	AgentType agentsession.AgentType
	// Trigger 是触发原因。
	Trigger TurnTrigger
	// Inputs 是尚未记录的初始输入；已记录的消息不要再传。
	Inputs []convmessage.Message
	// StartedAt 是接受时间。
	StartedAt time.Time
	// Owner 是提交接受的进程实例标识，用于崩溃后的中断识别。
	Owner string
	// RequestID 是客户端为同一意图生成的重试凭据；空值表示不参与去重。
	//
	// 凭据随接受事务落库：同键同参的重试返回原轮次，不重复写输入、不扣额度，
	// 同键异参拒绝。内核自己发起的轮次（续行、委派、后续输入）不带凭据。
	RequestID string
	// PendingInputIDs 是这次接受要消费的待处理输入标识。
	//
	// 待处理输入在投递时就已落库，接受事务成功才算消费：同一事务删除这些行，
	// 提交失败整体回滚，输入仍可被下一次接受带走。
	PendingInputIDs []string
}

// AcceptedTurn 是提交成功后的事实。
type AcceptedTurn struct {
	// TurnID 是已接受轮次的标识；同键重试时是原轮次。
	TurnID string
	// TurnSequence 是本次轮次在会话内的序号。
	TurnSequence uint64
	// Inputs 是补齐会话、轮次、标识与序号后的输入。
	Inputs []convmessage.Message
	// GoalTurnsStarted 是本次接受后目标已用额度；非目标轮次为 0。
	GoalTurnsStarted int
	// Replayed 表示这次提交命中同键同参的既有凭据，没有写入任何新事实。
	Replayed bool
}

// Validate 校验接受请求的最小前提，不读存储。
func (a TurnAcceptance) Validate() error {
	if strings.TrimSpace(a.SessionID) == "" {
		return fmt.Errorf("runtime: session id is required")
	}
	if strings.TrimSpace(a.TurnID) == "" {
		return fmt.Errorf("runtime: turn id is required")
	}
	switch a.Trigger {
	case TurnTriggerInput, TurnTriggerGoal, TurnTriggerDelegated:
	case "":
		return fmt.Errorf("runtime: turn trigger is required")
	default:
		return fmt.Errorf("runtime: unknown turn trigger %q", a.Trigger)
	}
	// 普通输入轮必须有内容；目标轮的提示由续行逻辑生成，也必须有内容。
	if len(a.Inputs) == 0 {
		return fmt.Errorf("runtime: at least one input message is required")
	}
	for _, message := range a.Inputs {
		if message.SessionID != "" && message.SessionID != a.SessionID {
			return fmt.Errorf(
				"runtime: input message belongs to session %q, not %q",
				message.SessionID,
				a.SessionID,
			)
		}
	}
	return nil
}

// RequestFingerprint 返回这次接受请求的规范化指纹，用于同键重试的比较。
//
// 只取客户端决定的部分（触发原因、父轮次、Agent 类型与输入内容）：轮次标识、
// 序号、消息标识和时间由内核生成，每次重试都不同，进指纹会把同一次意图的重试
// 误判成异参。
func (a TurnAcceptance) RequestFingerprint() (string, error) {
	type inputView struct {
		// Role 是消息角色。
		Role convmessage.Role `json:"role"`
		// Parts 是消息分段，保持原顺序。
		Parts []convmessage.ContentPart `json:"parts"`
		// Source 是宿主侧来源。
		Source convmessage.MessageSource `json:"source"`
	}
	view := struct {
		// ParentTurnID 是父轮次标识。
		ParentTurnID string `json:"parent_turn_id"`
		// agentsession.AgentType 是执行轮次的 Agent 类型。
		AgentType agentsession.AgentType `json:"agent_type"`
		// Trigger 是触发原因。
		Trigger TurnTrigger `json:"trigger"`
		// Inputs 是尚未记录的初始输入。
		Inputs []inputView `json:"inputs"`
	}{
		ParentTurnID: a.ParentTurnID,
		AgentType:    a.AgentType,
		Trigger:      a.Trigger,
	}
	for _, message := range a.Inputs {
		view.Inputs = append(view.Inputs, inputView{
			Role:   message.Role,
			Parts:  message.Parts,
			Source: message.Source,
		})
	}
	encoded, err := json.Marshal(view)
	if err != nil {
		return "", fmt.Errorf("runtime: fingerprint acceptance: %w", err)
	}
	sum := sha256.Sum256(encoded)
	return hex.EncodeToString(sum[:]), nil
}

// UnrecordedInputs 返回尚未记录到日志的输入。
//
// 调用方可能把已在历史里的消息一并传来（例如重连后重提同一批输入）。接受只追加
// 尚未记录的：判断依据是消息标识是否已经在日志里，不能按正文去重——同样的正文
// 可以是两次真实的发言。
func UnrecordedInputs(
	inputs []convmessage.Message,
	recorded func(string) (bool, error),
) ([]convmessage.Message, error) {
	pending := make([]convmessage.Message, 0, len(inputs))
	for _, message := range inputs {
		if message.ID != "" && recorded != nil {
			exists, err := recorded(message.ID)
			if err != nil {
				return nil, err
			}
			if exists {
				continue
			}
		}
		pending = append(pending, message)
	}
	return pending, nil
}
