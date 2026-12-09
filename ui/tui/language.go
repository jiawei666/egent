package tui

import (
	"encoding/json"
	"sort"
	"strconv"
	"strings"

	"github.com/charmbracelet/x/ansi"
)

// 欢迎页、输入区和系统通知文案，全部使用英文，避免中英混排。
const (
	textStarting        = "Starting egent…"
	textWelcomeSubtitle = "A lightweight coding agent written in Go."
	// textWelcomeHint 是快捷键提示框放不下时退回的单行提示。
	textWelcomeHint          = "Tab switch sessions · / slash commands"
	textMCPStatusReady       = "MCP %d servers · %d tools"
	textMCPStatusFailure     = "MCP unavailable: %s"
	textMCPStatusLoading     = "Loading MCP…"
	textMCPLoadingNotice     = "MCP servers are still loading"
	textCompactingNotice     = "Compacting context"
	textQuitConfirmHint      = "press ctrl+c again to quit"
	textMCPLoadFailed        = "MCP load failed: %v"
	textSkillInjected        = "Loaded skill %s"
	textSkillInjectedUnknown = "Loaded skill"
	textComposerPlaceholder  = "Ask egent to do something…"
	textNewSession           = "New session"
	textContextCompacted     = "Context compacted"
	textGoalTurnInjected     = "Goal turn %s · %s"
	textGoalTurnObjective    = "Goal turn · %s"
	textGoalTurnPlain        = "Goal turn"
	textGoalPanelTitle       = "goal"
	textGoalBarCompleted     = "completed"
	textGoalBarBlocked       = "blocked"
	textGoalBarPaused        = "paused"
	textPlanPanelTitle       = "todo"
	textCompactionFailed     = "Context compaction failed: "
	textModelRetryAttempt    = "retry %d/%d"
	textModelRetryDelay      = " (in %s)"
	textTurnStarting         = "turn is still starting"
	textInterrupted          = "interrupted"
	textImageProcessing      = "images are still processing"
	textClipboardEmpty       = "clipboard holds no image or text"
)

// 退出告别页文案。
const (
	// textFarewellThanks 是退出时打印的感谢语。
	textFarewellThanks = "Thanks for using egent. See you next time."
	// textFarewellSessionLabel 是会话标题一行的标签。
	textFarewellSessionLabel = "Session"
	// textFarewellSessionIDLabel 是会话标识一行的标签。
	textFarewellSessionIDLabel = "Session ID"
	// textFarewellResumeLabel 是继续会话一行的标签。
	textFarewellResumeLabel = "Resume"
	// textFarewellResume 说明下次如何回到这个会话。
	textFarewellResume = "run egent and press Tab to pick it again"
)

// 欢迎页快捷键提示框文案。
const (
	// textWelcomeShortcutsTitle 是提示框标题。
	textWelcomeShortcutsTitle = "Shortcuts"
	// textWelcomeShortcutSlash 说明斜杠键的用途。
	textWelcomeShortcutSlash = "slash commands and skills"
	// textWelcomeShortcutTab 说明 Tab 键的用途。
	textWelcomeShortcutTab = "switch sessions"
	// textWelcomeShortcutEnter 说明回车与换行的用途。
	textWelcomeShortcutEnter = "send · shift+enter newline"
	// textWelcomeShortcutEsc 说明 Esc 的用途。
	textWelcomeShortcutEsc = "interrupt the running turn"
	// textWelcomeShortcutQuit 说明 ctrl+c 的用途。
	textWelcomeShortcutQuit = "quit, press twice"
)

// 运行状态文案。
const (
	textStatusStarting   = "starting"
	textStatusCompacting = "compacting"
)

// 动态状态、轮次总结与折叠提示格式。
const (
	textStatusElapsedFormat = "%s"
	// textQueuedStatusFormat 是排队等待下一轮的提示。
	textQueuedStatusFormat = "%d queued · waiting for next turn"
	// textTurnToolsFormat 是轮次总结里的工具数。
	textTurnToolsFormat = "%d tools"
	// textTurnFailureFormat 是轮次总结里的失败工具数。
	textTurnFailureFormat = "%d failed"
	// textTurnElapsedFormat 是轮次总结右侧的耗时与结束时刻。
	textTurnElapsedFormat = "%s · %s"
	// textMoreLinesFormat 是输出被截断时的提示。
	textMoreLinesFormat = "… %d more lines"
	// textMoreFilesFormat 是文件改动超出上限时的提示。
	textMoreFilesFormat = "… %d more files"
	// textContextLinesFormat 是 diff 上方被折叠的上下文行提示。
	textContextLinesFormat = "… %d context lines"
)

