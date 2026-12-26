package kernel

import (
	"fmt"

	"github.com/jiawei666/egent/application"
	"github.com/jiawei666/egent/application/agent"
	"github.com/jiawei666/egent/application/tool"
	agentsession "github.com/jiawei666/egent/domain/agent/session"
	convhistory "github.com/jiawei666/egent/domain/conversation/history"
	"github.com/jiawei666/egent/domain/conversation/modelcontext"
)

// registerAgent 按类型共享上下文校准，每轮按会话工具快照创建独立的 Agent。
func (a *host) registerAgent(manager *application.Manager, kind agentsession.AgentType, registry *tool.ToolRegistry, description, instruction string) error {
	contexts, err := modelcontext.NewManager(a.contextConfig)
	if err != nil {
		return fmt.Errorf("prepare %s context: %w", kind, err)
	}
	newAgent := func(tools *tool.ToolRegistry) (agent.Agent, error) {
		// 模型、窗口和摘要器从同一次选择生成，轮次中途切换仅影响后续轮次。
		name, limits := a.agentModel(kind == agentsession.AgentTypeSub)
		return agent.NewReActAgent(agent.ReActConfig{
			Description:          description,
			Instruction:          instruction,
			RuntimeContext:       a.runtimeContext,
			RuntimeContextFor:    a.runtimeContextFor,
			ModelName:            name,
			ModelLimits:          limits,
			Model:                a.model,
			Tools:                tools,
			Middlewares:          a.middlewares,
			ContextManager:       contexts,
			Summarizer:           agent.NewLLMSummarizer(a.summaryModel, name),
			Messages:             convhistory.NewMessages(a.db.Messages),
			Checkpoints:          modelcontext.NewCheckpoints(a.db.Compactions),
			MaxTokens:            a.cfg.LLM.MaxTokens,
			Streaming:            true,
			WebSearch:            a.cfg.LLM.WebSearch,
			MaxParallelToolCalls: maxParallelToolCalls,
		})
	}
	initial, err := newAgent(registry)
	if err != nil {
		return fmt.Errorf("create %s agent: %w", kind, err)
	}
	return manager.RegisterAgent(application.AgentRegistration{
		Type: kind, Agent: initial, Tools: registry, NewAgent: newAgent,
	})
}
