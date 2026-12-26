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

	"github.com/jiawei666/egent/infrastructure/workspace"
)

// systemPromptTemplate 是嵌入的稳定系统指令模板正文。
//
//go:embed system_prompt.md
var systemPromptTemplate string

// runtimeContextTemplate 是嵌入的运行时上下文模板正文。
//
//go:embed runtime_context.md
var runtimeContextTemplate string

// RuntimeOptions 描述构建运行时上下文所需的宿主环境。
type RuntimeOptions struct {
	// WorkingDirectory 是工具的绝对工作目录。
	WorkingDirectory string
	// Shell 是 bash 工具用于执行命令的 shell。
	Shell string
	// SkillsCatalog 是已渲染的技能清单小节；为空时不注入技能说明。
	SkillsCatalog string
}

// SystemPromptOptions 控制只有部分 Agent 具备的指令章节。
type SystemPromptOptions struct {
	// Goals 表示包含 goal 工具章节；只有主 Agent 注册了这三个工具。
	Goals bool
	// Plan 表示包含清单工具章节；同样只有主 Agent 注册了 todo_write。
	Plan bool
	// Subagents 表示包含子 Agent 工具章节；只有主 Agent 注册了 subagent。
	Subagents bool
}

// BuildSystemPrompt 渲染稳定的系统指令。
func BuildSystemPrompt(options SystemPromptOptions) (string, error) {
	parsed, err := template.New("system_prompt").
		Option("missingkey=error").
		Parse(systemPromptTemplate)
	if err != nil {
		return "", fmt.Errorf("prompts: parse system template: %w", err)
	}

	var builder strings.Builder
	if err := parsed.Execute(&builder, options); err != nil {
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

	data := runtimeContextData{
		WorkingDirectory:  absoluteDirectory,
		GOOS:              goruntime.GOOS,
		GOARCH:            goruntime.GOARCH,
		Shell:             shell,
		TimeZone:          zone,
		UTCOffset:         formatUTCOffset(offset),
		GitRoot:           root,
		SkillsCatalog:     strings.TrimSpace(options.SkillsCatalog),
		AgentInstructions: instructions,
	}
	parsed, err := template.New("runtime_context").
		Option("missingkey=error").
		Parse(runtimeContextTemplate)
	if err != nil {
		return "", fmt.Errorf("prompts: parse runtime context template: %w", err)
	}

	var builder strings.Builder
	if err := parsed.Execute(&builder, data); err != nil {
		return "", fmt.Errorf("prompts: render runtime context template: %w", err)
	}
	return strings.TrimRight(builder.String(), "\n") + "\n", nil
}

// runtimeContextData 是运行时上下文模板的渲染数据。
type runtimeContextData struct {
	// WorkingDirectory 是绝对工作目录。
	WorkingDirectory string
	// GOOS 是宿主操作系统。
	GOOS string
	// GOARCH 是宿主 CPU 架构。
	GOARCH string
	// Shell 是 bash 工具使用的 shell。
	Shell string
	// TimeZone 是时区名称。
	TimeZone string
	// UTCOffset 是 UTC 偏移的展示文本。
	UTCOffset string
	// GitRoot 是仓库根目录，非仓库时为空。
	GitRoot string
	// SkillsCatalog 是已渲染的技能清单，为空时不输出。
	SkillsCatalog string
	// AgentInstructions 是从仓库根目录到工作目录的 AGENTS.md 路径。
	AgentInstructions []string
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
