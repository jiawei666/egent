package tools

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"strings"
	"time"

	"github.com/jiawei666/egent/domain"
)

// bashTool 在配置的工作目录中执行 shell 命令。
type bashTool struct {
	// baseTool 提供工作区根目录路径解析。
	baseTool
}

// bashInput 是 bash 工具的参数。
type bashInput struct {
	// Command 是要执行的 shell 命令。
	Command string `json:"command"`
	// Timeout 是命令超时秒数，零值表示不额外限制。
	Timeout int `json:"timeout"`
}

// Definition 返回 bash 工具的描述和参数 schema。
func (t *bashTool) Definition() domain.ToolDefinition {
	return domain.ToolDefinition{
		Name: "bash",
		Description: "Execute a bash command in the current working directory. Returns combined stdout and stderr. " +
			"Output keeps the last 2000 lines or 50KB, whichever is reached first.",
		InputSchema: objectSchema(map[string]any{
			"command": stringProperty("Bash command to execute."),
			"timeout": integerProperty("Optional timeout in seconds.", 1),
		}, "command"),
	}
}

// IsConcurrencySafe 报告 shell 命令可能修改共享状态，因此必须独占执行。
func (t *bashTool) IsConcurrencySafe(_ json.RawMessage) bool {
	return false
}

// Execute 运行命令、合并标准输出与错误输出，并只保留末尾输出。
func (t *bashTool) Execute(
	parent context.Context,
	_ domain.ToolExecutionContext,
	arguments json.RawMessage,
) domain.ToolResult {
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

	ctx := parent
	cancel := func() {}
	if input.Timeout > 0 {
		ctx, cancel = context.WithTimeout(ctx, time.Duration(input.Timeout)*time.Second)
	}
	defer cancel()

	command := exec.CommandContext(ctx, "bash", "-lc", input.Command)
	command.Dir = t.root
	output := newTailBuffer(defaultMaxBytes)
	command.Stdout = output
	command.Stderr = output

	err := command.Run()
	content := output.String()
	if output.Truncated() {
		content = fmt.Sprintf("[Showing the last %s of command output.]\n%s", formatSize(defaultMaxBytes), content)
	}

	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return domain.ToolResult{
			Content: withCommandOutput(fmt.Sprintf("command timed out after %d seconds", input.Timeout), content),
			IsError: true,
		}
	}
	if err != nil {
		if errors.Is(err, exec.ErrNotFound) {
			return domain.ToolResult{
				Content: "bash was not found on PATH; install bash " +
					"(on Windows use Git Bash or WSL) and try again",
				IsError: true,
			}
		}
		var exitError *exec.ExitError
		if errors.As(err, &exitError) {
			return domain.ToolResult{
				Content: withCommandOutput(fmt.Sprintf("command exited with code %d", exitError.ExitCode()), content),
				IsError: true,
			}
		}
		return domain.ToolResult{
			Content: withCommandOutput("command failed: "+err.Error(), content),
			IsError: true,
		}
	}
	if content == "" {
		content = "(no output)"
	}
	return domain.ToolResult{Content: content}
}

// withCommandOutput 把命令状态说明与已捕获输出拼接。
func withCommandOutput(prefix, output string) string {
	if output == "" {
		return prefix
	}
	return prefix + "\n" + output
}
