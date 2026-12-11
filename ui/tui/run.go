package tui

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/jiawei666/egent/contract"
	"github.com/jiawei666/egent/domain"
)

// Run 启动 Bubble Tea 程序；会话在首条消息发送时才创建。
func Run(ctx context.Context, client contract.Client, options contract.Options) error {
	if client == nil {
		return fmt.Errorf("tui: client is nil")
	}
	if options.AgentType == "" {
		return fmt.Errorf("tui: agent type is required")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	runContext, cancel := context.WithCancel(ctx)
	defer cancel()

	slog.Info(
		"tui started",
		"agent_type", options.AgentType,
		"model", options.ModelName,
		"context_window", options.ContextWindow,
		"workdir", options.WorkingDirectory,
	)

	if options.GitBranch == "" {
		options.GitBranch = detectGitBranch(runContext, options.WorkingDirectory)
	}
	model := newModel(runContext, client, domain.Session{}, nil, options)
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
	// 先收尾再打印告别页：释放在 Runtime.Shutdown 里同步完成，告别页说的
	// “下次接着用”才是真的。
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
