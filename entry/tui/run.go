package tui

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"

	tea "github.com/charmbracelet/bubbletea"
)

// run 启动 Bubble Tea 程序；会话在首条消息发送时才创建。
func run(ctx context.Context, client Client, options Options) error {
	if client == nil {
		return fmt.Errorf("tui: client is nil")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	runContext, cancel := context.WithCancel(ctx)
	defer cancel()

	slog.Info(
		"tui started",
		"model", options.ModelName,
		"context_window", options.ContextWindow,
		"workdir", options.WorkingDirectory,
	)

	if options.GitBranch == "" {
		options.GitBranch = detectGitBranch(runContext, options.WorkingDirectory)
	}
	model := newModel(runContext, client, options)
	// 渲染器和程序状态上报共用同一个 writer，保证 OSC 序列不会插进一帧画面。
	// file 必须一并传入：Bubble Tea 用它判断输出是终端，否则不会发窗口尺寸。
	output := &serializedWriter{out: os.Stdout, file: os.Stdout}
	model.programStatus = newProgramStatusReporter(output)
	programOptions := []tea.ProgramOption{
		tea.WithAltScreen(),
		tea.WithMouseCellMotion(),
		// 焦点事件用于在切走标签页时停掉光标闪烁：闪烁每秒两次重绘，
		// 后台标签一直有输出，终端会把它当成仍在运行。
		tea.WithReportFocus(),
		tea.WithContext(runContext),
		tea.WithOutput(output),
	}
	if input := newTerminalInput(); input != nil {
		programOptions = append(programOptions, tea.WithInput(input))
	}
	program := tea.NewProgram(
		model,
		programOptions...,
	)
	_, runErr := program.Run()
	model.close()
	// 外部取消（例如终端把 ctrl+c 当作信号送来）同样是正常退出：走到这里
	// 说明界面已经恢复主屏幕，可以打印告别页。
	canceled := runErr == nil || errors.Is(runErr, tea.ErrProgramKilled)
	if canceled {
		model.writeFarewell(os.Stdout)
	}
	if runErr == nil {
		slog.Info("tui ended", "session_id", model.sessionID)
		return nil
	}
	if !errors.Is(runErr, tea.ErrProgramKilled) {
		slog.Error("tui program failed", "session_id", model.sessionID, "error", runErr)
	}
	return fmt.Errorf("tui: run program: %w", runErr)
}
