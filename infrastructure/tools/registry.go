// Package tools 提供编码 Agent 使用的文件、搜索、shell 与技能工具。
package tools

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/jiawei666/egent/application/tool"
	"github.com/jiawei666/egent/config"
)

// New 在配置的工作目录中创建五个内置编码工具。
func New() (*tool.ToolRegistry, error) {
	workingDirectory := config.Default.Tools.WorkingDirectory
	if workingDirectory == "" {
		var err error
		workingDirectory, err = os.Getwd()
		if err != nil {
			return nil, fmt.Errorf("get working directory: %w", err)
		}
	}

	absoluteRoot, err := filepath.Abs(workingDirectory)
	if err != nil {
		return nil, fmt.Errorf("resolve working directory: %w", err)
	}
	info, err := os.Stat(absoluteRoot)
	if err != nil {
		return nil, fmt.Errorf("stat working directory: %w", err)
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("working directory is not a directory: %s", absoluteRoot)
	}

	base := baseTool{root: absoluteRoot}
	return tool.NewToolRegistry(
		&readTool{baseTool: base},
		&bashTool{baseTool: base, timeout: maxBashToolTimeout},
		&editTool{baseTool: base},
		&writeTool{baseTool: base},
		&grepTool{baseTool: base},
	)
}
