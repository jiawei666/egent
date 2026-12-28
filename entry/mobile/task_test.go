package mobile

import (
	"runtime"
	"testing"
)

// Test手机访问计划任务 只解析完整脚本，用内存对象代替计划任务服务执行操作。
func Test手机访问计划任务(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("需要 Windows PowerShell")
	}
	const fixture = `
$ErrorActionPreference = 'Stop'
$null = [scriptblock]::Create($env:EGENT_SCRIPT)
$sid = 'S-1-5-21-123'
$name = 'me.yuanjiawei.egent.mobile-' + $sid
$actionData = @{ Path=''; Arguments=''; WorkingDirectory='' }
$triggerData = @{ UserId='' }
$def = @{
    RegistrationInfo=@{}; Principal=@{}; Settings=@{}
    Actions=[pscustomobject]@{}; Triggers=[pscustomobject]@{}
}
$def.Actions | Add-Member ScriptMethod Create { if ($args[0] -ne 0) { throw 'action' }; $actionData }
$def.Triggers | Add-Member ScriptMethod Create { if ($args[0] -ne 9) { throw 'trigger' }; $triggerData }
$service = [pscustomobject]@{ Task=$null; Running=$false; Fail=$false }
$service | Add-Member ScriptMethod GetFolder { if ($args[0] -ne '\') { throw 'folder' }; $this }
$service | Add-Member ScriptMethod GetTask {
    if ($args[0] -ne $name) { throw 'name' }
    if (!$this.Task) { throw [IO.FileNotFoundException]::new() }
    $this.Task
}
$service | Add-Member ScriptMethod NewTask { $def }
$service | Add-Member ScriptMethod RegisterTaskDefinition {
    if ($args[0] -ne $name -or $args[2] -ne 2 -or $args[3] -ne $sid -or $args[5] -ne 3) { throw 'register' }
    $this.Task = [pscustomobject]@{ Definition=$args[1]; Enabled=$true; State=3 }
    $this.Task | Add-Member ScriptMethod Run {
        if ($service.Fail) { throw 'start' }
        if ($service.Running) { throw 'already running' }
        $service.Running=$true
        $this.State=4
    }
    $this.Task | Add-Member ScriptMethod Stop { $service.Running=$false }
    $this.Task
}
$service | Add-Member ScriptMethod DeleteTask {
    if ($args[0] -ne $name -or $this.Running) { throw 'delete' }
    $this.Task=$null
}
function Invoke-Operation($op) {
    $env:EGENT_TASK_OP = $op
` + taskOperation + `
}
if (Invoke-Operation status) { throw 'initial' }
Invoke-Operation enable
if (!(Invoke-Operation status) -or !$service.Running) { throw 'enabled' }
Invoke-Operation enable
$service.Task.State=3
$service.Running=$false
Invoke-Operation enable
if (!$service.Running) { throw 'restart' }
if ($def.Principal.UserId -ne $sid -or $def.Principal.RunLevel -ne 0 -or
    $def.Principal.LogonType -ne 3 -or $triggerData.UserId -ne $sid -or
    $def.Settings.ExecutionTimeLimit -ne 'PT0S' -or $def.Settings.RestartCount -lt 1 -or
    $actionData.Path -ne $env:EGENT_TASK_EXE -or $actionData.WorkingDirectory -ne $env:EGENT_TASK_HOME -or
    $actionData.Arguments -ne 'mobile run') { throw 'definition' }
$def.RegistrationInfo.Source = 'other'
try { Invoke-Operation disable } catch { if ($_.Exception.Message -notlike 'Task name already*') { throw } }
if (!$service.Running -or !$service.Task) { throw 'unrelated' }
$def.RegistrationInfo.Source = $name
Invoke-Operation disable
Invoke-Operation disable
if ($service.Task -or $service.Running) { throw 'disable' }
$service.Fail=$true
try { Invoke-Operation enable } catch { if ($_.Exception.Message -notlike '*start*') { throw } }
if ($service.Task) { throw 'rollback' }
'OK'
`
	const home = `C:\Users\手机 & $x ' [a]`
	out, err := runPowerShell(t.Context(), fixture, "EGENT_SCRIPT="+taskScript,
		"EGENT_TASK_HOME="+home, "EGENT_TASK_EXE="+home+`\egent.exe`)
	if err != nil || out != "OK" {
		t.Fatalf("计划任务验证失败: %q, %v", out, err)
	}
}
