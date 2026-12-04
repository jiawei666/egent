package tui

import (
	"fmt"
	"strings"

	"github.com/charmbracelet/x/ansi"
)

// 欢迎页、输入区和系统通知文案，保持英文界面骨架。
const (
	textStarting             = "Starting egent…"
	textWelcomeSubtitle      = "A coding agent in your terminal"
	textWelcomeHint          = "Describe a task, attach images with Ctrl+V, then press Enter."
	textMCPStatusReady       = "MCP %d 个服务器 · %d 个工具"
	textMCPStatusFailure     = "MCP 未连接：%s"
	textMCPStatusLoading     = "MCP 加载中…"
	textMCPLoadingNotice     = "MCP 服务器还在加载，完成后才能发送"
	textCompactingNotice     = "正在压缩上下文，完成后才能发送"
	textMCPLoadFailed        = "MCP 加载失败：%v"
	textSkillInjected        = "已加载技能 %s"
	textSkillInjectedUnknown = "已加载技能"
	textComposerPlaceholder  = "Ask egent to do something…"
	textNewSession           = "New session"
	textContextCompacted     = "Context compacted"
	textCompactionFailed     = "Context compaction failed: "
	textModelRetryAttempt    = "重试 %d/%d"
	textModelRetryDelay      = "（%s 后）"
	textTurnStarting         = "turn is still starting"
	textInterrupted          = "Interrupted"
	textImageProcessing      = "图片仍在处理，请稍候"
	textClipboardEmpty       = "剪贴板中没有可读取的图片或文本"
)

// A4 运行状态文案。
const (
	textStatusStarting   = "启动中"
	textStatusWorking    = "运行中"
	textStatusCompacting = "压缩中"
	textStopHint         = "Esc 停止"
)

// 动态状态和折叠提示格式。
const (
	textStatusElapsedFormat    = "%s · Esc 停止"
	textStatusWorkedFormat     = "Worked for %s • %s"
	textQueuedStatusFormat     = "%d 条排队 · 等待下一轮"
	textToolMoreLinesFormat    = "… %d more lines"
	textDiffMoreLinesFormat    = "… %d hidden diff lines"
	textDiffContextLinesFormat = "… %d context lines"
)

// 输入框上方待插入输入（steer）文案。
const (
	// textPendingSteerLabel 是待插入输入的类型标识。
	textPendingSteerLabel = "steer"
	// textPendingSteerFailed 表示插话没有被注入。
	textPendingSteerFailed = "未插入"
	// textPendingSteerMoreFormat 是待插入输入超出展示上限时的折叠提示。
	textPendingSteerMoreFormat = "… 另有 %d 条待插入"
)

// A3 快捷键帮助文案，保持英文界面骨架。
const (
	textHelpTitle    = "Keyboard"
	textHelpSend     = "send message"
	textHelpNewline  = "insert a newline"
	textHelpImage    = "attach a clipboard image or paste clipboard text"
	textHelpStop     = "interrupt the running turn"
	textHelpTab      = "switch sessions or complete a slash command"
	textHelpSessions = "switch to another session"
	textHelpSlash    = "open the slash command menu"
	textHelpScroll   = "scroll the transcript"
	textHelpJump     = "jump to the transcript start or end"
	textHelpCopy     = "select interface text and copy on release"
	textHelpQuit     = "clear the draft, then quit on the next press"
)

// A6 底部上下文占用提示。
const (
	// textContextUsageLabel 是底部上下文占用标签。
	textContextUsageLabel = "CTX"
)

// 输入框斜杠命令和会话文案。
const (
	textSlashCommandClear      = "清空当前界面并开始新会话"
	textSlashCommandCompact    = "把较早的历史压缩成检查点摘要"
	textSlashSessionResuming   = "正在切换会话…"
	textSlashCommandsHint      = "↑↓ 选择 · Tab 补全 · Enter 确认 · Esc 关闭"
	textSlashClearBusy         = "当前轮次运行中，无法开始新会话"
	textSlashCompactBusy       = "当前轮次运行中，无法压缩上下文"
	textSlashCommandBusySuffix = "（运行中不可用）"
	textSlashCommandsBusyHint  = "当前轮次运行中，系统命令暂不可用"
	textSlashCommandSubagent   = "查看主/子代理会话"
	textSlashCommandExit       = "退出 egent"
	textSlashGroupSystem       = "系统"
	textSlashGroupSkill        = "技能"
	textSlashCompactRunning    = "正在压缩上下文…"
	textSlashCompactDone       = "上下文已压缩：%d 条消息 → 1 段摘要（约 %d → %d tokens）"
	textSlashCompactNoHistory  = "最近的对话还不够长，无需压缩"
	textSlashCompactFailed     = "压缩失败：%s"
	textSlashSubagentTitle     = "Agent 会话"
	textSlashSubagentsLoading  = "正在加载代理会话…"
	textSlashNoSubagents       = "还没有可显示的代理会话"
	textSlashSubagentsHint     = "· 运行中 · ↑↓ 选择 · Enter 切换 · Esc 关闭"
	textSlashSubagentMain      = "main"
	textSlashSubagentChild     = "sub"
	textSlashSubagentRunning   = "运行中"
	textSlashSubagentCurrent   = "当前"

	textSlashCommandModel          = "切换运行模型（下一轮生效）"
	textSlashModelTitle            = "选择模型"
	textSlashModelHint             = "↑↓ 选择 · Enter 切换 · Esc 关闭"
	textSlashModelCurrentSuffix    = "（当前）"
	textSlashModelSwitched         = "已切换模型：%s"
	textSlashModelSwitchedNextTurn = "已切换模型：%s（当前轮次结束后生效）"
	textSlashModelUnavailable      = "本次启动没有可切换的模型列表"
	textSlashModelNoChoices        = "提供商没有返回可用模型，可用 EGENT_LLM_MODEL 指定"
)

