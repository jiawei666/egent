package tui

import (
	"context"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/jiawei666/egent/domain"
)

// TestFirstSubmitCreatesSessionLazily 验证启动时没有会话，首条非空消息才
// 创建会话、建立订阅并启动首轮。
func TestFirstSubmitCreatesSessionLazily(t *testing.T) {
	manager := newTUITestManager(t)
	client := &slashTestClient{manager: manager}
	current := newModel(
		context.Background(),
		client,
		domain.Session{},
		nil,
		Options{
			AgentType:          domain.AgentTypeMain,
			SessionTitle:       "New session",
			InitialInstruction: "system instruction",
			ModelName:          "test-model",
			ContextWindow:      128_000,
			WorkingDirectory:   "/tmp/egent-test",
		},
	)
	current.width = 96
	current.height = 32
	current.ready = true
	current.composer.Focus()
	current.relayout()
	t.Cleanup(current.close)

	if current.sessionID != "" || current.sessionReady {
		t.Fatalf(
			"initial session = %q ready = %t, want no session",
			current.sessionID,
			current.sessionReady,
		)
	}
	if len(client.createdSessions) != 0 {
		t.Fatalf("created sessions = %d before submit, want 0", len(client.createdSessions))
	}

	current.composer.SetValue("   ")
	current.composer.CursorEnd()
	updated, command := current.Update(tea.KeyMsg{Type: tea.KeyEnter})
	current = updated.(*model)
	if command != nil || len(client.createdSessions) != 0 {
		t.Fatalf(
			"blank submit command = %v created sessions = %d, want neither",
			command,
			len(client.createdSessions),
		)
	}

	current.composer.SetValue("first message")
	current.composer.CursorEnd()
	updated, command = current.Update(tea.KeyMsg{Type: tea.KeyEnter})
	current = updated.(*model)
	if command == nil {
		t.Fatal("first submit returned nil command")
	}
	if !current.running || !current.starting {
		t.Fatalf(
			"submit state running=%t starting=%t, want turn startup",
			current.running,
			current.starting,
		)
	}
	if len(client.createdSessions) != 0 {
		t.Fatalf(
			"created sessions = %d before command execution, want 0",
			len(client.createdSessions),
		)
	}

	rawMessage := command()
	message, ok := rawMessage.(sessionReadyMessage)
	if !ok {
		t.Fatalf("first submit command returned %T, want sessionReadyMessage", rawMessage)
	}
	if message.err != nil {
		t.Fatalf("first submit command error = %v", message.err)
	}
	if len(client.createdSessions) != 1 {
		t.Fatalf("created sessions = %d, want 1", len(client.createdSessions))
	}
	if client.createdSessions[0].AgentType != domain.AgentTypeMain {
		t.Fatalf(
			"created session agent type = %q, want main",
			client.createdSessions[0].AgentType,
		)
	}
	if len(client.startedTurns) != 1 ||
		client.startedTurns[0].SessionID != message.session.ID {
		t.Fatalf("started turns = %#v, want first turn on created session", client.startedTurns)
	}
	if message.session.InitialInstruction != "system instruction" {
		t.Fatalf(
			"initial instruction = %q, want configured instruction",
			message.session.InitialInstruction,
		)
	}

	updated, command = current.Update(message)
	current = updated.(*model)
	if command == nil {
		t.Fatal("session ready did not start event listening")
	}
	if !current.sessionReady || current.sessionID != message.session.ID {
		t.Fatalf(
			"session = %q ready = %t, want active created session",
			current.sessionID,
			current.sessionReady,
		)
	}
	if current.subscription == nil || current.events == nil {
		t.Fatal("session ready did not install the event subscription")
	}
	if current.starting || !current.running {
		t.Fatalf(
			"ready state running=%t starting=%t, want running turn",
			current.running,
			current.starting,
		)
	}

	current.running = false
	current.activeTurnID = ""
	current.composer.SetValue("second message")
	current.composer.CursorEnd()
	updated, command = current.Update(tea.KeyMsg{Type: tea.KeyEnter})
	current = updated.(*model)
	if command == nil {
		t.Fatal("second submit returned nil command")
	}
	rawMessage = command()
	batch, ok := rawMessage.(tea.BatchMsg)
	if !ok {
		t.Fatalf("second submit command returned %T, want tea.BatchMsg", rawMessage)
	}
	for _, next := range batch {
		_ = next()
	}
	if len(client.createdSessions) != 1 {
		t.Fatalf(
			"created sessions = %d after second submit, want 1",
			len(client.createdSessions),
		)
	}
	if len(client.startedTurns) != 2 ||
		client.startedTurns[1].SessionID != message.session.ID {
		t.Fatalf(
			"started turns = %#v, want second turn on the same session",
			client.startedTurns,
		)
	}
}
