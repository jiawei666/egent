package kernel

import (
	"context"
	"errors"
	"io"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"connectrpc.com/connect"

	"github.com/jiawei666/egent/application"
	"github.com/jiawei666/egent/application/agent"
	"github.com/jiawei666/egent/config"
	agentsession "github.com/jiawei666/egent/domain/agent/session"
	agenttool "github.com/jiawei666/egent/domain/agent/tool"
	agentturn "github.com/jiawei666/egent/domain/agent/turn"
	convmessage "github.com/jiawei666/egent/domain/conversation/message"
	"github.com/jiawei666/egent/domain/conversation/modelcontext"
	"github.com/jiawei666/egent/infrastructure/sqlite"
	"github.com/jiawei666/egent/pkg/buildid"
	egentv2 "github.com/jiawei666/egent/proto/egent/v2"
	"github.com/jiawei666/egent/proto/egent/v2/egentv2connect"
)

// editAgent 直奔主题地发一次带参数与文件改动的工具调用，绕过模型与真实工具。
type editAgent struct{ agent.Agent }

func (editAgent) Turn(_ context.Context, input agentturn.TurnInput) (agent.TurnStream, error) {
	call := convmessage.ToolCallPart{
		CallID:    "call-1",
		Name:      "edit",
		Arguments: []byte(`{"path":"README.md"}`),
	}
	events := make(chan agentturn.TurnEvent, 5)
	events <- agentturn.TurnEvent{Type: agentturn.EventTurnStarted, TurnID: input.TurnID, Sequence: 1}
	events <- agentturn.TurnEvent{
		Type: agentturn.EventToolStarted, TurnID: input.TurnID, StepIndex: 1, Sequence: 2,
		ToolCall: &call,
	}
	events <- agentturn.TurnEvent{
		Type: agentturn.EventToolCompleted, TurnID: input.TurnID, StepIndex: 1, Sequence: 3,
		ToolCall: &call,
		ToolResult: &agenttool.ToolResult{
			CallID:  "call-1",
			Content: "Successfully replaced 1 block(s) in README.md.",
			FileChanges: []agenttool.FileChange{{
				Path:         "README.md",
				Kind:         agenttool.FileChangeUpdated,
				UnifiedDiff:  "@@ -1 +1 @@\n-old\n+new\n",
				AddedLines:   1,
				RemovedLines: 1,
			}},
		},
	}
	events <- agentturn.TurnEvent{
		Type: agentturn.EventTurnCompleted, TurnID: input.TurnID, Sequence: 4,
		Result: &agentturn.TurnResult{
			Model: "test-model",
			Usage: modelcontext.LLMUsage{InputTokens: 10, OutputTokens: 2, CachedInputTokens: 4},
		},
	}
	close(events)
	return &editStream{events: events}, nil
}

type editStream struct {
	agent.TurnStream
	events chan agentturn.TurnEvent
}

func (s *editStream) Recv(context.Context) (agentturn.TurnEvent, error) {
	event, ok := <-s.events
	if !ok {
		return agentturn.TurnEvent{}, io.EOF
	}
	return event, nil
}

func (s *editStream) Close() error { return nil }