// 输入框上方待插入输入（steer）文案。
const (
	// textPendingSteerLabel 是待插入输入的类型标识。
	textPendingSteerLabel = "steer"
	// textPendingSteerFailed 表示插话没有被注入。
	textPendingSteerFailed = "not sent"
	// textPendingSteerMoreFormat 是待插入输入超出展示上限时的折叠提示。
	textPendingSteerMoreFormat = "… %d more queued"
)

// 快捷键帮助文案。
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
	textHelpPlan     = "scroll the todo list"
	textHelpJump     = "jump to the transcript start or end"
	textHelpCopy     = "select interface text and copy on release"
	textHelpQuit     = "clear the draft, then press twice to quit"
)

// 底部上下文占用提示。
const (
	// textContextUsageLabel 是底部上下文占用标签。
	textContextUsageLabel = "CTX"
)

// 输入框斜杠命令和会话文案。
const (
	textSlashCommandClear         = "clear the transcript and start a new session"
	textSlashCommandGoal          = "show, control or start the session goal"
	textSlashGoalSubcommandEdit   = "replace the objective with the text after it"
	textSlashGoalSubcommandPause  = "stop automatic continuation, keep the goal"
	textSlashGoalSubcommandResume = "restart automatic continuation"
	textSlashGoalSubcommandClear  = "delete the goal of this session"
	textSlashGoalBusySuffix       = " (goal)"
	textGoalPausedNotice          = "goal paused"
	textGoalResumedNotice         = "goal resumed"
	textGoalClearedNotice         = "goal cleared"
	textGoalCreatedNotice         = "goal created, keep working until it is done"
	textGoalUpdatedNotice         = "goal updated"
	textGoalMissingNotice         = "no goal is set for this session"
	textSlashCommandCompact       = "summarize older history into a checkpoint"
	textSlashSessionResuming      = "switching session…"
	textSlashCommandsHint         = "↑↓ select · Tab complete · Enter confirm · Esc close"
	textSlashClearBusy            = "a turn is running, cannot start a new session"
	textSlashCompactBusy          = "a turn is running, cannot compact context"
	textSlashCommandBusySuffix    = " (unavailable while running)"
	textSlashCommandsBusyHint     = "system commands are unavailable while a turn runs"
	textSlashCommandExit          = "quit egent"
	textSlashGroupSystem          = "system"
	textSlashGroupSkill           = "skills"
	textSlashCompactRunning       = "compacting context…"
	textSlashCompactDone          = "context compacted: %d messages → 1 summary (~%d → %d tokens)"
	textSlashCompactNoHistory     = "recent history is too short to compact"
	textSlashCompactFailed        = "compaction failed: %s"

	textSlashCommandModel          = "switch the running model (takes effect next turn)"
	textSlashModelTitle            = "Select model"
	textSlashModelHint             = "↑↓ select · Enter switch · Esc close"
	textSlashModelCurrentSuffix    = " (current)"
	textSlashModelSwitched         = "model switched: %s"
	textSlashModelSwitchedNextTurn = "model switched: %s (effective after this turn)"
	textSlashModelUnavailable      = "no switchable model list for this run"
	textSlashModelNoChoices        = "provider returned no models, set EGENT_LLM_MODEL instead"
)

