package server

import (
	"context"

	"connectrpc.com/connect"

	"github.com/jiawei666/egent/domain/conversation/modelcontext"
	egentv2 "github.com/jiawei666/egent/proto/egent/v2"
	"github.com/jiawei666/egent/proto/egent/v2/egentv2connect"
)

// modelContextRuntime 是本服务需要的内核能力。
type ModelContextRuntime interface {
	// CompactSession 主动压缩会话历史。
	CompactSession(context.Context, string) (*modelcontext.ContextCompaction, error)
	// ContextEstimate 返回会话可见历史的 token 估算与最近检查点。
	ContextEstimate(context.Context, string) (int, *modelcontext.ContextCompaction, error)
}

// ModelCatalogView 提供当前模型与上限，供上下文展示。
type ModelCatalogView interface {
	// Current 返回当前模型名。
	Current() string
	// Limits 返回模型窗口与输出上限。
	Limits(string) modelcontext.ModelLimits
}

// ModelContextService 提供模型上下文的展示与压缩。
//
// 返回的只是展示信息：原始系统提示、锚点、工具引用与遮蔽明细都留在内核。
type ModelContextService struct {
	// runtime 是内核运行时能力。
	runtime ModelContextRuntime
	// models 是当前模型信息；为空时只返回估算与检查点。
	models ModelCatalogView
}

// NewModelContextService 创建模型上下文服务。
func NewModelContextService(
	runtime ModelContextRuntime,
	models ...ModelCatalogView,
) *ModelContextService {
	service := &ModelContextService{runtime: runtime}
	if len(models) > 0 {
		service.models = models[0]
	}
	return service
}

// 满足 Connect 生成的服务接口。
var _ egentv2connect.ModelContextServiceHandler = (*ModelContextService)(nil)

// GetModelContext 返回当前模型、可见历史的 token 估算与最近检查点。
//
// 原始系统提示、锚点、工具引用与遮蔽明细留在内核，不随展示返回。
func (s *ModelContextService) GetModelContext(
	ctx context.Context,
	request *connect.Request[egentv2.GetModelContextRequest],
) (*connect.Response[egentv2.GetModelContextResponse], error) {
	sessionID := request.Msg.GetSessionId()
	if sessionID == "" {
		return nil, invalidArgument("session_id is required")
	}
	estimated, latest, err := s.runtime.ContextEstimate(ctx, sessionID)
	if err != nil {
		return nil, toConnectError(err)
	}
	response := &egentv2.GetModelContextResponse{
		Estimate:         &egentv2.GetModelContextResponse_EstimatedInputTokens{EstimatedInputTokens: uint64(estimated)},
		LatestCompaction: compactionMessage(latest),
	}
	if s.models != nil {
		name := s.models.Current()
		limits := s.models.Limits(name)
		response.Model = name
		response.ContextWindow = uint64(limits.ContextWindow)
		response.MaxOutputTokens = uint64(limits.MaxOutputTokens)
	}
	return connect.NewResponse(response), nil
}

// CompactSession 主动压缩会话历史；无收益时成功返回空响应。
func (s *ModelContextService) CompactSession(
	ctx context.Context,
	request *connect.Request[egentv2.CompactSessionRequest],
) (*connect.Response[egentv2.CompactSessionResponse], error) {
	sessionID := request.Msg.GetSessionId()
	if sessionID == "" {
		return nil, invalidArgument("session_id is required")
	}
	compaction, err := s.runtime.CompactSession(ctx, sessionID)
	if err != nil {
		return nil, toConnectError(err)
	}
	return connect.NewResponse(&egentv2.CompactSessionResponse{
		Compaction: compactionMessage(compaction),
	}), nil
}

// compactionMessage 把检查点翻译成协议类型。
func compactionMessage(compaction *modelcontext.ContextCompaction) *egentv2.Compaction {
	if compaction == nil {
		return nil
	}
	return &egentv2.Compaction{
		Id:           compaction.ID,
		SessionId:    compaction.SessionID,
		TurnId:       compaction.TurnID,
		TurnSequence: compaction.TurnSequence,
		Summary:      compaction.Summary,
		BeforeTokens: uint64(max(0, compaction.BeforeTokens)),
		AfterTokens:  uint64(max(0, compaction.AfterTokens)),
		Model:        compaction.Model,
		Usage:        usageMessage(compaction.Usage),
		CreatedAt:    timestamp(compaction.CreatedAt),
	}
}
