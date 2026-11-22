package tools

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/jiawei666/egent/config"
	"github.com/jiawei666/egent/domain"
)

// New creates the seven built-in coding tools in the configured working directory.
func New() (*domain.ToolRegistry, error) {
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
	return domain.NewToolRegistry(
		&readTool{baseTool: base},
		&bashTool{baseTool: base},
		&editTool{baseTool: base},
		&writeTool{baseTool: base},
		&grepTool{baseTool: base},
		&findTool{baseTool: base},
		&lsTool{baseTool: base},
	)
}
