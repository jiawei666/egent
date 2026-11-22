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

type bashTool struct {
	baseTool
}

type bashInput struct {
	Command string `json:"command"`
	Timeout int    `json:"timeout"`
}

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

func (t *bashTool) Execute(parent context.Context, arguments json.RawMessage) domain.ToolResult {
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

func withCommandOutput(prefix, output string) string {
	if output == "" {
		return prefix
	}
	return prefix + "\n" + output
}
