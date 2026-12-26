// Package server 实现 Connect 服务，将协议请求转换成应用用例调用。
package server

import (
	"context"
	"errors"

	"connectrpc.com/connect"

	agentsession "github.com/jiawei666/egent/domain/agent/session"
	"github.com/jiawei666/egent/domain/conversation/modelcontext"
	"github.com/jiawei666/egent/proto"
	egentv2 "github.com/jiawei666/egent/proto/egent/v2"
	"github.com/jiawei666/egent/proto/egent/v2/egentv2connect"
)

// SystemInfo 是内核实例对外公布的身份与能力。
type SystemInfo struct {
	// InstanceID 是实例启动后稳定的随机标识。
	InstanceID string
	// Version 是内核版本号。
	Version string
	// Model 是当前选中的模型。
	Model *egentv2.ModelInfo
	// WorkingDirectory 是内核默认工作目录。
	WorkingDirectory string
	// CanUseDirectory 由宿主检查工作目录是否可用，检查失败不向客户端返回主机路径。
	CanUseDirectory func(string) bool
	// LogPath 是日志路径；未获授权时留空。
	LogPath string
	// Capabilities 是可用的能力标识。
	Capabilities []string
	// MCP 返回当前工具加载状态；为空表示没有 MCP 服务器或状态未知。
	MCP func() MCPStatus
	// BuildID 标识启动本进程的可执行文件，供客户端发现不同构建的内核。
	BuildID string
	// PID 是本内核进程的操作系统进程号。
	PID uint32
}

// MCPStatus 是工具加载的当前状态。
type MCPStatus struct {
	// Loading 表示后台仍在连接服务器。
	Loading bool
	// ReadyServers 是成功连接的服务器数量。
	ReadyServers int
	// Tools 是暴露给模型的工具数量。
	Tools int
	// Failures 是未连接成功的服务器说明。
	Failures []string
	// Failure 是整体加载失败的原因。
	Failure error
}

// ModelCatalog 是可切换的模型目录。
type ModelCatalog interface {
	// Models 返回可用模型名。
	Models() []string
	// Current 返回当前选中的模型名。
	Current() string
	// Limits 返回指定模型的窗口与输出上限。
	Limits(name string) modelcontext.ModelLimits
	// Select 切换默认模型；expectedCurrent 非空时必须与当前值一致。
	Select(name, expectedCurrent string) error
}

// SkillInfo 只包含技能清单对客户端公开的字段。
type SkillInfo struct {
	// Name 是技能名称。
	Name string
	// Description 是技能用途说明。
	Description string
	// Source 是技能来源层级。
	Source string
}

// SkillCatalog 按工作目录解析技能清单。
type SkillCatalog interface {
	// Skills 返回该目录下可用的技能。
	Skills(workingDir string) []SkillInfo
}

// SessionLocator 定位会话的工作目录，供按会话作用域解析技能。
type SessionLocator interface {
	// LoadSession 返回会话快照。
	LoadSession(context.Context, string) (agentsession.SessionSnapshot, error)
}

// Shutdowner 结束内核进程。
type Shutdowner interface {
	// ShutdownKernel 校验实例标识后结束内核。
	ShutdownKernel(instanceID string) error
}

// SystemService 提供实例信息、模型选择、技能查询与关机操作。
type SystemService struct {
	// info 是内核实例身份与能力。
	info SystemInfo
	// models 是模型目录；为空时模型方法返回未实现。
	models ModelCatalog
	// skills 是技能目录；为空时技能方法返回未实现。
	skills SkillCatalog
	// shutdown 结束内核；为空时关机返回未实现。
	shutdown Shutdowner
	// sessions 用于把会话作用域解析成工作目录；为空时该作用域返回未实现。
	sessions SessionLocator
}

// SystemDeps 是系统服务的可选能力。
type SystemDeps struct {
	// Models 是模型目录。
	Models ModelCatalog
	// Skills 是技能目录。
	Skills SkillCatalog
	// Shutdown 结束内核。
	Shutdown Shutdowner
	// Sessions 定位会话工作目录。
	Sessions SessionLocator
}

// NewSystemService 创建系统服务。
func NewSystemService(info SystemInfo, deps ...SystemDeps) *SystemService {
	service := &SystemService{info: info}
	if len(deps) > 0 {
		service.models = deps[0].Models
		service.skills = deps[0].Skills
		service.shutdown = deps[0].Shutdown
		service.sessions = deps[0].Sessions
	}
	return service
}

// 满足 Connect 生成的服务接口。
var _ egentv2connect.SystemServiceHandler = (*SystemService)(nil)

// currentModel 只读取一次当前选择，保证名称与窗口属于同一模型。
func (s *SystemService) currentModel() *egentv2.ModelInfo {
	if s.models != nil {
		name := s.models.Current()
		return modelInfo(name, s.models.Limits(name))
	}
	if s.info.Model != nil {
		return s.info.Model
	}
	return &egentv2.ModelInfo{}
}

// GetInfo 返回实例身份、协议版本与可用能力。
func (s *SystemService) GetInfo(
	_ context.Context,
	_ *connect.Request[egentv2.GetInfoRequest],
) (*connect.Response[egentv2.GetInfoResponse], error) {
	return connect.NewResponse(&egentv2.GetInfoResponse{
		Version:          s.info.Version,
		ProtocolVersion:  proto.ProtocolVersion,
		KernelInstanceId: s.info.InstanceID,
		CurrentModel:     s.currentModel(),
		Mcp:              s.mcpStatus(),
		WorkingDirectory: s.info.WorkingDirectory,
		LogPath:          s.info.LogPath,
		Capabilities:     s.info.Capabilities,
		BuildId:          s.info.BuildID,
		Pid:              s.info.PID,
	}), nil
}

