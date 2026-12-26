package kernel

import (
	"log/slog"
	"net/http"
	"os"
	"path/filepath"

	"connectrpc.com/connect"

	"github.com/jiawei666/egent/application"
	"github.com/jiawei666/egent/pkg/buildid"
	apperrors "github.com/jiawei666/egent/pkg/errors"
	egentv2connect "github.com/jiawei666/egent/proto/egent/v2/egentv2connect"
	"github.com/jiawei666/egent/server"
)

// shutdown 通知服务停止监听，资源由 Start 统一释放。
type shutdown func()

// ShutdownKernel 由协议层校验当前实例后调用。
func (stop shutdown) ShutdownKernel(instanceID string) error {
	if instanceID == "" {
		return apperrors.ErrRuntimeInvalidShutdownTarget
	}
	slog.Info("kernel shutdown requested", "instance_id", instanceID)
	stop()
	return nil
}

// Skills 返回会话工作目录下可用的技能。
func (h *host) Skills(directory string) []server.SkillInfo {
	available := h.skills.Catalog(directory).List()
	infos := make([]server.SkillInfo, 0, len(available))
	for _, skill := range available {
		infos = append(infos, server.SkillInfo{
			Name:        skill.Name,
			Description: skill.Description,
			Source:      string(skill.Source),
		})
	}
	return infos
}

// canUseDirectory 按服务进程实际权限检查目录。客户端用绝对路径指明各自的项目，
// 避免把相对路径误解为相对于首个启动服务的终端。
func canUseDirectory(directory string) bool {
	if !filepath.IsAbs(directory) || directory != filepath.Clean(directory) {
		return false
	}
	// 访问目录内的 . 要求可遍历，打开目录还要求可读。
	info, err := os.Stat(directory + string(os.PathSeparator) + ".")
	if err != nil || !info.IsDir() {
		return false
	}
	dir, err := os.Open(directory)
	if err != nil {
		return false
	}
	return dir.Close() == nil
}

// handler 将当前内核和宿主能力挂载为 Connect 协议服务。
//
// 服务的装配与路由挂载归内核进程，协议包只实现各个 RPC 本身。
func (h *host) handler(manager *application.Manager, stop func()) http.Handler {
	mux := http.NewServeMux()
	system := server.SystemInfo{
		InstanceID:       manager.InstanceID(),
		Version:          h.version,
		WorkingDirectory: h.workingDirectory,
		CanUseDirectory:  canUseDirectory,
		LogPath:          h.logPath,
		Capabilities:     []string{"session", "conversation", "turn", "goal", "event"},
		MCP:              h.mcpStatus,
		// 客户端靠这两个字段判断现有内核是不是当前构建启动的。
		BuildID: buildid.Self(),
		PID:     uint32(os.Getpid()),
	}
	skillsFor := func(directory string) server.SkillExpander {
		return h.skills.Catalog(directory)
	}
	control := server.NewSessionControl()
	turns := server.NewTurnService(manager.Turns, h.db.Turns, manager.Sessions, system, skillsFor)
	// 所有带会话的变更经同一个拦截器检查客户端持有权。
	guarded := connect.WithInterceptors(control.Intercept(turns))
	register := func(path string, handler http.Handler) {
		mux.Handle(path, handler)
	}
	path, handler := egentv2connect.NewSystemServiceHandler(
		server.NewSystemService(system, server.SystemDeps{
			Models:   h,
			Skills:   h,
			Shutdown: shutdown(stop),
			Sessions: manager.Sessions,
		}),
		guarded,
	)
	register(path, handler)
	path, handler = egentv2connect.NewSessionServiceHandler(
		server.NewSessionService(manager.Sessions, system, control), guarded,
	)
	register(path, handler)
	path, handler = egentv2connect.NewConversationServiceHandler(
		server.NewConversationService(manager.Sessions),
	)
	register(path, handler)
	path, handler = egentv2connect.NewTurnServiceHandler(turns, guarded)
	register(path, handler)
	path, handler = egentv2connect.NewGoalServiceHandler(
		server.NewGoalService(manager.Goals), guarded,
	)
	register(path, handler)
	path, handler = egentv2connect.NewModelContextServiceHandler(
		server.NewModelContextService(manager.ModelContext, h), guarded,
	)
	register(path, handler)
	path, handler = egentv2connect.NewEventServiceHandler(
		server.NewEventService(manager.Events, manager.Sessions, control),
	)
	register(path, handler)
	return mux
}

// mcpStatus 在同一把锁下读取加载状态和结果。
func (h *host) mcpStatus() server.MCPStatus {
	h.mcpMu.Lock()
	defer h.mcpMu.Unlock()
	return server.MCPStatus{
		Loading:      h.mcpLoading,
		ReadyServers: h.mcpResult.ReadyServers,
		Tools:        h.mcpResult.Tools,
		Failures:     h.mcpResult.Failures,
		Failure:      h.mcpResult.Err,
	}
}
