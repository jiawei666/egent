package kernel

import (
	"context"
	"errors"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"connectrpc.com/connect"

	"github.com/jiawei666/egent/application"
	"github.com/jiawei666/egent/application/agent"
	"github.com/jiawei666/egent/config"
	agentsession "github.com/jiawei666/egent/domain/agent/session"
	convmessage "github.com/jiawei666/egent/domain/conversation/message"
	"github.com/jiawei666/egent/infrastructure/sqlite"
	apperrors "github.com/jiawei666/egent/pkg/errors"
	egentv2 "github.com/jiawei666/egent/proto/egent/v2"
	"github.com/jiawei666/egent/proto/egent/v2/egentv2connect"
)

// sessionAgent 只用于注册会话类型，读取历史不应触发推理。
type sessionAgent struct{ agent.Agent }

func Test协议会话与历史共用持久化状态(t *testing.T) {
	dir := t.TempDir()
	original := config.Default
	defer func() { config.Default = original }()
	config.Default.SQLite.Path = filepath.Join(dir, "test.db")
	config.Default.TimeZone.Location = time.UTC
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	var id string
	for round := 0; round < 2; round++ {
		func() {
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
			if err := app.RegisterAgent(application.AgentRegistration{Type: agentsession.AgentTypeMain, Agent: sessionAgent{}}); err != nil {
				t.Fatal(err)
			}
			h := &host{db: db, workingDirectory: dir}
			service := httptest.NewServer(h.handler(app, func() {}))
			defer service.Close()
			if round == 0 {
				sessions := egentv2connect.NewSessionServiceClient(service.Client(), service.URL)
				created, err := sessions.CreateSession(ctx, connect.NewRequest(&egentv2.CreateSessionRequest{Title: "历史"}))
				if err != nil {
					t.Fatal(err)
				}
				id = created.Msg.Session.Id
				if id == "" {
					t.Fatal("没有会话标识")
				}
				_, err = db.Messages.Append(ctx, []convmessage.Message{{ID: "message", SessionID: id, Role: convmessage.RoleUser, Parts: []convmessage.ContentPart{convmessage.TextPart{Text: "记录"}}}})
				if err != nil {
					t.Fatal(err)
				}
			}
			if round == 1 {
				if err := app.Sessions.CloseSession(ctx, id); err != nil {
					t.Fatal(err)
				}
				if _, err := app.Goals.CreateGoal(ctx, id, "检查"); !errors.Is(err, apperrors.ErrRuntimeSessionClosed) {
					t.Fatal(err)
				}
				if goal, err := db.Goals.Get(ctx, id); err != nil || goal != nil {
					t.Fatal(goal, err)
				}
			}
			history := egentv2connect.NewConversationServiceClient(service.Client(), service.URL)
			records, err := history.ListMessages(ctx, connect.NewRequest(&egentv2.ListMessagesRequest{SessionId: id}))
			if err != nil {
				t.Fatal(err)
			}
			if len(records.Msg.Messages) != 1 || records.Msg.ThroughSequence != 1 {
				t.Fatalf("第 %d 次加载历史异常 %v", round+1, records.Msg)
			}
		}()
	}
}
