// Package prompts 构建稳定系统指令和运行时上下文。
package prompts

import (
	_ "embed"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	goruntime "runtime"
	"strings"
	"text/template"
	"time"

	"github.com/jiawei666/egent/pkg/workspace"
)

// systemPromptTemplate 是嵌入的稳定系统指令模板正文。
//
//go:embed system_prompt.md
var systemPromptTemplate string

// RuntimeOptions 描述构建运行时上下文所需的宿主环境。
type RuntimeOptions struct {
	// WorkingDirectory 是工具的绝对工作目录。
	WorkingDirectory string
	// Shell 是 bash 工具用于执行命令的 shell。
	Shell string
	// SkillsCatalog 是已渲染的技能清单小节；为空时不注入技能说明。
	SkillsCatalog string
}

// BuildSystemPrompt 渲染稳定的系统指令。
func BuildSystemPrompt() (string, error) {
	parsed, err := template.New("system_prompt").
		Option("missingkey=error").
		Parse(systemPromptTemplate)
	if err != nil {
		return "", fmt.Errorf("prompts: parse system template: %w", err)
	}

	var builder strings.Builder
	if err := parsed.Execute(&builder, nil); err != nil {
		return "", fmt.Errorf("prompts: render system template: %w", err)
	}
	return strings.TrimRight(builder.String(), "\n") + "\n", nil
}

// BuildRuntimeContext 构建作为独立 user 消息发送的宿主环境和 AGENTS.md 路径上下文。
func BuildRuntimeContext(options RuntimeOptions) (string, error) {
	workingDirectory := strings.TrimSpace(options.WorkingDirectory)
	if workingDirectory == "" {
		return "", fmt.Errorf("prompts: working directory is required")
	}
	absoluteDirectory, err := filepath.Abs(workingDirectory)
	if err != nil {
		return "", fmt.Errorf("prompts: resolve working directory: %w", err)
	}
	absoluteDirectory = filepath.Clean(absoluteDirectory)

	shell := strings.TrimSpace(options.Shell)
	if shell == "" {
		shell = "bash"
	}

	root, err := workspace.RepositoryRoot(absoluteDirectory)
	if err != nil {
		return "", err
	}
	instructions, err := loadAgentInstructions(root, absoluteDirectory)
	if err != nil {
		return "", err
	}

	zone, offset := time.Now().Zone()
	if zone == "" {
		zone = "Local"
	}

	var builder strings.Builder
	builder.WriteString("# Runtime context\n\n")
	fmt.Fprintf(&builder, "- Working directory: `%s`\n", absoluteDirectory)
	fmt.Fprintf(&builder, "- Operating system: `%s`\n", goruntime.GOOS)
	fmt.Fprintf(&builder, "- CPU architecture: `%s`\n", goruntime.GOARCH)
	fmt.Fprintf(
		&builder,
		"- Shell: `%s` (the bash tool executes commands with `bash -lc`)\n",
		shell,
	)
	fmt.Fprintf(
		&builder,
		"- Time zone: `%s` (UTC%s)\n",
		zone,
		formatUTCOffset(offset),
	)
	if root != "" {
		fmt.Fprintf(&builder, "- Git repository root: `%s`\n", root)
	}

	if catalog := strings.TrimSpace(options.SkillsCatalog); catalog != "" {
		builder.WriteString("\n")
		builder.WriteString(catalog)
		builder.WriteString("\n")
	}

	if len(instructions) > 0 {
		builder.WriteString("\n## AGENTS.md instructions\n\n")
		builder.WriteString(
			"The files below are ordered from the repository root to the " +
				"current working directory and are not included here. Read the " +
				"relevant ones with the `read` tool before changing code: later " +
				"files have more specific scope and take precedence on conflicts.\n\n",
		)
		for _, path := range instructions {
			fmt.Fprintf(&builder, "- `%s`\n", path)
		}
		builder.WriteString("\n")
	}
	return strings.TrimRight(builder.String(), "\n") + "\n", nil
}

// loadAgentInstructions 按仓库根目录到工作目录的顺序收集 AGENTS.md 路径。
//
// 只收集路径、不读正文：正文一旦拼进上下文，模型就没有理由再打开它，规则是被
// 遵守还是被忽略都看不出来；给出路径让模型按需读取，读到的也总是磁盘上的当前版本。
func loadAgentInstructions(root, workingDirectory string) ([]string, error) {
	directories, err := workspace.Directories(root, workingDirectory)
	if err != nil {
		return nil, err
	}

	paths := make([]string, 0, len(directories))
	for _, directory := range directories {
		path := filepath.Join(directory, "AGENTS.md")
		info, err := os.Stat(path)
		switch {
		case errors.Is(err, os.ErrNotExist):
			continue
		case err != nil:
			return nil, fmt.Errorf("prompts: stat %s: %w", path, err)
		case info.IsDir(), info.Size() == 0:
			continue
		}
		paths = append(paths, path)
	}
	return paths, nil
}

// formatUTCOffset 把秒偏移格式化为 UTC+08:00 形式的文本。
func formatUTCOffset(offset int) string {
	sign := "+"
	if offset < 0 {
		sign = "-"
		offset = -offset
	}
	return fmt.Sprintf("%s%02d:%02d", sign, offset/3600, (offset%3600)/60)
}
