package sqlite

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/jiawei666/egent/config"
	agentsession "github.com/jiawei666/egent/domain/agent/session"
	agentturn "github.com/jiawei666/egent/domain/agent/turn"
	convmessage "github.com/jiawei666/egent/domain/conversation/message"
	apperrors "github.com/jiawei666/egent/pkg/errors"
)

func Test接受目标轮次重试不重复扣额度且失败不占序号(t *testing.T) {
	original := config.Default
	defer func() { config.Default = original }()
	config.Default.SQLite.Path = filepath.Join(t.TempDir(), "accept.db")
	config.Default.TimeZone.Location = time.UTC
	ctx := context.Background()
	db, err := Open(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	now := time.Now()
	s := agentsession.Session{ID: "session", AgentType: agentsession.AgentTypeMain, CreatedAt: now, UpdatedAt: now}
	if err := db.Sessions.Create(ctx, &s); err != nil {
		t.Fatal(err)
	}
	goal, err := s.SetGoal("检查", now)
	if err != nil {
		t.Fatal(err)
	}
	goal.MaxTurns = 1
	if err := db.Goals.Create(ctx, goal); err != nil {
		t.Fatal(err)
	}
	request := agentturn.TurnAcceptance{SessionID: s.ID, TurnID: "turn", AgentType: s.AgentType, Trigger: agentturn.TurnTriggerGoal, RequestID: "first", StartedAt: now, Inputs: []convmessage.Message{{ID: "input", Role: convmessage.RoleUser, Parts: []convmessage.ContentPart{convmessage.TextPart{Text: "执行"}}}}}
	first, err := db.Turns.AcceptTurn(ctx, request)
	if err != nil || first.GoalTurnsStarted != 1 || first.TurnSequence != 1 {
		t.Fatal(first, err)
	}
	request.TurnID = "another"
	replay, err := db.Turns.AcceptTurn(ctx, request)
	if err != nil || !replay.Replayed || replay.TurnID != first.TurnID {
		t.Fatal(replay, err)
	}
	request.RequestID = "second"
	request.Inputs[0].ID = "input2"
	if _, err := db.Turns.AcceptTurn(ctx, request); !errors.Is(err, apperrors.ErrStorageGoalTurnLimit) {
		t.Fatal(err)
	}
	current, err := db.Sessions.Get(ctx, s.ID)
	if err != nil || current.TurnCount != 1 {
		t.Fatal(current, err)
	}
	saved, err := db.Goals.Get(ctx, s.ID)
	if err != nil || saved == nil || saved.TurnsStarted != 1 {
		t.Fatal(saved, err)
	}
}