// Test工具调用经内核协议流送达客户端 是「界面看不到命令参数与 diff」的端到端守卫：
// 走完整的内核装配、事件广播与协议翻译，客户端拿不到 arguments_json 或 file_changes
// 就说明翻译又丢字段了。
func Test工具调用经内核协议流送达客户端(t *testing.T) {
	dir := t.TempDir()
	original := config.Default
	defer func() { config.Default = original }()
	config.Default.SQLite.Path = filepath.Join(dir, "test.db")
	config.Default.TimeZone.Location = time.UTC

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	db, err := sqlite.Open(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := db.Close(); err != nil {
			t.Fatal(err)
		}
	}()
	app := application.NewManagerWithRepositories(db.Sessions, db.Messages, db.Compactions, db.Goals, db.Todos, db.Turns, db.Pending)
	defer app.Shutdown(ctx)
	if err := app.RegisterAgent(application.AgentRegistration{Type: agentsession.AgentTypeMain, Agent: editAgent{}}); err != nil {
		t.Fatal(err)
	}

	h := &host{db: db, workingDirectory: dir}
	service := httptest.NewServer(h.handler(app, func() {}))
	defer service.Close()

	sessions := egentv2connect.NewSessionServiceClient(service.Client(), service.URL)
	created, err := sessions.CreateSession(ctx, connect.NewRequest(&egentv2.CreateSessionRequest{Title: "工具展示"}))
	if err != nil {
		t.Fatal(err)
	}
	sessionID := created.Msg.GetSession().GetId()

	stream, err := egentv2connect.NewEventServiceClient(service.Client(), service.URL).
		WatchEvents(ctx, connect.NewRequest(&egentv2.WatchEventsRequest{SessionId: sessionID}))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = stream.Close() }()
	if !stream.Receive() {
		t.Fatalf("没有收到就绪帧：%v", stream.Err())
	}

	turns := egentv2connect.NewTurnServiceClient(service.Client(), service.URL)
	if _, err := turns.StartTurn(ctx, connect.NewRequest(&egentv2.StartTurnRequest{
		SessionId: sessionID,
		Inputs: []*egentv2.UserInput{{
			Parts: []*egentv2.InputPart{{Value: &egentv2.InputPart_Text{Text: "改一下 README"}}},
		}},
	})); err != nil {
		t.Fatal(err)
	}

	var (
		started   *egentv2.ToolCall
		completed *egentv2.ToolResult
		finished  *egentv2.Turn
	)
	for started == nil || completed == nil || finished == nil {
		if !stream.Receive() {
			t.Fatalf("事件流提前结束：%v", stream.Err())
		}
		if errors.Is(stream.Err(), io.EOF) {
			break
		}
		event := stream.Msg().GetEvent()
		switch payload := event.GetPayload().(type) {
		case *egentv2.SessionEvent_ToolStarted:
			started = payload.ToolStarted
		case *egentv2.SessionEvent_ToolCompleted:
			completed = payload.ToolCompleted
		case *egentv2.SessionEvent_TurnFinished:
			finished = payload.TurnFinished
		}
	}

	if started.GetArgumentsJson() != `{"path":"README.md"}` {
		t.Errorf("工具开始事件参数 = %q，期望带路径", started.GetArgumentsJson())
	}
	if len(completed.GetFileChanges()) != 1 {
		t.Fatalf("工具完成事件文件改动数 = %d，期望 1", len(completed.GetFileChanges()))
	}
	change := completed.GetFileChanges()[0]
	if change.GetPath() != "README.md" || change.GetUnifiedDiff() != "@@ -1 +1 @@\n-old\n+new\n" {
		t.Errorf("文件改动 = %v，期望带路径与 diff", change)
	}
	if finished.GetUsage().GetCachedInputTokens() != 4 {
		t.Errorf("终态轮次缓存输入 = %d，期望 4", finished.GetUsage().GetCachedInputTokens())
	}

	// 客户端靠这两个字段发现由另一个构建启动的内核。
	info, err := egentv2connect.NewSystemServiceClient(service.Client(), service.URL).
		GetInfo(ctx, connect.NewRequest(&egentv2.GetInfoRequest{}))
	if err != nil {
		t.Fatal(err)
	}
	if info.Msg.GetBuildId() != buildid.Self() {
		t.Errorf("内核构建标识 = %q，期望当前可执行文件的 %q", info.Msg.GetBuildId(), buildid.Self())
	}
	if info.Msg.GetPid() != uint32(os.Getpid()) {
		t.Errorf("内核进程号 = %d，期望 %d", info.Msg.GetPid(), os.Getpid())
	}
}