// mcpStatus 把工具加载状态翻译成协议类型。
func (s *SystemService) mcpStatus() *egentv2.McpStatus {
	if s.info.MCP == nil {
		return nil
	}
	status := s.info.MCP()
	message := &egentv2.McpStatus{
		Loading:      status.Loading,
		ReadyServers: uint32(status.ReadyServers),
		Tools:        uint32(status.Tools),
		Failures:     status.Failures,
	}
	if status.Failure != nil {
		message.Failure = failureMessage(status.Failure)
	}
	return message
}

// ListModels 返回可用模型与当前模型。
func (s *SystemService) ListModels(
	_ context.Context,
	_ *connect.Request[egentv2.ListModelsRequest],
) (*connect.Response[egentv2.ListModelsResponse], error) {
	if s.models == nil {
		return nil, connect.NewError(connect.CodeUnimplemented, errNotImplemented("ListModels"))
	}
	names := s.models.Models()
	models := make([]*egentv2.ModelInfo, 0, len(names))
	for _, name := range names {
		models = append(models, modelInfo(name, s.models.Limits(name)))
	}
	return connect.NewResponse(&egentv2.ListModelsResponse{
		Models:  models,
		Current: s.currentModel(),
	}), nil
}

// SelectModel 切换默认模型，对之后接受的轮次生效。
func (s *SystemService) SelectModel(
	_ context.Context,
	request *connect.Request[egentv2.SelectModelRequest],
) (*connect.Response[egentv2.SelectModelResponse], error) {
	if s.models == nil {
		return nil, connect.NewError(connect.CodeUnimplemented, errNotImplemented("SelectModel"))
	}
	name := request.Msg.GetName()
	if name == "" {
		return nil, invalidArgument("name is required")
	}
	if err := s.models.Select(name, request.Msg.GetExpectedCurrent()); err != nil {
		return nil, toConnectError(err)
	}
	return connect.NewResponse(&egentv2.SelectModelResponse{
		Current: s.currentModel(),
	}), nil
}

// directory 统一处理默认目录和宿主访问检查，避免错误详情泄漏主机路径。
func (info SystemInfo) directory(path string) (string, error) {
	if path == "" {
		path = info.WorkingDirectory
	}
	if info.CanUseDirectory != nil && !info.CanUseDirectory(path) {
		return "", connect.NewError(connect.CodePermissionDenied, errors.New("working directory is not accessible"))
	}
	return path, nil
}

// ListSkills 返回指定目录可用的技能清单。
func (s *SystemService) ListSkills(
	ctx context.Context,
	request *connect.Request[egentv2.ListSkillsRequest],
) (*connect.Response[egentv2.ListSkillsResponse], error) {
	if s.skills == nil {
		return nil, connect.NewError(connect.CodeUnimplemented, errNotImplemented("ListSkills"))
	}
	workingDir := request.Msg.GetWorkingDir()
	if sessionID := request.Msg.GetSessionId(); sessionID != "" {
		// 会话作用域按该会话创建时的工作目录解析技能。
		if s.sessions == nil {
			return nil, connect.NewError(connect.CodeUnimplemented,
				errNotImplemented("skill scope by session"))
		}
		snapshot, err := s.sessions.LoadSession(context.WithoutCancel(ctx), sessionID)
		if err != nil {
			return nil, toConnectError(err)
		}
		workingDir = snapshot.Session.WorkingDir
	}
	workingDir, err := s.info.directory(workingDir)
	if err != nil {
		return nil, err
	}
	available := s.skills.Skills(workingDir)
	infos := make([]*egentv2.SkillInfo, 0, len(available))
	for _, skill := range available {
		infos = append(infos, &egentv2.SkillInfo{
			Name:        skill.Name,
			Description: skill.Description,
			Source:      skillSourceValue(skill.Source),
		})
	}
	return connect.NewResponse(&egentv2.ListSkillsResponse{Skills: infos}), nil
}

// Shutdown 校验实例标识后结束内核。
func (s *SystemService) Shutdown(
	_ context.Context,
	request *connect.Request[egentv2.ShutdownRequest],
) (*connect.Response[egentv2.ShutdownResponse], error) {
	if s.shutdown == nil {
		return nil, connect.NewError(connect.CodeUnimplemented, errNotImplemented("Shutdown"))
	}
	instanceID := request.Msg.GetKernelInstanceId()
	if instanceID == "" || instanceID != s.info.InstanceID {
		return nil, connect.NewError(connect.CodeFailedPrecondition,
			errInstanceMismatch(instanceID, s.info.InstanceID))
	}
	if err := s.shutdown.ShutdownKernel(instanceID); err != nil {
		return nil, toConnectError(err)
	}
	return connect.NewResponse(&egentv2.ShutdownResponse{}), nil
}

// modelInfo 组装协议模型信息。
func modelInfo(name string, limits modelcontext.ModelLimits) *egentv2.ModelInfo {
	return &egentv2.ModelInfo{
		Name:            name,
		ContextWindow:   uint64(limits.ContextWindow),
		MaxOutputTokens: uint64(limits.MaxOutputTokens),
	}
}

// skillSourceValue 翻译技能来源。
func skillSourceValue(source string) egentv2.SkillSource {
	switch source {
	case "project":
		return egentv2.SkillSource_SKILL_SOURCE_PROJECT
	case "user":
		return egentv2.SkillSource_SKILL_SOURCE_USER
	default:
		return egentv2.SkillSource_SKILL_SOURCE_UNSPECIFIED
	}
}
