package model

import (
	"testing"

	agenttool "github.com/jiawei666/egent/domain/agent/tool"
	convmessage "github.com/jiawei666/egent/domain/conversation/message"
	"github.com/jiawei666/egent/domain/conversation/modelcontext"
)

func Test模型请求投影保留工具且环境改变后不复用锚(t *testing.T) {
	r := LLMRequest{Model: "model", InitialInstruction: "test", RuntimeContext: "test", Tools: []agenttool.ToolDefinition{{Name: "read"}}, WebSearch: true, Messages: []convmessage.Message{{Sequence: 1}}}
	h := r.HistoryRequest()
	if h.PromptTokens != 31 {
		t.Fatalf("非历史开销 %d", h.PromptTokens)
	}
	anchor := modelcontext.ContextAnchor{Sequence: 1, Tokens: 300, Envelope: h.Envelope}
	if n, ok := modelcontext.CoveredMessageCount(anchor, h.Messages, h.Envelope); !ok || n != 1 {
		t.Fatal(n, ok)
	}
	h.MaxTokens = 500
	h.Messages = nil
	projected := r.WithHistory(h)
	if projected.MaxTokens != 500 || len(projected.Messages) != 0 || len(r.Messages) != 1 || len(projected.Tools) != 1 || !projected.WebSearch {
		t.Fatal(projected)
	}
	r.Tools = nil
	if _, ok := modelcontext.CoveredMessageCount(anchor, r.Messages, r.HistoryRequest().Envelope); ok {
		t.Fatal("撤下工具后仍然复用了旧锚")
	}
}
