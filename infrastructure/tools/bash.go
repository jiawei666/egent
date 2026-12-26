package tools

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"strings"
	"time"

	"github.com/jiawei666/egent/application/tool"
	agenttool "github.com/jiawei666/egent/domain/agent/tool"
)

const (
	// defaultBashTimeout 是 bash 工具未指定 timeout 时的默认执行时间。
	defaultBashTimeout = 3 * time.Minute
	// maxBashToolTimeout 是 bash 工具允许的最大执行时间。
	maxBashToolTimeout = time.Hour
)

// bashTool 在配置的工作目录中执行 shell 命令。
type bashTool struct {
	// baseTool 提供工作区根目录路径解析。
	baseTool
	// timeout 是命令允许的最大执行时间；零值使用 bash 工具的默认上限。
	timeout time.Duration
}

// bashInput 是 bash 工具的参数。
type bashInput struct {
	// Command 是要执行的 shell 命令。
	Command string `json:"command"`
	// Timeout 是命令超时秒数，零值使用默认的 3 分钟，最大 1 小时。
	Timeout int `json:"timeout"`
	// Parallel 表示这条命令可以和其他并发安全的工具调用同时执行。
	//
	// 默认独占：shell 命令之间往往有先后依赖（git add 与 commit、mkdir 与
	// cp、install 与 test），由调用方显式声明独立才能并行。
	Parallel bool `json:"parallel"`
}

// Definition 返回 bash 工具的描述和参数 schema。
func (t *bashTool) Definition() agenttool.ToolDefinition {
	return agenttool.ToolDefinition{
		Name: "bash",
		Description: "Execute a bash command in the current working directory. Returns combined stdout and stderr. " +
			"Output keeps the last 2000 lines or 50KB, whichever is reached first. " +
			"Commands run exclusively by default; set parallel to true only when the command " +
			"is independent of the other calls in the same response (read-only, no shared files, " +
			"build cache, lock or ordering dependency).",
		InputSchema: objectSchema(map[string]any{
			"command": stringProperty("Bash command to execute."),
			"timeout": integerProperty("Optional timeout in seconds. Defaults to 180 and is capped at 3600.", 1),
			"parallel": booleanProperty(
				"Set to true only if this command can run at the same time as the other " +
					"concurrently safe calls in the same response. Defaults to false (exclusive).",
			),
		}, "command"),
	}
}

// IsConcurrencySafe 报告这条命令是否可以和其他调用并发执行。
//
// 默认独占：shell 命令之间常有先后依赖，只有调用方在参数里显式声明 parallel
// 才进并发批次。判断本身同步且无副作用，只看参数。
func (t *bashTool) IsConcurrencySafe(arguments json.RawMessage) bool {
	var input bashInput
	if err := decodeArguments(arguments, &input); err != nil {
		return false
	}
	return input.Parallel
}

// Execute 运行命令、合并标准输出与错误输出，并只保留末尾输出。
func (t *bashTool) Execute(
	parent context.Context,
	execution tool.ToolExecutionContext,
	arguments json.RawMessage,
) agenttool.ToolResult {
	var input bashInput
	if err := decodeArguments(arguments, &input); err != nil {
		return errorResult(err)
	}
	if strings.TrimSpace(input.Command) == "" {
		return errorf("command is required")
	}
	if input.Timeout < 0 {
		return errorf("timeout must be at least 1 second")
	}

	timeout := t.resolveTimeout(input.Timeout)
	ctx, cancel := context.WithTimeout(parent, timeout)
	defer cancel()
	startedAt := time.Now()
	effectiveTimeout := time.Duration(0)
	if deadline, ok := ctx.Deadline(); ok {
		effectiveTimeout = deadline.Sub(startedAt)
	}

	command := exec.CommandContext(ctx, "bash", "-lc", input.Command)
	// 取消（含超时）时结束整个进程组，避免命令派生的进程继续运行。
	configureProcessGroup(command)
	command.Cancel = func() error { return killProcessGroup(command) }
	command.WaitDelay = time.Second
	command.Dir = t.rootFor(execution)
	output := newTailBuffer(defaultMaxBytes)
	command.Stdout = output
	command.Stderr = output

	err := command.Run()
	if errors.Is(err, exec.ErrWaitDelay) {
		// 命令本身已结束，只是仍有后代进程持有输出管道；
		// 取消路径已经杀过进程组，这里按正常结束处理。
		err = nil
	}
	content := output.String()
	if output.Truncated() {
		content = fmt.Sprintf("[Showing the last %s of command output.]\n%s", formatSize(defaultMaxBytes), content)
	}

	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		message := "command timed out"
		if effectiveTimeout > 0 {
			message += fmt.Sprintf(
				" after %s",
				effectiveTimeout.Round(time.Millisecond),
			)
		}
		return agenttool.ToolResult{
			Content: withCommandOutput(message, content),
			IsError: true,
		}
	}
	if err != nil {
		if errors.Is(err, exec.ErrNotFound) {
			return agenttool.ToolResult{
				Content: "bash was not found on PATH; install bash " +
					"(on Windows use Git Bash or WSL) and try again",
				IsError: true,
			}
		}
		var exitError *exec.ExitError
		if errors.As(err, &exitError) {
			return agenttool.ToolResult{
				Content: withCommandOutput(fmt.Sprintf("command exited with code %d", exitError.ExitCode()), content),
				IsError: true,
			}
		}
		return agenttool.ToolResult{
			Content: withCommandOutput("command failed: "+err.Error(), content),
			IsError: true,
		}
	}
	if content == "" {
		content = "(no output)"
	}
	return agenttool.ToolResult{Content: content}
}

// resolveTimeout 返回本次命令实际使用的超时。
func (t *bashTool) resolveTimeout(seconds int) time.Duration {
	maximum := t.timeout
	if maximum <= 0 {
		maximum = maxBashToolTimeout
	}
	timeout := defaultBashTimeout
	if seconds > 0 {
		timeout = time.Duration(seconds) * time.Second
	}
	if timeout > maximum {
		timeout = maximum
	}
	return timeout
}

// withCommandOutput 把命令状态说明与已捕获输出拼接。
func withCommandOutput(prefix, output string) string {
	if output == "" {
		return prefix
	}
	return prefix + "\n" + output
}
