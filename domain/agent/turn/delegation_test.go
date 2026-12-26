package turn

import (
	"errors"
	"testing"

	agentsession "github.com/jiawei666/egent/domain/agent/session"
	apperrors "github.com/jiawei666/egent/pkg/errors"
)

func Test恢复的子会话不能再次委派(t *testing.T) {
	if err := (TurnInfo{AgentType: agentsession.AgentTypeSub}).CheckDelegation(); !errors.Is(err, apperrors.ErrRuntimeSubagentDepth) {
		t.Fatal(err)
	}
	if err := (TurnInfo{AgentType: agentsession.AgentTypeMain, ParentTurnID: "parent"}).CheckDelegation(); !errors.Is(err, apperrors.ErrRuntimeSubagentDepth) {
		t.Fatal(err)
	}
	if err := (TurnInfo{AgentType: agentsession.AgentTypeMain}).CheckDelegation(); err != nil {
		t.Fatal(err)
	}
}
