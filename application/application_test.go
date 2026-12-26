package application_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/jiawei666/egent/application"
	"github.com/jiawei666/egent/application/agent"
	"github.com/jiawei666/egent/application/collaboration"
	"github.com/jiawei666/egent/application/runtime"
	"github.com/jiawei666/egent/application/sessions"
	"github.com/jiawei666/egent/application/tool"
	"github.com/jiawei666/egent/application/turns"
	agentsession "github.com/jiawei666/egent/domain/agent/session"
	agentturn "github.com/jiawei666/egent/domain/agent/turn"
	convmessage "github.com/jiawei666/egent/domain/conversation/message"
	apperrors "github.com/jiawei666/egent/pkg/errors"
)

// waitingAgent 发布启动事件后等待取消，使并发测试不依赖调度时机。
type waitingAgent struct{ agent.Agent }

func (waitingAgent) Turn(_ context.Context, input agentturn.TurnInput) (agent.TurnStream, error) {
	events := make(chan agentturn.TurnEvent, 1)
	events <- agentturn.TurnEvent{Type: agentturn.EventTurnStarted, TurnID: input.TurnID}
	return &waitingStream{events: events}, nil
}

type waitingStream struct {
	agent.TurnStream
	events chan agentturn.TurnEvent
}

func (s *waitingStream) Recv(context.Context) (agentturn.TurnEvent, error) {
	event, ok := <-s.events
	if !ok {
		return agentturn.TurnEvent{}, context.Canceled
	}
	return event, nil
}

func (s *waitingStream) Close() error {
	close(s.events)
	return nil
}

