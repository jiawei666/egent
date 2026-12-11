package app

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"sync"

	"github.com/jiawei666/egent/adapters/llm"
	"github.com/jiawei666/egent/config"
	"github.com/jiawei666/egent/domain"
)

// modelChoice 保存本进程当前选中的模型、能力限制和可切换的模型列表。
//
// 它是一个进程级选择：切换后下一次构造 Agent 时生效，已经构建好的 Agent
// 仍按启动时的模型跑完当前轮次。
type modelChoice struct {
	// mu 保护以下字段的并发读写。
	mu sync.RWMutex
	// name 是当前选中的模型标识。
	name string
	// limits 是当前模型的上下文窗口和输出上限。
	limits domain.ModelLimits
	// available 是提供商返回的可切换模型列表，保持提供商顺序。
	available []string
	// windows 是网关在模型列表里上报的上下文窗口，按模型标识索引。
	windows map[string]int
}

// snapshot 返回当前模型及其能力限制的副本。
func (c *modelChoice) snapshot() (string, domain.ModelLimits) {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.name, c.limits
}

// models 返回可切换模型的副本。
func (c *modelChoice) models() []string {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return append([]string(nil), c.available...)
}

// windowFor 返回网关为指定模型上报的上下文窗口；没有时返回 0。
func (c *modelChoice) windowFor(name string) int {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.windows[name]
}

// selectModel 切换当前模型和限制。
func (c *modelChoice) selectModel(name string, limits domain.ModelLimits) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.name = name
	c.limits = limits
}

// initModelSelection 在启动时确定模型：环境变量、本机选中记录、配置里的
// 遗留模型名依次优先，都没有时选择提供商返回列表的第一项。
func (a *Application) initModelSelection(ctx context.Context) error {
	available, listErr := llm.ListModels(ctx)
	if listErr != nil {
		slog.Warn(
			"list models failed",
			"provider", string(a.cfg.LLM.Provider),
			"error", listErr,
		)
	}

	// 开发模式只认环境变量和模型列表，不读写用户目录下的选中记录，
	// 避免调试运行时污染本机选择。
	state := config.State{}
	if !a.cfg.DevMode {
		loaded, stateErr := config.LoadState()
		if stateErr != nil {
			slog.Warn("load state failed", "error", stateErr)
		} else {
			state = loaded
		}
	}

	// 网关通常在模型列表里上报真实窗口，它比内置模型表更贴近实际部署；
	// 读不到时保留空表，由内置模型表兜底。
	windows, windowErr := llm.ModelContextWindows(ctx)
	if windowErr != nil {
		slog.Warn(
			"list model context windows failed",
			"provider", string(a.cfg.LLM.Provider),
			"error", windowErr,
		)
	}

	name, err := resolveStartupModel(a.cfg.LLM, state.Model, available)
	if err != nil {
		return err
	}
	a.models = &modelChoice{
		name:      name,
		available: available,
		windows:   windows,
	}
	limits, windowSource := a.limitsWithSource(name)
	a.models.limits = limits
	slog.Info(
		"model selected",
		"model", name,
		"context_window", limits.ContextWindow,
		"context_window_source", windowSource,
		"available", len(available),
	)

	if state.Model == name || a.cfg.DevMode {
		return nil
	}
	if err := config.SaveState(config.State{Model: name}); err != nil {
		slog.Warn("save state failed", "error", err)
	}
	return nil
}

// resolveStartupModel 按优先级确定启动模型。
func resolveStartupModel(
	settings config.LLM,
	recorded string,
	available []string,
) (string, error) {
	switch {
	case settings.ModelFromEnv:
		return settings.Model, nil
	case strings.TrimSpace(recorded) != "":
		return strings.TrimSpace(recorded), nil
	case strings.TrimSpace(settings.Model) != "":
		return strings.TrimSpace(settings.Model), nil
	case len(available) > 0:
		return available[0], nil
	default:
		return "", fmt.Errorf(
			"无法确定要使用的模型：提供商没有返回可用模型，也没有本机选中记录\n"+
				"  请检查网络与 %s 配置，或用 %s 指定模型",
			"llm.api_key",
			"EGENT_LLM_MODEL",
		)
	}
}

// limitsFor 按模型名解析上下文窗口，输出上限沿用配置的固定值。
func (a *Application) limitsFor(name string) domain.ModelLimits {
	limits, _ := a.limitsWithSource(name)
	return limits
}

// limitsWithSource 解析上下文窗口并报告来源。
//
// 顺序是「网关上报 > 内置模型表」：网关知道自己后面接的是什么部署，官方地址
// 不返回窗口信息时再由内置表兜底。来源写进启动日志，排查时一眼能看出窗口是
// 谁给的。
func (a *Application) limitsWithSource(name string) (domain.ModelLimits, string) {
	window := config.ContextWindowFor(name)
	source := "catalog"
	if a.models != nil {
		if reported := a.models.windowFor(name); reported > 0 {
			window = reported
			source = "gateway"
		}
	}
	return domain.ModelLimits{
		ContextWindow:   window,
		MaxOutputTokens: a.cfg.LLM.MaxTokens,
	}, source
}

// CurrentModel 返回当前选中的模型标识。
func (a *Application) CurrentModel() string {
	if a.models == nil {
		return a.cfg.LLM.Model
	}
	name, _ := a.models.snapshot()
	return name
}

// CurrentContextWindow 返回当前模型的上下文窗口 token 上限。
func (a *Application) CurrentContextWindow() int {
	if a.models == nil {
		return a.cfg.LLM.ContextWindow
	}
	_, limits := a.models.snapshot()
	return limits.ContextWindow
}

// Models 返回可切换的模型列表。
func (a *Application) Models() []string {
	if a.models == nil {
		return nil
	}
	return a.models.models()
}

// SetModel 切换当前模型，并记录到本机状态供下次启动沿用。
//
// 切换只影响之后启动的轮次：正在运行的轮次已经构造好 Agent，继续按原模型
// 跑完，避免同一轮次跨模型续写历史里的推理数据。
func (a *Application) SetModel(name string) error {
	name = strings.TrimSpace(name)
	if name == "" {
		return fmt.Errorf("app: model name is required")
	}
	if a.models == nil {
		return fmt.Errorf("app: model selection is not initialized")
	}
	a.models.selectModel(name, a.limitsFor(name))
	slog.Info("model switched", "model", name)
	if a.cfg.DevMode {
		return nil
	}
	if err := config.SaveState(config.State{Model: name}); err != nil {
		return fmt.Errorf("app: save model selection: %w", err)
	}
	return nil
}
