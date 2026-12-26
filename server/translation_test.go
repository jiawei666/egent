package server

import (
	"errors"
	"testing"
	"time"

	agenttool "github.com/jiawei666/egent/domain/agent/tool"
	agentturn "github.com/jiawei666/egent/domain/agent/turn"
	convmessage "github.com/jiawei666/egent/domain/conversation/message"
	"github.com/jiawei666/egent/domain/conversation/modelcontext"
	egentv2 "github.com/jiawei666/egent/proto/egent/v2"
)

// fixedTime 是翻译测试用的固定时间，避开当前时间带来的不稳定。
var fixedTime = time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)

// Test协议翻译保留工具与轮次信息 用一个用例钉住整层翻译：事件与历史里的
// 工具参数、结果分段、文件改动、终态原因、用量和检查点，任何一项被漏掉，
// 客户端界面上对应的内容就整块消失。
func Test协议翻译保留工具与轮次信息(t *testing.T) {
	t.Run("工具调用参数随事件与历史送达", func(t *testing.T) {
		arguments := `{"path":"README.md","offset":40}`
		call := convmessage.ToolCallPart{
			CallID:    "call-1",
			Name:      "read",
			Arguments: []byte(arguments),
		}

		started := sessionEvent(agentturn.SessionEvent{
			SessionID: "session-1",
			Event: agentturn.TurnEvent{
				Type:     agentturn.EventToolStarted,
				TurnID:   "turn-1",
				ToolCall: &call,
			},
		}).GetToolStarted()
		if started == nil {
			t.Fatal("事件没有携带工具调用")
		}
		if started.GetName() != "read" || started.GetArgumentsJson() != arguments {
			t.Errorf("工具调用 = %v，期望保留名称与原始参数", started)
		}

		message := messageValue(convmessage.Message{
			ID:       "message-1",
			Role:     convmessage.RoleAssistant,
			Parts:    []convmessage.ContentPart{call},
			Sequence: 1,
		})
		if len(message.GetParts()) != 1 {
			t.Fatalf("历史消息分段数 = %d，期望 1", len(message.GetParts()))
		}
		historyCall := message.GetParts()[0].GetToolCall()
		if historyCall == nil || historyCall.GetArgumentsJson() != arguments {
			t.Errorf("历史工具调用 = %v，期望保留参数", historyCall)
		}
	})

	t.Run("工具完成事件带文件改动与输出分段", func(t *testing.T) {
		completed := sessionEvent(agentturn.SessionEvent{
			Event: agentturn.TurnEvent{
				Type: agentturn.EventToolCompleted,
				ToolResult: &agenttool.ToolResult{
					CallID:       "call-1",
					Content:      "Successfully replaced 1 block(s) in a.go.",
					ContentParts: []convmessage.ContentPart{convmessage.TextPart{Text: "附加说明"}},
					FileChanges: []agenttool.FileChange{{
						Path:         "a.go",
						Kind:         agenttool.FileChangeUpdated,
						UnifiedDiff:  "@@ -1 +1 @@\n-old\n+new\n",
						AddedLines:   1,
						RemovedLines: 1,
					}},
				},
			},
		}).GetToolCompleted()
		if completed == nil {
			t.Fatal("事件没有携带工具结果")
		}
		changes := completed.GetFileChanges()
		if len(changes) != 1 {
			t.Fatalf("文件改动数 = %d，期望 1", len(changes))
		}
		change := changes[0]
		if change.GetPath() != "a.go" ||
			change.GetKind() != egentv2.FileChangeKind_FILE_CHANGE_KIND_UPDATED ||
			change.GetUnifiedDiff() != "@@ -1 +1 @@\n-old\n+new\n" ||
			change.GetAddedLines() != 1 || change.GetRemovedLines() != 1 {
			t.Errorf("文件改动 = %v，期望原样保留路径、种类、diff 与行数", change)
		}
		if len(completed.GetParts()) != 1 || completed.GetParts()[0].GetText() != "附加说明" {
			t.Errorf("输出分段 = %v，期望保留一条附加说明", completed.GetParts())
		}
	})

	t.Run("终态与失败事件带原因和用量", func(t *testing.T) {
		failed := sessionEvent(agentturn.SessionEvent{
			Event: agentturn.TurnEvent{
				Type:       agentturn.EventTurnFailed,
				OccurredAt: fixedTime,
				Err:        errors.New("model request failed"),
			},
		}).GetTurnFinished()
		if failed == nil {
			t.Fatal("失败事件没有携带终态轮次")
		}
		if failed.GetStatus() != egentv2.TurnStatus_TURN_STATUS_FAILED {
			t.Errorf("轮次状态 = %v，期望失败", failed.GetStatus())
		}
		if failed.GetFailure().GetMessage() != "model request failed" {
			t.Errorf("失败原因 = %q，期望保留原错误", failed.GetFailure().GetMessage())
		}
		if failed.GetEndedAt().AsTime() != fixedTime {
			t.Errorf("结束时间 = %v，期望 %v", failed.GetEndedAt().AsTime(), fixedTime)
		}

		completed := sessionEvent(agentturn.SessionEvent{
			Event: agentturn.TurnEvent{
				Type:       agentturn.EventTurnCompleted,
				OccurredAt: fixedTime,
				Result: &agentturn.TurnResult{
					Message: convmessage.Message{ID: "message-1"},
					Model:   "test-model",
					Usage: modelcontext.LLMUsage{
						InputTokens:       100,
						OutputTokens:      20,
						TotalTokens:       120,
						CachedInputTokens: 80,
					},
				},
			},
		}).GetTurnFinished()
		if completed == nil {
			t.Fatal("完成事件没有携带终态轮次")
		}
		if completed.GetModel() != "test-model" || completed.GetFinalMessageId() != "message-1" {
			t.Errorf("终态轮次 = %v，期望保留模型与最终消息标识", completed)
		}
		if completed.GetUsage().GetCachedInputTokens() != 80 {
			t.Errorf("缓存输入 = %d，期望 80", completed.GetUsage().GetCachedInputTokens())
		}
	})

	t.Run("压缩失败与模型完成事件保留原因和缓存用量", func(t *testing.T) {
		compaction := sessionEvent(agentturn.SessionEvent{
			Event: agentturn.TurnEvent{
				Type: agentturn.EventContextCompactionFailed,
				Err:  errors.New("no budget"),
			},
		}).GetContextCompactionFailed()
		if compaction == nil || compaction.GetMessage() != "no budget" {
			t.Errorf("压缩失败 = %v，期望保留失败原因", compaction)
		}

		completed := sessionEvent(agentturn.SessionEvent{
			Event: agentturn.TurnEvent{
				Type:  agentturn.EventModelCompleted,
				Usage: &modelcontext.LLMUsage{InputTokens: 10, OutputTokens: 2, CachedInputTokens: 7},
			},
		}).GetModelCompleted()
		if completed == nil || completed.GetUsage().GetCachedInputTokens() != 7 {
			t.Errorf("模型完成 = %v，期望保留缓存用量", completed)
		}
	})

	t.Run("消息分段保留所有分段种类", func(t *testing.T) {
		message := messageValue(convmessage.Message{
			ID:   "message-1",
			Role: convmessage.RoleTool,
			Parts: []convmessage.ContentPart{
				convmessage.ToolResultPart{
					CallID:  "call-1",
					Content: "Successfully wrote to a.go",
					ContentParts: []convmessage.ContentPart{
						convmessage.TextPart{Text: "附加说明"},
					},
					IsError: true,
				},
				convmessage.ReasoningPart{Content: "想一下", Provider: "test"},
				convmessage.WebSearchPart{
					CallID:   "search-1",
					Query:    "egent",
					Status:   "completed",
					Provider: "test",
					Results: []convmessage.WebSearchResult{
						{URL: "https://example.com", Title: "示例", Snippet: "摘要", PageAge: "1 天"},
					},
				},
			},
		})

		parts := message.GetParts()
		if len(parts) != 3 {
			t.Fatalf("分段数 = %d，期望 3", len(parts))
		}
		result := parts[0].GetToolResult()
		if result == nil {
			t.Fatalf("工具结果分段没有翻译：%v", parts[0])
		}
		if result.GetCallId() != "call-1" || result.GetContent() != "Successfully wrote to a.go" ||
			!result.GetIsError() {
			t.Errorf("工具结果 = %v，期望保留调用标识、正文和失败标记", result)
		}
		if len(result.GetParts()) != 1 || result.GetParts()[0].GetText() != "附加说明" {
			t.Errorf("工具结果附加分段 = %v，期望保留一条附加说明", result.GetParts())
		}
		reasoning := parts[1].GetReasoning()
		if reasoning == nil || reasoning.GetText() != "想一下" || reasoning.GetProvider() != "test" {
			t.Errorf("推理分段 = %v，期望保留正文与提供商", reasoning)
		}
		search := parts[2].GetWebSearch()
		if search == nil || search.GetQuery() != "egent" {
			t.Fatalf("联网搜索分段 = %v，期望保留查询", search)
		}
		if len(search.GetResults()) != 1 ||
			search.GetResults()[0].GetUrl() != "https://example.com" ||
			search.GetResults()[0].GetSnippet() != "摘要" ||
			search.GetResults()[0].GetPageAge() != "1 天" {
			t.Errorf("搜索结果 = %v，期望保留链接、摘要与时间描述", search.GetResults())
		}
	})

	t.Run("轮次与检查点保留缓存用量和创建时间", func(t *testing.T) {
		usage := modelcontext.LLMUsage{
			InputTokens:       100,
			OutputTokens:      20,
			TotalTokens:       120,
			CachedInputTokens: 80,
		}
		turn := turnMessage(agentturn.TurnRecord{
			ID:        "turn-1",
			Status:    agentturn.TurnStatusCompleted,
			StartedAt: fixedTime,
			Usage:     usage,
		})
		if got := turn.GetUsage().GetCachedInputTokens(); got != 80 {
			t.Errorf("轮次缓存输入 = %d，期望 80", got)
		}

		compaction := compactionMessage(&modelcontext.ContextCompaction{
			ID:        "compaction-1",
			SessionID: "session-1",
			Summary:   "摘要",
			Usage:     usage,
			CreatedAt: fixedTime,
		})
		if compaction.GetUsage().GetCachedInputTokens() != 80 {
			t.Errorf("检查点缓存输入 = %d，期望 80", compaction.GetUsage().GetCachedInputTokens())
		}
		if compaction.GetCreatedAt().AsTime() != fixedTime {
			t.Errorf("检查点创建时间 = %v，期望 %v", compaction.GetCreatedAt().AsTime(), fixedTime)
		}
	})
}
