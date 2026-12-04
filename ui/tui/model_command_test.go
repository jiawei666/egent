package tui

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/jiawei666/egent/domain"
)

// modelSwitchClient 是模型切换测试使用的假客户端。
type modelSwitchClient struct {
	// models 是提供给 /model 面板的模型列表。
	models []string
	// current 是当前模型标识。
	current string
	// window 是当前模型的上下文窗口。
	window int
	// switched 记录最近一次切换到的模型。
	switched string
	// err 是切换返回的错误。
	err error
}

// Models 返回可切换的模型列表。
func (c *modelSwitchClient) Models() []string { return c.models }

// CurrentModel 返回当前模型标识。
func (c *modelSwitchClient) CurrentModel() string { return c.current }

// CurrentContextWindow 返回当前模型的上下文窗口。
func (c *modelSwitchClient) CurrentContextWindow() int { return c.window }

// SetModel 记录切换结果。
func (c *modelSwitchClient) SetModel(name string) error {
	if c.err != nil {
		return c.err
	}
	c.switched = name
	c.current = name
	return nil
}

// newModelSwitchTestModel 创建带模型切换入口的界面模型。
func newModelSwitchTestModel(t *testing.T, switcher ModelSwitcher) *model {
	t.Helper()
	current := newModel(
		context.Background(),
		nil,
		domain.Session{ID: "session-model"},
		nil,
		Options{
			AgentType:     domain.AgentTypeMain,
			ModelName:     "model-a",
			ContextWindow: 128_000,
			ModelSwitcher: switcher,
		},
	)
	current.width = 96
	current.height = 32
	current.ready = true
	current.composer.Focus()
	current.relayout()
	return current
}

// TestModelCommandSwitchesModel 验证 /model 面板能切换模型并刷新底部栏。
func TestModelCommandSwitchesModel(t *testing.T) {
	client := &modelSwitchClient{
		models:  []string{"model-a", "model-b"},
		current: "model-a",
		window:  128_000,
	}
	current := newModelSwitchTestModel(t, client)

	current.setComposerValue("/model")
	current.syncSlashMenu()
	if command := current.acceptSlashSelection(); command != nil {
		t.Fatalf("acceptSlashSelection() command = %v, want nil", command)
	}
	if current.slashMode != slashMenuModels {
		t.Fatalf("slashMode = %v, want slashMenuModels", current.slashMode)
	}
	if current.modelSelection != 0 {
		t.Fatalf("modelSelection = %d, want the current model at index 0", current.modelSelection)
	}
	if menu := current.slashMenuView(current.width); !strings.Contains(menu, textSlashModelTitle) {
		t.Fatalf("slashMenuView() = %q, want it to render the model panel", menu)
	}

	current.moveSlashSelection(1)
	current.acceptSlashSelection()
	if client.switched != "model-b" {
		t.Fatalf("switched = %q, want model-b", client.switched)
	}
	if got := current.modelName; got != "model-b" {
		t.Fatalf("modelName = %q, want model-b", got)
	}
	if current.slashMode != slashMenuHidden {
		t.Fatalf("slashMode = %v, want hidden after switching", current.slashMode)
	}
}

// TestModelCommandReportsSwitchFailure 验证切换失败时保留面板和错误说明。
func TestModelCommandReportsSwitchFailure(t *testing.T) {
	client := &modelSwitchClient{
		models:  []string{"model-a", "model-b"},
		current: "model-a",
		err:     errModelSwitchRejected,
	}
	current := newModelSwitchTestModel(t, client)

	current.setComposerValue("/model")
	current.syncSlashMenu()
	current.acceptSlashSelection()
	current.moveSlashSelection(1)
	current.acceptSlashSelection()

	if current.modelError == nil {
		t.Fatal("modelError = nil, want the switch error to be shown")
	}
	if current.slashMode != slashMenuModels {
		t.Fatalf("slashMode = %v, want the panel to stay open", current.slashMode)
	}
	if got := current.modelName; got != "model-a" {
		t.Fatalf("modelName = %q, want model-a unchanged", got)
	}
}

// TestModelCommandWithoutSwitcher 验证没有切换入口时给出提示而不是空面板。
func TestModelCommandWithoutSwitcher(t *testing.T) {
	current := newModelSwitchTestModel(t, nil)

	current.setComposerValue("/model")
	current.syncSlashMenu()
	current.acceptSlashSelection()

	if current.slashMode != slashMenuHidden {
		t.Fatalf("slashMode = %v, want hidden without a switcher", current.slashMode)
	}
	if len(current.blocks) == 0 {
		t.Fatal("blocks is empty, want a notice about the missing model list")
	}
}

// TestModelCommandAllowsRunning 验证轮次运行中也能切换模型，并提示下一轮生效。
func TestModelCommandAllowsRunning(t *testing.T) {
	client := &modelSwitchClient{
		models:  []string{"model-a", "model-b"},
		current: "model-a",
	}
	current := newModelSwitchTestModel(t, client)
	current.running = true

	current.setComposerValue("/model")
	current.syncSlashMenu()
	matches := current.matchingSlashCommands()
	found := false
	for _, command := range matches {
		if command.name == "model" && command.allowRunning {
			found = true
		}
	}
	if !found {
		t.Fatal("model command is not allowed while running")
	}

	current.acceptSlashSelection()
	current.moveSlashSelection(1)
	current.acceptSlashSelection()
	if client.switched != "model-b" {
		t.Fatalf("switched = %q, want model-b", client.switched)
	}
}

// errModelSwitchRejected 是切换失败测试使用的错误。
var errModelSwitchRejected = errors.New("switch rejected")
