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
	"unicode/utf8"
)

const (
	// maxAgentInstructionsBytes 是注入模型的 AGENTS.md 内容总量上限。
	maxAgentInstructionsBytes = 32 * 1024
)

//go:embed system_prompt.md
var systemPromptTemplate string

// SystemOptions 控制系统指令中可选的工具说明。
type SystemOptions struct {
	// UpdatePlan 表示当前工具注册表提供 update_plan。
	UpdatePlan bool
}

// RuntimeOptions 描述构建运行时上下文所需的宿主环境。
type RuntimeOptions struct {
	// WorkingDirectory 是工具的绝对工作目录。
	WorkingDirectory string
	// Shell 是 bash 工具用于执行命令的 shell。
	Shell string
	// StartedAt 是当前应用实例的启动时间。
	StartedAt time.Time
}

// instructionFile 保存一个待注入模型的 AGENTS.md 文件。
type instructionFile struct {
	// Path 是文件的绝对路径。
	Path string
	// Content 是保留后的文件内容。
	Content string
}

// BuildSystemPrompt 渲染稳定的系统指令。
func BuildSystemPrompt(options SystemOptions) (string, error) {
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

// BuildRuntimeContext 构建作为独立 user 消息发送的宿主环境和 AGENTS.md 上下文。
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
	startedAt := options.StartedAt
	if startedAt.IsZero() {
		startedAt = time.Now()
	}

	root, err := repositoryRoot(absoluteDirectory)
	if err != nil {
		return "", err
	}
	instructions, err := loadAgentInstructions(root, absoluteDirectory)
	if err != nil {
		return "", err
	}

	zone, offset := startedAt.Zone()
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
		"- Session started at: `%s`\n",
		startedAt.Format("2006-01-02 15:04:05"),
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

	if len(instructions) > 0 {
		builder.WriteString("\n## AGENTS.md instructions\n\n")
		builder.WriteString(
			"The files below are ordered from the repository root to the " +
				"current working directory. Later files have more specific " +
				"scope and take precedence on conflicts.\n\n",
		)
		for _, file := range instructions {
			fmt.Fprintf(&builder, "### `%s`\n\n%s\n\n", file.Path, file.Content)
		}
	}
	return strings.TrimRight(builder.String(), "\n") + "\n", nil
}

// repositoryRoot 从起始目录向上查找包含 .git 的目录。
func repositoryRoot(start string) (string, error) {
	directory := filepath.Clean(start)
	for {
		_, err := os.Stat(filepath.Join(directory, ".git"))
		switch {
		case err == nil:
			return directory, nil
		case errors.Is(err, os.ErrNotExist):
		default:
			return "", fmt.Errorf("prompts: stat repository marker: %w", err)
		}

		parent := filepath.Dir(directory)
		if parent == directory {
			return "", nil
		}
		directory = parent
	}
}

// loadAgentInstructions 按仓库根目录到工作目录的顺序读取 AGENTS.md。
func loadAgentInstructions(root, workingDirectory string) ([]instructionFile, error) {
	directories, err := directoriesBetween(root, workingDirectory)
	if err != nil {
		return nil, err
	}

	files := make([]instructionFile, 0)
	remaining := maxAgentInstructionsBytes
	for _, directory := range directories {
		path := filepath.Join(directory, "AGENTS.md")
		info, err := os.Stat(path)
		switch {
		case errors.Is(err, os.ErrNotExist):
			continue
		case err != nil:
			return nil, fmt.Errorf("prompts: stat %s: %w", path, err)
		case info.IsDir():
			continue
		}

		data, err := os.ReadFile(path)
		if err != nil {
			return nil, fmt.Errorf("prompts: read %s: %w", path, err)
		}
		content := strings.TrimSpace(string(data))
		if content == "" {
			continue
		}
		if remaining <= 0 {
			files = append(files, instructionFile{
				Path: path,
				Content: "[Remaining AGENTS.md content was not loaded " +
					"because of the size limit]",
			})
			break
		}

		truncated := false
		if len(content) > remaining {
			content = truncateUTF8(content, remaining)
			truncated = true
		}
		if truncated {
			content += "\n\n[Content truncated because of the size limit]"
		}
		files = append(files, instructionFile{Path: path, Content: content})
		remaining -= min(len(content), remaining)
		if truncated {
			break
		}
	}
	return files, nil
}

// directoriesBetween 返回从根目录到工作目录的逐层目录列表。
func directoriesBetween(root, workingDirectory string) ([]string, error) {
	workingDirectory = filepath.Clean(workingDirectory)
	if root == "" {
		return []string{workingDirectory}, nil
	}
	root = filepath.Clean(root)

	relative, err := filepath.Rel(root, workingDirectory)
	if err != nil {
		return nil, fmt.Errorf("prompts: resolve working directory relative to root: %w", err)
	}
	if relative == ".." ||
		strings.HasPrefix(relative, ".."+string(os.PathSeparator)) {
		return []string{workingDirectory}, nil
	}

	directories := []string{root}
	current := root
	if relative == "." {
		return directories, nil
	}
	for _, part := range strings.Split(relative, string(os.PathSeparator)) {
		if part == "" || part == "." {
			continue
		}
		current = filepath.Join(current, part)
		directories = append(directories, current)
	}
	return directories, nil
}

// truncateUTF8 在字节上限内截断文本并保持 UTF-8 边界。
func truncateUTF8(value string, limit int) string {
	if limit <= 0 {
		return ""
	}
	if len(value) <= limit {
		return value
	}
	value = value[:limit]
	for !utf8.ValidString(value) {
		value = value[:len(value)-1]
	}
	return value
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
