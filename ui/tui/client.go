package tui

import (
	"context"
	"fmt"
	"log/slog"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/jiawei666/egent/domain"
	"github.com/jiawei666/egent/runtime"
)

// Client 是 TUI 使用的最小 Runtime 操作集合。
type Client interface {
	// CreateSession 创建会话并返回持久化后的会话。
	CreateSession(
		ctx context.Context,
		request runtime.CreateSessionRequest,
	) (domain.Session, error)
	// SubscribeSession 订阅会话在创建之后发布的轮次事件。
	SubscribeSession(
		ctx context.Context,
		sessionID string,
	) (*runtime.SessionSubscription, error)
	// StartTurn 启动一个 Agent 轮次。
	StartTurn(
		ctx context.Context,
		request runtime.StartTurnRequest,
	) (*runtime.TurnHandle, error)
	// Interject 向运行中的轮次注入输入。
	Interject(ctx context.Context, request runtime.InterjectRequest) error
	// CancelTurn 取消运行中的轮次。
	CancelTurn(ctx context.Context, turnID string) error
}

// Options 描述启动 TUI 所需的展示和会话参数。
type Options struct {
	// AgentName 是轮次使用的已注册 Agent 名称。
	AgentName string
	// SessionTitle 是新建会话的标题。
	SessionTitle string
	// InitialInstruction 是新建会话的基础系统指令。
	InitialInstruction string
	// ModelName 是状态栏展示的模型名称。
	ModelName string
	// WorkingDirectory 是状态栏展示的工作目录。
	WorkingDirectory string
	// LogPath 是进程日志文件路径。
	LogPath string
}

// Run 创建会话、订阅事件并启动 Bubble Tea 程序。
func Run(ctx context.Context, client Client, options Options) error {
	if client == nil {
		return fmt.Errorf("tui: client is nil")
	}
	if options.AgentName == "" {
		return fmt.Errorf("tui: agent name is required")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	runContext, cancel := context.WithCancel(ctx)
	defer cancel()

	session, err := client.CreateSession(runContext, runtime.CreateSessionRequest{
		Title:              options.SessionTitle,
		InitialInstruction: options.InitialInstruction,
	})
	if err != nil {
		return fmt.Errorf("tui: create session: %w", err)
	}
	slog.Info(
		"tui session started",
		"session_id", session.ID,
		"agent", options.AgentName,
		"model", options.ModelName,
		"workdir", options.WorkingDirectory,
	)
	subscription, err := client.SubscribeSession(runContext, session.ID)
	if err != nil {
		return fmt.Errorf("tui: subscribe session: %w", err)
	}
	defer subscription.Close()

	model := newModel(runContext, client, session, subscription, options)
	programOptions := []tea.ProgramOption{
		tea.WithAltScreen(),
		tea.WithMouseCellMotion(),
		tea.WithContext(runContext),
	}
	if input := newTerminalInput(); input != nil {
		programOptions = append(programOptions, tea.WithInput(input))
	}
	program := tea.NewProgram(
		model,
		programOptions...,
	)
	if _, err := program.Run(); err != nil {
		slog.Error("tui program failed", "session_id", session.ID, "error", err)
		return fmt.Errorf("tui: run program: %w", err)
	}
	slog.Info("tui session ended", "session_id", session.ID)
	return nil
}
