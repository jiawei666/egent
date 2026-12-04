package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

const (
	// StateFileName 是配置目录中记录本机运行偏好状态的文件名。
	StateFileName = "state.json"
)

// State 是 egent 自己维护的运行偏好状态。
//
// 它与用户手写的 config.json 分开存放：主配置严格解析且由用户维护，程序
// 回写会打乱格式和字段顺序；这里只保存程序自己产生、下次启动要接着用的值。
type State struct {
	// Model 是最近一次选中的模型标识；空表示还没有选中记录。
	Model string `json:"model,omitempty"`
}

// StateFile 返回状态文件的绝对路径。
func StateFile() (string, error) {
	dir, err := ConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, StateFileName), nil
}

// LoadState 读取状态文件；文件不存在时返回零值。
func LoadState() (State, error) {
	path, err := StateFile()
	if err != nil {
		return State{}, err
	}
	content, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return State{}, nil
		}
		return State{}, fmt.Errorf("read state file %s: %w", path, err)
	}

	var state State
	if err := json.Unmarshal(content, &state); err != nil {
		return State{}, fmt.Errorf("parse state file %s: %w", path, err)
	}
	state.Model = strings.TrimSpace(state.Model)
	return state, nil
}

// SaveState 覆盖写入状态文件，权限保持 0600。
func SaveState(state State) error {
	path, err := StateFile()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return fmt.Errorf("create state directory: %w", err)
	}
	content, err := json.MarshalIndent(state, "", "  ")
	if err != nil {
		return fmt.Errorf("encode state: %w", err)
	}
	if err := os.WriteFile(path, append(content, '\n'), 0o600); err != nil {
		return fmt.Errorf("write state file %s: %w", path, err)
	}
	return os.Chmod(path, 0o600)
}
