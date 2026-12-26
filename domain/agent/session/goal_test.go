package session

import (
	"errors"
	"testing"
	"time"

	apperrors "github.com/jiawei666/egent/pkg/errors"
)

func Test会话目标的接受与关闭(t *testing.T) {
	s := Session{ID: "s"}
	now := time.Unix(100, 0)
	goal, err := s.SetGoal(" 验证 ", now)
	if err != nil || goal.Objective != "验证" || goal.SessionID != s.ID {
		t.Fatal(goal, err)
	}
	s.Goal = &goal
	if _, err := s.SetGoal("覆盖", now); !errors.Is(err, apperrors.ErrRuntimeGoalInProgress) {
		t.Fatal(err)
	}
	paused, err := s.PauseGoal()
	if err != nil || goal.Status != GoalActive {
		t.Fatal(paused, err)
	}
	s.Goal = &paused
	if _, err := s.AcceptGoalTurn(); !errors.Is(err, apperrors.ErrRuntimeGoalInProgress) {
		t.Fatal(err)
	}
	active, err := s.ResumeGoal()
	if err != nil {
		t.Fatal(err)
	}
	active.MaxTurns = 1
	s.Goal = &active
	next, err := s.AcceptGoalTurn()
	if err != nil || next.TurnsStarted != 1 || next.Revision != active.Revision+1 || active.TurnsStarted != 0 {
		t.Fatal(next, err)
	}
	s.Goal = &next
	if _, err := s.AcceptGoalTurn(); !errors.Is(err, apperrors.ErrStorageGoalTurnLimit) {
		t.Fatal(err)
	}
	s.Close(now)
	s.Close(now.Add(time.Minute))
	if _, err := s.AcceptGoalTurn(); !errors.Is(err, apperrors.ErrRuntimeSessionClosed) || s.ClosedAt != now {
		t.Fatal(err)
	}
}
