package main

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// runTestCommand 用丢弃的标准输入输出执行一次性命令。
func runTestCommand(t *testing.T, args ...string) (string, string, bool, error) {
	t.Helper()
	var stdout, stderr bytes.Buffer
	handled, err := runCommand(context.Background(), args, &stdout, &stderr)
	return stdout.String(), stderr.String(), handled, err
}

// TestRunCommandVersion 验证 --version 输出构建版本号。
func TestRunCommandVersion(t *testing.T) {
	original := version
	version = "1.2.3"
	t.Cleanup(func() { version = original })

	out, _, handled, err := runTestCommand(t, "--version")
	if err != nil {
		t.Fatalf("runCommand() error = %v", err)
	}
	if !handled {
		t.Fatal("handled = false, want true")
	}
	if out != "egent 1.2.3\n" {
		t.Fatalf("output = %q", out)
	}
}

// TestRunCommandHelp 验证 --help 输出用法说明。
func TestRunCommandHelp(t *testing.T) {
	out, _, handled, err := runTestCommand(t, "--help")
	if err != nil || !handled {
		t.Fatalf("runCommand() = %v, %v", handled, err)
	}
	for _, want := range []string{"config init", "-p, --print", "--cwd"} {
		if !strings.Contains(out, want) {
			t.Fatalf("output = %q, want %q", out, want)
		}
	}
}

// TestRunCommandNoArgs 验证不带参数时继续启动 TUI。
func TestRunCommandNoArgs(t *testing.T) {
	_, _, handled, err := runTestCommand(t)
	if err != nil || handled {
		t.Fatalf("runCommand() = %v, %v, want handled=false", handled, err)
	}
}

// TestRunCommandUnknownCommand 验证未知命令返回用法错误。
func TestRunCommandUnknownCommand(t *testing.T) {
	_, _, handled, err := runTestCommand(t, "serve")
	if err == nil || !handled {
		t.Fatalf("runCommand() = %v, %v, want handled error", handled, err)
	}
	if !errors.Is(err, errUsage) {
		t.Fatalf("error = %v, want usage error", err)
	}
}

// TestRunCommandPrintConsumesPromptValue 验证 -p 后面的值被当作提示词而不是选项。
//
// 空提示词会回退到标准输入并报用法错误；如果下标错位，这里会变成未知选项错误。
func TestRunCommandPrintConsumesPromptValue(t *testing.T) {
	_, _, handled, err := runTestCommand(t, "-p", "")
	if !handled {
		t.Fatal("handled = false, want true")
	}
	if !errors.Is(err, errUsage) {
		t.Fatalf("error = %v, want usage error", err)
	}
	if strings.Contains(err.Error(), "unknown option") {
		t.Fatalf("prompt value treated as option: %v", err)
	}
}

// TestRunCommandPrintRejectsUnknownOption 验证 -p 拒绝未知选项且不调用模型。
func TestRunCommandPrintRejectsUnknownOption(t *testing.T) {
	_, _, handled, err := runTestCommand(t, "-p", "-", "--bogus")
	if !handled || err == nil {
		t.Fatalf("runCommand() = %v, %v, want handled error", handled, err)
	}
	if !errors.Is(err, errUsage) {
		t.Fatalf("error = %v, want usage error", err)
	}
}

// TestParsePrintArgs 验证一次性命令的参数解析。
func TestParsePrintArgs(t *testing.T) {
	tests := []struct {
		name string
		args []string
		want printOptions
	}{
		{
			name: "完整参数",
			args: []string{
				"-p",
				"--cwd", "/tmp/repo",
				"--session", "session_abc",
				"-v",
				"修复构建",
			},
			want: printOptions{
				print:            true,
				prompt:           "修复构建",
				workingDirectory: "/tmp/repo",
				sessionID:        "session_abc",
				verbose:          true,
			},
		},
		{
			name: "等号写法",
			args: []string{"--print", "--cwd=/tmp/repo", "--session=s1", "修复构建"},
			want: printOptions{
				print:            true,
				prompt:           "修复构建",
				workingDirectory: "/tmp/repo",
				sessionID:        "s1",
			},
		},
		{
			name: "长短选项等价",
			args: []string{"-print", "-verbose", "修复构建"},
			want: printOptions{print: true, prompt: "修复构建", verbose: true},
		},
		{
			name: "紧跟选项不会吃掉提示词",
			args: []string{"-p", "-v", "修复构建"},
			want: printOptions{print: true, prompt: "修复构建", verbose: true},
		},
		{
			name: "连字符表示标准输入",
			args: []string{"-p", "-"},
			want: printOptions{print: true, prompt: "-"},
		},
		{
			name: "双连字符转义以连字符开头的提示词",
			args: []string{"-p", "--", "-请改成异步"},
			want: printOptions{print: true, prompt: "-请改成异步"},
		},
		{
			name: "只有开关时提示词为空",
			args: []string{"-p", "-v"},
			want: printOptions{print: true, verbose: true},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got, err := parsePrintArgs(test.args)
			if err != nil {
				t.Fatalf("parsePrintArgs() error = %v", err)
			}
			if got != test.want {
				t.Fatalf("parsePrintArgs() = %+v, want %+v", got, test.want)
			}
		})
	}
}

