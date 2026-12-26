package kernel

import (
	"fmt"

	"github.com/jiawei666/egent/application"
	"github.com/jiawei666/egent/application/collaboration"
	"github.com/jiawei666/egent/application/tool"
	agentsession "github.com/jiawei666/egent/domain/agent/session"
	"github.com/jiawei666/egent/infrastructure/skills"
	"github.com/jiawei666/egent/infrastructure/tools"
)

// toolRegistries 是主/子 Agent 各自的同步工具集合。
//
// 两张表故意不同：子 Agent 只有编码工具、技能与 send_message，拿不到委派、
// 目标与清单工具，子轮次因此不能再次委派、改判据或替换本轮计划。
type toolRegistries struct {
	// Main 是主 Agent 的工具：编码、技能、目标、清单、委派与父子消息。
	Main *tool.ToolRegistry
	// Subagent 是子 Agent 的工具：编码、技能与 send_message。
	Subagent *tool.ToolRegistry
}

// newToolRegistries 注册主/子 Agent 的内置工具；MCP 工具在启动后另行加入。
//
// 目标与清单工具经应用用例读写，工具不直接碰仓储。函数不启动后台加载：
// 调用方必须在所有同步注册完成之后再启动 MCP，注册表没有并发写保护。
func newToolRegistries(
	manager *application.Manager,
	resolver *skills.Resolver,
) (toolRegistries, error) {
	mainRegistry, err := tools.New()
	if err != nil {
		return toolRegistries{}, fmt.Errorf("create tools: %w", err)
	}
	subagentRegistry, err := tools.New()
	if err != nil {
		return toolRegistries{}, fmt.Errorf("create subagent tools: %w", err)
	}

	// skill 工具在注册表里是静态的，但会话目录在运行中可以变，所以总是注册：
	// 清单按会话目录注入，无技能时调用返回明确的失败结果。
	skillTool := tools.NewSkillTool(resolver)
	if err := mainRegistry.Register(skillTool); err != nil {
		return toolRegistries{}, fmt.Errorf("register skill tool: %w", err)
	}
	if err := subagentRegistry.Register(skillTool); err != nil {
		return toolRegistries{}, fmt.Errorf("register subagent skill tool: %w", err)
	}

	// goal 工具只注册给主 Agent：子 Agent 接的是被委派的单轮任务，
	// 跨轮目标属于会话级别的决定。
	goalTools, err := tools.NewGoalTools(manager.Goals)
	if err != nil {
		return toolRegistries{}, fmt.Errorf("create goal tools: %w", err)
	}
	for _, tool := range goalTools {
		if err := mainRegistry.Register(tool); err != nil {
			return toolRegistries{}, fmt.Errorf("register goal tools: %w", err)
		}
	}

	// 清单也只在主 Agent：子 Agent 接的是被委派的单轮任务，界面上的"本轮计划"
	// 属于正在和人对齐的那个会话。
	todoTool, err := tools.NewTodoTool(manager.Turns)
	if err != nil {
		return toolRegistries{}, fmt.Errorf("create todo tool: %w", err)
	}
	if err := mainRegistry.Register(todoTool); err != nil {
		return toolRegistries{}, fmt.Errorf("register todo tool: %w", err)
	}

	// 主 Agent 持有 subagent 工具，可以在轮次中动态启动子任务。
	subagentTool, err := collaboration.NewSubagentTool(manager.Collaboration, collaboration.SubagentToolConfig{
		ToolName:  "subagent",
		AgentType: agentsession.AgentTypeSub,
		Description: "Delegate an independent, self-contained task to a child agent " +
			"running in its own session. Returns a child turn id immediately.",
	})
	if err != nil {
		return toolRegistries{}, fmt.Errorf("create subagent tool: %w", err)
	}
	if err := mainRegistry.Register(subagentTool); err != nil {
		return toolRegistries{}, fmt.Errorf("register subagent tool: %w", err)
	}

	// 父子 Agent 共用同一个 send_message 工具：target 填 parent/main 时发给
	// 父 Agent，填子轮次标识时发给对应子代理。
	sendMessageTool := collaboration.NewSendMessageTool(manager.Collaboration)
	if err := mainRegistry.Register(sendMessageTool); err != nil {
		return toolRegistries{}, fmt.Errorf("register send_message tool: %w", err)
	}
	if err := subagentRegistry.Register(sendMessageTool); err != nil {
		return toolRegistries{}, fmt.Errorf("register subagent send_message tool: %w", err)
	}
	if err := mainRegistry.Register(collaboration.NewCloseSubagentTool(manager.Collaboration)); err != nil {
		return toolRegistries{}, fmt.Errorf("register close_subagent tool: %w", err)
	}
	if err := mainRegistry.Register(collaboration.NewListSubagentsTool(manager.Collaboration)); err != nil {
		return toolRegistries{}, fmt.Errorf("register list_subagents tool: %w", err)
	}
	return toolRegistries{Main: mainRegistry, Subagent: subagentRegistry}, nil
}