// 会话切换器与跨进程占用文案。
const (
	textSwitcherTitle            = "切换会话"
	textSwitcherNewSession       = "+ 新建会话"
	textSwitcherNewSessionTitle  = "切换会话 · 新建"
	textSwitcherDirectoryHint    = "Tab 补全 · Enter 新建 · Esc 返回"
	textSwitcherDirectoryLabel   = "工作目录"
	textSwitcherDirectoryEmpty   = "目录不能为空"
	textSwitcherDirectoryMissing = "目录不存在：%s"
	textSwitcherTitleFormat      = "切换会话 · %d 个项目"
	textSwitcherLoading          = "正在加载会话…"
	textSwitcherSwitching        = "正在切换会话…"
	textSwitcherHint             = "↑↓ 选择 · Enter 切换 · Delete 关闭 · Esc 收起"
	textSwitcherClosedFormat     = "已关闭会话「%s」"
	textSwitcherCurrent          = "当前"
	textSwitcherTurnCount        = "%d轮"
	textSessionRunningMark       = "·"
	textSessionStatusBlank       = " "
	textSwitcherUnknownDirectory = "未记录目录"
	textSessionOccupiedLine      = "会话正被另一个进程占用（pid %d），只能查看历史"
	textSessionOccupiedRetry     = " · Ctrl+G 重新检查"
	textSessionOccupiedNotice    = "这个会话正被另一个进程运行，无法发送消息"
)

// B4 工具活动文案。
const (
	textToolRead            = "读取"
	textToolReadFile        = "读取文件"
	textToolCommand         = "执行命令"
	textToolEdit            = "改动"
	textToolEditFile        = "改动文件"
	textToolWrite           = "写入"
	textToolWriteFile       = "写入文件"
	textToolSearch          = "搜索"
	textToolSearchIn        = "在 %s 搜索 %s"
	textToolSearchFile      = "搜索文件"
	textToolFind            = "查找"
	textToolFindFile        = "查找文件"
	textToolList            = "列出"
	textToolListDirectory   = "列出目录"
	textToolSubagent        = "启动子代理"
	textToolMessageSubagent = "通知子代理"
	textToolMessageParent   = "通知主代理"
	textToolCloseSubagent   = "关闭子代理"
	textToolSkill           = "加载技能"
	textToolMCP             = "调用 MCP"
	textToolFallback        = "工具"
)

// toolActivityTitle 把工具名和参数转换为中文活动标题及副标题。
func toolActivityTitle(name string, arguments toolViewArguments) (string, string) {
	path := strings.TrimSpace(arguments.Path)
	switch name {
	case "read":
		if path == "" {
			return textToolReadFile, ""
		}
		return textToolRead + " " + path, ""
	case "bash":
		command := oneLine(arguments.Command)
		if command == "" {
			return textToolCommand, ""
		}
		return textToolCommand, "$ " + command
	case "edit":
		if path == "" {
			return textToolEditFile, ""
		}
		return textToolEdit + " " + path, ""
	case "write":
		if path == "" {
			return textToolWriteFile, ""
		}
		return textToolWrite + " " + path, ""
	case "grep":
		pattern := quoteSummary(arguments.Pattern)
		if pattern == "" {
			if path != "" {
				return textToolSearch + " " + path, ""
			}
			return textToolSearchFile, ""
		}
		if path != "" {
			return fmt.Sprintf(textToolSearchIn, path, pattern), ""
		}
		return textToolSearch + " " + pattern, ""
	case "find":
		pattern := quoteSummary(arguments.Pattern)
		if pattern == "" {
			return textToolFindFile, ""
		}
		return textToolFind + " " + pattern, ""
	case "ls":
		if path == "" {
			return textToolListDirectory, ""
		}
		return textToolList + " " + path, ""
	case "subagent":
		return textToolSubagent, ""
	case "send_message":
		target := strings.TrimSpace(arguments.Target)
		if target == "" {
			target = strings.TrimSpace(arguments.ChildTurnID)
		}
		if target == "parent" || target == "main" {
			return textToolMessageParent, ""
		}
		return textToolMessageSubagent, target
	case "close_subagent":
		return textToolCloseSubagent, strings.TrimSpace(arguments.ChildTurnID)
	case "skill":
		name := strings.TrimSpace(arguments.Name)
		if name == "" {
			return textToolSkill, ""
		}
		return textToolSkill, name
	default:
		if strings.TrimSpace(name) == "" {
			return textToolFallback, ""
		}
		if rest, ok := strings.CutPrefix(name, "mcp__"); ok {
			if server, tool, found := strings.Cut(rest, "__"); found {
				return textToolMCP, server + "/" + tool
			}
			return textToolMCP, rest
		}
		return name, ""
	}
}

// quoteSummary 把搜索模式压缩成适合单行展示的中文引号文本。
func quoteSummary(value string) string {
	value = oneLine(value)
	if value == "" {
		return ""
	}
	return "“" + value + "”"
}

// oneLine 把文本压缩成不包含换行的单行摘要。
func oneLine(value string) string {
	value = strings.TrimSpace(ansi.Strip(value))
	return strings.Join(strings.Fields(value), " ")
}
