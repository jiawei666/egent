package mobile

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

func taskEnabled(ctx context.Context) (bool, error) {
	out, err := runTaskScript(ctx, "status", "", "")
	if err != nil {
		return false, err
	}
	switch out {
	case "True":
		return true, nil
	case "False":
		return false, nil
	default:
		return false, fmt.Errorf("计划任务状态异常: %q", out)
	}
}

func enableTask(ctx context.Context, exe, home string) error {
	_, err := runTaskScript(ctx, "enable", exe, home)
	return err
}

func disableTask(ctx context.Context) error {
	_, err := runTaskScript(ctx, "disable", "", "")
	return err
}

// 路径只作为环境变量传给 PowerShell，不参与脚本解析。
func runTaskScript(ctx context.Context, op, exe, home string) (string, error) {
	return runPowerShell(ctx, taskScript, "EGENT_TASK_OP="+op, "EGENT_TASK_EXE="+exe, "EGENT_TASK_HOME="+home)
}

func runPowerShell(ctx context.Context, script string, env ...string) (string, error) {
	root := os.Getenv("SystemRoot")
	if !filepath.IsAbs(root) {
		return "", fmt.Errorf("SystemRoot 无效: %q", root)
	}
	ps := filepath.Join(root, "System32", "WindowsPowerShell", "v1.0", "powershell.exe")
	cmd := exec.CommandContext(ctx, ps, "-NoProfile", "-NonInteractive", "-Command", script)
	cmd.Env = append(os.Environ(), env...)
	out, err := cmd.CombinedOutput()
	if ctx.Err() != nil {
		return "", ctx.Err()
	}
	text := strings.TrimSpace(string(out))
	if err != nil {
		return "", fmt.Errorf("计划任务: %w: %s", err, text)
	}
	return text, nil
}

// 通过根目录和完整任务名精确查找。仅将 ERROR_FILE_NOT_FOUND 视作未注册。
// 注册标记用于防止覆盖或停止同名的其他任务。停止时只操作计划任务实例。
const taskScript = `
$ErrorActionPreference = 'Stop'
[Console]::OutputEncoding = [Text.Encoding]::UTF8
$sid = [Security.Principal.WindowsIdentity]::GetCurrent().User.Value
$name = '` + launchLabel + `-' + $sid
$service = New-Object -ComObject Schedule.Service
$service.Connect()
` + taskOperation

const taskOperation = `
$folder = $service.GetFolder('\')
$task = $null
try {
    $task = $folder.GetTask($name)
} catch {
    if ($_.Exception.GetBaseException().HResult -ne -2147024894) { throw }
}
if ($task -and $task.Definition.RegistrationInfo.Source -ne $name) {
    throw "Task name already in use: $name"
}
switch ($env:EGENT_TASK_OP) {
    'status' { [bool]($task -and $task.Enabled) }
    'disable' {
        if ($task) {
            $task.Stop(0)
            $folder.DeleteTask($name, 0)
        }
    }
    'enable' {
        if ($task -and $task.Enabled) {
            if ($task.State -ne 4) { $null = $task.Run($null) } # TASK_STATE_RUNNING
            return
        }
        $definition = $service.NewTask(0)
        $definition.RegistrationInfo.Source = $name
        $definition.Principal.UserId = $sid
        $definition.Principal.LogonType = 3 # TASK_LOGON_INTERACTIVE_TOKEN
        $definition.Principal.RunLevel = 0 # TASK_RUNLEVEL_LUA
        $trigger = $definition.Triggers.Create(9) # TASK_TRIGGER_LOGON
        $trigger.UserId = $sid
        $action = $definition.Actions.Create(0) # TASK_ACTION_EXEC
        $action.Path = $env:EGENT_TASK_EXE
        $action.Arguments = 'mobile run'
        $action.WorkingDirectory = $env:EGENT_TASK_HOME
        $settings = $definition.Settings
        $settings.DisallowStartIfOnBatteries = $false
        $settings.StopIfGoingOnBatteries = $false
        $settings.ExecutionTimeLimit = 'PT0S'
        $settings.RestartInterval = 'PT1M'
        $settings.RestartCount = 999
        $flags = if ($task) { 4 } else { 2 } # TASK_UPDATE / TASK_CREATE
        $registered = $folder.RegisterTaskDefinition($name, $definition, $flags, $sid, $null, 3)
        try {
            $null = $registered.Run($null)
        } catch {
            if ($task) { $registered.Enabled = $false } else { $folder.DeleteTask($name, 0) }
            throw
        }
    }
}
`