// 会话切换器与跨进程占用文案。
const (
	textSwitcherTitle            = "Sessions"
	textSwitcherNewSession       = "+ New session"
	textSwitcherNewSessionTitle  = "Sessions · new"
	textSwitcherDirectoryHint    = "Tab complete · Enter create · Esc back"
	textSwitcherDirectoryLabel   = "directory"
	textSwitcherDirectoryEmpty   = "directory cannot be empty"
	textSwitcherDirectoryMissing = "directory does not exist: %s"
	textSwitcherTitleFormat      = "Sessions · %d projects"
	textSwitcherLoading          = "loading sessions…"
	textSwitcherSwitching        = "switching session…"
	textSwitcherHint             = "↑↓ select · Enter switch · Delete close · Esc dismiss"
	textSwitcherClosedFormat     = "closed session %s"
	textSwitcherCurrent          = "current"
	textSwitcherTurnCount        = "%d turns"
	textSwitcherTagSeparator     = " · "
	// textSwitcherBranch 是子代理会话行的树形分支。
	textSwitcherBranch = "└"
	// textSessionRunningMark 是会话行的运行中标记，沿用工具行的圆点，
	// 两处大小一致。
	textSessionRunningMark       = textToolRunningGlyph
	textSessionStatusBlank       = " "
	textSwitcherUnknownDirectory = "unknown directory"
	textSessionOccupiedLine      = "another process holds this session (pid %d)"
	textSessionOccupiedRetry     = " · Ctrl+G to recheck"
	textSessionOccupiedNotice    = "another process is running this session"
)

// 工具活动与树形分组文案。
const (
	// textTurnDone 是工具批次的完成状态词。
	textTurnDone = "Done"
	// textTurnRunning 是工具批次的运行状态词。
	textTurnRunning = "Running"
	// textToolGroupFormat 是工具批次的计数文案。
	textToolGroupFormat = "%d tool calls"
	// textToolGroupSingleFormat 是只有一个工具时的计数文案。
	textToolGroupSingleFormat = "1 tool call"
	// textToolGroupFailureFormat 是批次里失败工具的计数。
	textToolGroupFailureFormat = "%d failed"
)

// toolArgPair 是一个展示用的工具参数键值对。
type toolArgPair struct {
	// key 是参数名。
	key string
	// value 是压缩成单行的参数值。
	value string
}

// toolArgumentPairs 把工具参数压成最多三个键值对。
func toolArgumentPairs(name string, arguments toolViewArguments) []toolArgPair {
	pair := func(key, value string) toolArgPair {
		return toolArgPair{key: key, value: oneLine(value)}
	}
	single := func(pair toolArgPair) []toolArgPair {
		if pair.value == "" {
			return nil
		}
		return []toolArgPair{pair}
	}
	path := strings.TrimSpace(arguments.Path)
	switch name {
	case "read", "write", "edit", "ls":
		return single(pair("path", path))
	case "bash":
		return single(pair("command", arguments.Command))
	case "grep":
		parts := make([]toolArgPair, 0, 2)
		if pattern := oneLine(arguments.Pattern); pattern != "" {
			parts = append(parts, pair("pattern", pattern))
		}
		if path != "" {
			parts = append(parts, pair("path", path))
		}
		return parts
	case "find":
		return single(pair("pattern", arguments.Pattern))
	case "send_message":
		return single(pair("target", arguments.Target))
	case "skill":
		return single(pair("name", arguments.Name))
	case "close_subagent":
		return single(pair("target", arguments.ChildTurnID))
	}
	return toolFallbackPairs(arguments)
}

// toolFallbackPairs 把未知工具的 JSON 参数按字典序取前三项。
func toolFallbackPairs(arguments toolViewArguments) []toolArgPair {
	if len(arguments.raw) == 0 {
		return nil
	}
	var parsed map[string]any
	if err := json.Unmarshal(arguments.raw, &parsed); err != nil {
		return nil
	}
	keys := make([]string, 0, len(parsed))
	for key := range parsed {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	pairs := make([]toolArgPair, 0, 3)
	for _, key := range keys {
		if len(pairs) == 3 {
			break
		}
		pairs = append(pairs, toolArgPair{
			key:   key,
			value: oneLine(toolArgumentText(parsed[key])),
		})
	}
	return pairs
}

// toolArgumentText 把任意 JSON 参数值压成单行文本。
func toolArgumentText(value any) string {
	switch typed := value.(type) {
	case string:
		return typed
	case float64:
		return strconv.FormatFloat(typed, 'g', -1, 64)
	case bool:
		return strconv.FormatBool(typed)
	default:
		encoded, err := json.Marshal(typed)
		if err != nil {
			return ""
		}
		return string(encoded)
	}
}

// oneLine 把文本压缩成不包含换行的单行摘要。
func oneLine(value string) string {
	value = strings.TrimSpace(ansi.Strip(value))
	return strings.Join(strings.Fields(value), " ")
}
