package turn

import (
	"fmt"
	"strings"

	agentsession "github.com/jiawei666/egent/domain/agent/session"
	apperrors "github.com/jiawei666/egent/pkg/errors"
)

// CheckDelegation 只允许主智能体发起一层委派。恢复后的子会话可能没有本地父轮次。
func (t TurnInfo) CheckDelegation() error {
	if t.AgentType == agentsession.AgentTypeSub || strings.TrimSpace(t.ParentTurnID) != "" {
		return fmt.Errorf("%w: turn %s is already a subagent turn", apperrors.ErrRuntimeSubagentDepth, t.TurnID)
	}
	return nil
}