func Test用例共用会话名额事件与子轮次(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	app := application.NewManager()
	defer app.Shutdown(ctx)
	for _, kind := range []agentsession.AgentType{agentsession.AgentTypeMain, agentsession.AgentTypeSub} {
		if err := app.RegisterAgent(application.AgentRegistration{Type: kind, Agent: waitingAgent{}}); err != nil {
			t.Fatal(err)
		}
	}
	session, err := app.Sessions.CreateSession(ctx, sessions.CreateSessionRequest{AgentType: agentsession.AgentTypeMain})
	if err != nil {
		t.Fatal(err)
	}
	sub, err := app.Events.SubscribeSession(ctx, session.ID)
	if err != nil {
		t.Fatal(err)
	}
	defer sub.Close()
	request := turns.StartTurnRequest{
		SessionID: session.ID,
		Input:     agentturn.TurnInput{Messages: []convmessage.Message{{Role: convmessage.RoleUser, Parts: []convmessage.ContentPart{convmessage.TextPart{Text: "开始"}}}}},
	}
	type result struct {
		handle *runtime.TurnHandle
		err    error
	}
	results := make(chan result, 2)
	for range 2 {
		go func() {
			handle, err := app.Turns.StartTurn(ctx, request)
			results <- result{handle, err}
		}()
	}
	first, second := <-results, <-results
	if first.err != nil {
		first, second = second, first
	}
	if first.err != nil || !errors.Is(second.err, apperrors.ErrRuntimeSessionBusy) {
		t.Fatalf("同一会话应只接受一轮，得到 %v 和 %v", first.err, second.err)
	}
	parentID := first.handle.Info().TurnID
	select {
	case event := <-sub.Events():
		if event.Info.TurnID != parentID || event.Event.Type != agentturn.EventTurnStarted || event.DeliverySeq != 1 {
			t.Fatalf("启动事件不匹配 %+v", event)
		}
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	if _, err := app.ModelContext.CompactSession(ctx, session.ID); !errors.Is(err, apperrors.ErrRuntimeSessionBusy) {
		t.Fatalf("运行中的会话应拒绝压缩，得到 %v", err)
	}
	config := collaboration.SubagentToolConfig{AgentType: agentsession.AgentTypeSub}
	child, err := app.Collaboration.StartSubagent(ctx, tool.ToolExecutionContext{TurnID: parentID}, config, "检查")
	if err != nil {
		t.Fatal(err)
	}
	if child.Info().ParentTurnID != parentID || child.Info().SessionID == session.ID {
		t.Fatalf("子轮次关联不正确 %+v", child.Info())
	}
	if _, err := app.Collaboration.StartSubagent(ctx, tool.ToolExecutionContext{TurnID: child.Info().TurnID}, config, "再次委派"); !errors.Is(err, apperrors.ErrRuntimeSubagentDepth) {
		t.Fatalf("子轮次应拒绝再次委派，得到 %v", err)
	}
	if err := app.Shutdown(ctx); err != nil {
		t.Fatal(err)
	}
	for _, handle := range []*runtime.TurnHandle{first.handle, child} {
		if handle.Status() != agentturn.TurnStatusCanceled {
			t.Fatalf("关机后轮次状态为 %s", handle.Status())
		}
	}
}

func Test取消等待不影响轮次且重复取消只关流一次(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	app := application.NewManager()
	defer app.Shutdown(ctx)
	if err := app.RegisterAgent(application.AgentRegistration{Type: agentsession.AgentTypeMain, Agent: waitingAgent{}}); err != nil {
		t.Fatal(err)
	}
	session, err := app.Sessions.CreateSession(ctx, sessions.CreateSessionRequest{AgentType: agentsession.AgentTypeMain})
	if err != nil {
		t.Fatal(err)
	}
	handle, err := app.Turns.StartTurn(ctx, turns.StartTurnRequest{
		SessionID: session.ID,
		Input: agentturn.TurnInput{Messages: []convmessage.Message{{
			Role: convmessage.RoleUser, Parts: []convmessage.ContentPart{convmessage.TextPart{Text: "开始"}},
		}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	waitCtx, stop := context.WithCancel(ctx)
	stop()
	if _, err := handle.Wait(waitCtx); !errors.Is(err, context.Canceled) || handle.Status() != agentturn.TurnStatusRunning {
		t.Fatalf("取消等待后轮次应继续运行，得到 %s, %v", handle.Status(), err)
	}
	results := make(chan error, 2)
	for range 2 {
		go func() { results <- app.Turns.CancelTurn(ctx, handle.Info().TurnID) }()
	}
	for range 2 {
		select {
		case err := <-results:
			if err != nil {
				t.Fatal(err)
			}
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
	}
	outcome, err := handle.Wait(ctx)
	if err != context.Canceled || outcome.Err != err || outcome.Status != agentturn.TurnStatusCanceled || outcome.Info != handle.Info() {
		t.Fatalf("取消后等待得到 %+v, %v", outcome, err)
	}
}

// goalStore 仅实现创建与首轮未接受时的条件删除。
type goalStore struct {
	agentsession.GoalStore
	goal *agentsession.Goal
}

func (s *goalStore) Create(_ context.Context, goal agentsession.Goal) error {
	goal.Revision = 7
	s.goal = &goal
	return nil
}

func (s *goalStore) Get(context.Context, string) (*agentsession.Goal, error) {
	return s.goal, nil
}

func (s *goalStore) DeleteIfRevision(_ context.Context, id string, revision int64) (bool, error) {
	if s.goal == nil || s.goal.SessionID != id || s.goal.Revision != revision {
		return false, nil
	}
	s.goal = nil
	return true, nil
}

type loadingTools struct{}

func (loadingTools) ToolsLoading() bool { return true }

func Test目标首轮被拒绝时按版本撤销目标(t *testing.T) {
	ctx := context.Background()
	store := &goalStore{}
	app := application.NewManagerWithRepositories(nil, nil, nil, store, nil, nil, nil)
	if err := app.RegisterAgent(application.AgentRegistration{Type: agentsession.AgentTypeMain, Agent: waitingAgent{}}); err != nil {
		t.Fatal(err)
	}
	session, err := app.Sessions.CreateSession(ctx, sessions.CreateSessionRequest{AgentType: agentsession.AgentTypeMain})
	if err != nil {
		t.Fatal(err)
	}
	app.SetToolReadiness(loadingTools{})
	if _, err := app.Goals.CreateGoal(ctx, session.ID, "验证"); !errors.Is(err, apperrors.ErrRuntimeToolsLoading) {
		t.Fatalf("首轮应受工具就绪状态约束，得到 %v", err)
	}
	if store.goal != nil {
		t.Fatalf("目标未撤销 %+v", store.goal)
	}
	if count, err := app.Turns.TurnCount(ctx, session.ID); err != nil || count != 0 {
		t.Fatalf("首轮被拒绝不应占用序号，得到 %d, %v", count, err)
	}
}
