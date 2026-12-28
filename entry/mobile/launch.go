package mobile

import (
	"context"
	"errors"
	"fmt"
	"html"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/jiawei666/egent/config"
)

const launchLabel = "me.yuanjiawei.egent.mobile"

// Enable 校验隧道配置后安装当前用户的登录项。重复启用不打断已有连接。
func Enable(ctx context.Context, version string) error {
	loaded, err := Enabled(ctx)
	if err != nil {
		return err
	}
	if loaded && runtime.GOOS == "darwin" {
		return nil
	}
	m, err := config.LoadMobile(version)
	if err != nil {
		return err
	}
	m, err = m.Resolve(gatewayPort)
	if err != nil {
		return err
	}
	if err := validateTunnel(ctx, m); err != nil {
		return err
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	switch runtime.GOOS {
	case "linux":
		if loaded {
			return systemctl(ctx, "start", unitName)
		}
		return enableUnit(ctx, exe, home)
	case "windows":
		return enableTask(ctx, exe, home)
	}
	logPath := filepath.Join(home, "Library", "Logs", launchLabel, "stderr.log")
	if err := os.MkdirAll(filepath.Dir(logPath), 0o700); err != nil {
		return err
	}
	log, err := os.OpenFile(logPath, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	if err := errors.Join(log.Chmod(0o600), log.Close()); err != nil {
		return err
	}
	path := launchPath(home)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	return installFile(path, launchPlist(exe, home, logPath), func() error {
		return runLaunchCommand(ctx, "launchctl", "bootstrap", launchDomain(), path)
	})
}

// installFile 注册失败时恢复原来的登录配置。
func installFile(path string, data []byte, register func() error) error {
	previous, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if err := writeServiceFile(path, data); err != nil {
		return err
	}
	if err := register(); err != nil {
		// 恢复原来的登录项，避免本次启用失败却在下次登录时启动。
		if previous != nil {
			return errors.Join(err, writeServiceFile(path, previous))
		}
		return errors.Join(err, os.Remove(path))
	}
	return nil
}

// validateTunnel 检查规则语法和实际匹配的源站，防止域名仍指向旧服务。
func validateTunnel(ctx context.Context, m config.Mobile) error {
	path := m.TunnelConfig
	if err := runLaunchCommand(ctx, "cloudflared", "tunnel", "--config", path, "ingress", "validate"); err != nil {
		return err
	}
	url := m.Endpoint + "/"
	out, err := exec.CommandContext(ctx, "cloudflared", "tunnel", "--config", path, "ingress", "rule", url).CombinedOutput()
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return fmt.Errorf("cloudflared ingress rule: %w: %s", err, strings.TrimSpace(string(out)))
	}
	for line := range strings.SplitSeq(string(out), "\n") {
		if strings.TrimSpace(line) == "service: http://127.0.0.1:18766" {
			return nil
		}
	}
	return fmt.Errorf("%s 必须在 %s 中转发至 http://127.0.0.1:18766", url, path)
}

// Disable 只卸载当前用户的手机访问服务，独立内核继续运行。
func Disable(ctx context.Context) error {
	switch runtime.GOOS {
	case "linux":
		return disableUnit(ctx)
	case "windows":
		return disableTask(ctx)
	}
	loaded, err := Enabled(ctx)
	if err != nil {
		return err
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	if loaded {
		if err := runLaunchCommand(ctx, "launchctl", "bootout", launchDomain()+"/"+launchLabel); err != nil {
			return err
		}
	}
	if err := os.Remove(launchPath(home)); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

// Enabled 查询当前用户的手机访问服务。
func Enabled(ctx context.Context) (bool, error) {
	switch runtime.GOOS {
	case "linux":
		return unitEnabled(ctx)
	case "windows":
		return taskEnabled(ctx)
	case "darwin":
	default:
		return false, fmt.Errorf("%s 不支持托管手机访问", runtime.GOOS)
	}
	err := runLaunchCommand(ctx, "launchctl", "print", launchDomain()+"/"+launchLabel)
	var exit *exec.ExitError
	// launchctl 的 113 表示找不到服务。权限和登录域错误必须交给调用者处理。
	if errors.As(err, &exit) && exit.ExitCode() == 113 {
		return false, nil
	}
	return err == nil, err
}

func launchDomain() string { return fmt.Sprintf("gui/%d", os.Getuid()) }

func launchPath(home string) string {
	return filepath.Join(home, "Library", "LaunchAgents", launchLabel+".plist")
}

// runLaunchCommand 只在失败时返回命令诊断，避免输出 launchctl print 中的环境变量。
func runLaunchCommand(ctx context.Context, name string, args ...string) error {
	out, err := exec.CommandContext(ctx, name, args...).CombinedOutput()
	if err == nil {
		return nil
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	return fmt.Errorf("%s %s: %w: %s", name, args[0], err, strings.TrimSpace(string(out)))
}

// writeServiceFile 在同一目录原子替换，避免系统读取未写完的文件。
func writeServiceFile(path string, data []byte) error {
	file, err := os.CreateTemp(filepath.Dir(path), ".mobile-*")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	_, err = file.Write(data)
	if err := errors.Join(err, file.Close()); err != nil {
		return err
	}
	return os.Rename(file.Name(), path)
}

// launchPlist 仅传入查找子命令所需的 PATH 和固定的内核地址。
func launchPlist(exe, home, logPath string) []byte {
	return []byte(fmt.Sprintf(`<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0"><dict>
<key>Label</key><string>%s</string>
<key>ProgramArguments</key><array><string>%s</string><string>mobile</string><string>run</string></array>
<key>WorkingDirectory</key><string>%s</string>
<key>EnvironmentVariables</key><dict>
<key>PATH</key><string>%s</string>
<key>EGENT_SERVE_ADDR</key><string>127.0.0.1:8765</string>
</dict>
<key>KeepAlive</key><true/>
<key>ThrottleInterval</key><integer>15</integer>
<key>StandardErrorPath</key><string>%s</string>
</dict></plist>
`, launchLabel, html.EscapeString(exe), html.EscapeString(home), html.EscapeString(os.Getenv("PATH")), html.EscapeString(logPath)))
}