// TestParsePrintArgsRequiresValue 验证带值选项缺值时返回错误。
func TestParsePrintArgsRequiresValue(t *testing.T) {
	for _, args := range [][]string{{"--cwd"}, {"-session"}, {"--session"}} {
		if _, err := parsePrintArgs(args); err == nil {
			t.Fatalf("parsePrintArgs(%v) error = nil, want missing value error", args)
		}
	}
}

// TestParsePrintArgsRejectsTrailingOptions 验证选项写在提示词之后会被发现。
func TestParsePrintArgsRejectsTrailingOptions(t *testing.T) {
	_, err := parsePrintArgs([]string{"-p", "修复构建", "-v"})
	if err == nil {
		t.Fatal("parsePrintArgs() error = nil, want trailing option error")
	}
	if !strings.Contains(err.Error(), "put options before the prompt") {
		t.Fatalf("error = %v, want placement hint", err)
	}
}

// TestRunCommandPrintAcceptsFlagOrder 验证选项可以写在 -p 之前或之后。
func TestRunCommandPrintAcceptsFlagOrder(t *testing.T) {
	for _, args := range [][]string{
		{"--cwd", "/tmp", "-p"},
		{"-p", "--cwd", "/tmp"},
		{"-p", "-v"},
	} {
		_, _, handled, err := runTestCommand(t, args...)
		if !handled || !errors.Is(err, errUsage) {
			t.Fatalf("runCommand(%v) = %v, %v, want usage error", args, handled, err)
		}
		if strings.Contains(err.Error(), "unknown command") {
			t.Fatalf("runCommand(%v) error = %v, want one-shot parsing", args, err)
		}
	}
}

// TestRunCommandPrintHelp 验证 -p --help 打印一次性命令帮助且不调用模型。
func TestRunCommandPrintHelp(t *testing.T) {
	out, _, handled, err := runTestCommand(t, "-p", "--help")
	if err != nil || !handled {
		t.Fatalf("runCommand() = %v, %v", handled, err)
	}
	if !strings.Contains(out, "Usage: egent -p") {
		t.Fatalf("output = %q, want one-shot usage", out)
	}
}

// TestReadPrompt 验证从管道读取提示词并保留原始换行。
func TestReadPrompt(t *testing.T) {
	got, err := readPrompt(strings.NewReader("修复构建失败\n第二行\n"))
	if err != nil {
		t.Fatalf("readPrompt() error = %v", err)
	}
	if want := "修复构建失败\n第二行\n"; got != want {
		t.Fatalf("readPrompt() = %q, want %q", got, want)
	}
}

// TestRunConfigCommandRejectsUnknownOption 验证 config init 的未知选项属于用法错误。
func TestRunConfigCommandRejectsUnknownOption(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)

	for _, args := range [][]string{
		{"config", "init", "--bogus"},
		{"config", "init", "extra"},
		{"config", "serve"},
	} {
		_, _, handled, err := runTestCommand(t, args...)
		if !handled || !errors.Is(err, errUsage) {
			t.Fatalf("runCommand(%v) = %v, %v, want usage error", args, handled, err)
		}
	}
}

// TestRunConfigInitHelp 验证 config init -h 打印子命令用法。
func TestRunConfigInitHelp(t *testing.T) {
	out, _, handled, err := runTestCommand(t, "config", "init", "-h")
	if err != nil || !handled {
		t.Fatalf("runCommand() = %v, %v", handled, err)
	}
	if !strings.Contains(out, "egent config init") {
		t.Fatalf("output = %q, want subcommand usage", out)
	}
}

// TestRunConfigInitWritesTemplate 验证 config init 在配置目录写入模板。
func TestRunConfigInitWritesTemplate(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)

	out, _, handled, err := runTestCommand(t, "config", "init")
	if err != nil || !handled {
		t.Fatalf("runCommand() = %v, %v", handled, err)
	}
	path := filepath.Join(home, ".egent", "config.json")
	if _, statErr := os.Stat(path); statErr != nil {
		t.Fatalf("stat config error = %v", statErr)
	}
	if !strings.Contains(out, path) {
		t.Fatalf("output = %q, want path %q", out, path)
	}

	if _, _, _, err := runTestCommand(t, "config", "init"); err == nil {
		t.Fatal("second config init error = nil, want exists error")
	}
	if _, _, _, err := runTestCommand(t, "config", "init", "--force"); err != nil {
		t.Fatalf("config init --force error = %v", err)
	}
}
