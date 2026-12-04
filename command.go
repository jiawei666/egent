// 本文件是 egent 的命令行入口：子命令分发、一次性命令的选项解析、退出码约定，
// 以及 config 子命令；进程生命周期与 TUI 装配留在 main.go。

package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/jiawei666/egent/config"
	"github.com/jiawei666/egent/ui/headless"
)

// errUsage 标记命令行用法错误，调用方据此使用独立退出码。
var errUsage = errors.New("usage error")

// exitFor 按一次性命令的错误类型选择退出码。
//
// 脚本和 CI 靠退出码区分「轮次正常结束」和「轮次失败」，所以这里固定为
// 0 完成、1 失败、2 用法错误、130 被信号中断。
func exitFor(err error) {
	switch {
	case err == nil:
		return
	case errors.Is(err, errUsage):
		fmt.Fprintln(os.Stderr, "egent:", err)
		os.Exit(2)
	case errors.Is(err, context.Canceled):
		fmt.Fprintln(os.Stderr, "egent: interrupted")
		os.Exit(130)
	default:
		fmt.Fprintln(os.Stderr, "egent:", err)
		os.Exit(1)
	}
}

// runCommand 处理版本、帮助、一次性轮次和配置初始化等命令。
//
// 返回的 handled 为 true 表示命令已处理，调用方不应继续启动 TUI。
// 子命令名走一小段分发（标准库 flag 不支持子命令）；以连字符开头的调用一律
// 视为选项，交给对应命令的选项集，因此 -p 与其他选项的顺序不受限制。
func runCommand(
	ctx context.Context,
	args []string,
	stdout io.Writer,
	stderr io.Writer,
) (handled bool, err error) {
	if len(args) == 0 {
		return false, nil
	}

	if !strings.HasPrefix(args[0], "-") {
		switch args[0] {
		case "help":
			printUsage(stdout)
			return true, nil
		case "version":
			fmt.Fprintf(stdout, "egent %s\n", version)
			return true, nil
		case "config":
			return true, runConfigCommand(args[1:], stdout)
		default:
			return true, fmt.Errorf("%w: unknown command %q; run egent --help", errUsage, args[0])
		}
	}

	switch args[0] {
	case "-h", "--help":
		printUsage(stdout)
		return true, nil
	case "-v", "--version":
		fmt.Fprintf(stdout, "egent %s\n", version)
		return true, nil
	default:
		// 其余选项都属于一次性命令，包括 --print=<提示词> 这种等号写法。
		return true, runPrint(ctx, args, stdout, stderr)
	}
}

// printOptions 保存 -p/--print 一次性命令解析出的参数。
type printOptions struct {
	// print 表示进入一次性执行模式，提示词由位置参数给出。
	print bool
	// prompt 是本轮提示词；为空或为 - 表示从标准输入读取。
	prompt string
	// workingDirectory 是工具使用的工作目录，非空时覆盖 EGENT_WORKDIR。
	workingDirectory string
	// sessionID 是要继续的既有会话。
	sessionID string
	// verbose 表示把工具调用和推理摘要写到标准错误。
	verbose bool
}

// parsePrintArgs 用标准库 flag 解析一次性命令的参数。
//
// -p/--print 是布尔开关，提示词作为位置参数跟在选项之后：这样 -v、--session
// 这类选项不会因为紧跟在 -p 后面而被当成提示词取值。长短选项共享同一个变量，
// Go 的 flag 允许 -print 与 --print 两种写法。错误信息由调用方统一转成用法
// 错误，所以这里关掉 flag 自己的输出。
func parsePrintArgs(args []string) (printOptions, error) {
	var options printOptions
	set := flag.NewFlagSet("egent -p", flag.ContinueOnError)
	set.SetOutput(io.Discard)
	set.BoolVar(&options.print, "p", false, "进入一次性执行模式")
	set.BoolVar(&options.print, "print", false, "进入一次性执行模式")
	set.StringVar(&options.workingDirectory, "cwd", "", "工具使用的工作目录")
	set.StringVar(&options.sessionID, "session", "", "继续一个既有会话")
	set.BoolVar(&options.verbose, "v", false, "把工具调用和推理摘要写到标准错误")
	set.BoolVar(&options.verbose, "verbose", false, "把工具调用和推理摘要写到标准错误")

	if err := set.Parse(args); err != nil {
		return printOptions{}, err
	}
	// flag 在第一个位置参数处停止解析，因此选项必须写在提示词之前；
	// 多出来的位置参数基本就是把选项写到了提示词后面。
	rest := set.Args()
	if len(rest) > 1 {
		return printOptions{}, fmt.Errorf(
			"unexpected argument %q; put options before the prompt",
			rest[1],
		)
	}
	if len(rest) == 1 {
		options.prompt = rest[0]
	}
	return options, nil
}

// runPrint 执行一次无头轮次：提示词进标准输入或 -p，正文写标准输出。
func runPrint(
	ctx context.Context,
	args []string,
	stdout io.Writer,
	stderr io.Writer,
) error {
	options, err := parsePrintArgs(args)
	if err != nil {
		// flag 把 -h/--help 当成独立于错误的结果：打印一次性命令的帮助后正常退出。
		if errors.Is(err, flag.ErrHelp) {
			printPrintUsage(stdout)
			return nil
		}
		return fmt.Errorf("%w: %v", errUsage, err)
	}
	if !options.print {
		return fmt.Errorf("%w: one-shot mode needs -p; run egent --help", errUsage)
	}

	prompt := options.prompt
	if prompt == "" || prompt == "-" {
		prompt, err = readPromptFromStdin()
		if err != nil {
			return err
		}
	}
	if strings.TrimSpace(prompt) == "" {
		return fmt.Errorf("%w: empty prompt; give it as an argument or pipe it on stdin", errUsage)
	}

	if directory := strings.TrimSpace(options.workingDirectory); directory != "" {
		absolute, err := filepath.Abs(directory)
		if err != nil {
			return fmt.Errorf("resolve working directory: %w", err)
		}
		// 工作目录只保留 EGENT_WORKDIR 一个来源，避免配置里出现第二条解析路径。
		if err := os.Setenv("EGENT_WORKDIR", absolute); err != nil {
			return fmt.Errorf("set working directory: %w", err)
		}
	}

	err = headless.Run(ctx, headless.Options{
		Prompt:    prompt,
		SessionID: options.sessionID,
		Verbose:   options.verbose,
		Stdout:    stdout,
		Stderr:    stderr,
		Version:   version,
	})
	if err != nil {
		return err
	}
	// headless.Run 把取消当作正常结束；一次性命令要把它映射成非零退出码。
	if ctxErr := ctx.Err(); ctxErr != nil {
		return ctxErr
	}
	return nil
}

// readPromptFromStdin 读取管道输入作为本轮提示词。
//
// 标准输入是终端时直接报用法错误，避免启动后卡在等输入上。
func readPromptFromStdin() (string, error) {
	info, err := os.Stdin.Stat()
	if err != nil {
		return "", fmt.Errorf("stat stdin: %w", err)
	}
	if info.Mode()&os.ModeCharDevice != 0 {
		return "", fmt.Errorf(
			"%w: missing prompt; give it as an argument or use -p - to read stdin",
			errUsage,
		)
	}
	return readPrompt(os.Stdin)
}

// readPrompt 读取提示词正文。
func readPrompt(reader io.Reader) (string, error) {
	data, err := io.ReadAll(reader)
	if err != nil {
		return "", fmt.Errorf("read prompt from stdin: %w", err)
	}
	return string(data), nil
}

// runConfigCommand 处理 config 子命令。
//
// 子命令名由调用方分发，选项统一交给标准库 flag 解析。
func runConfigCommand(args []string, stdout io.Writer) error {
	if len(args) == 0 || args[0] != "init" {
		return fmt.Errorf("%w: usage: egent config init [--force]", errUsage)
	}

	force := false
	set := flag.NewFlagSet("egent config init", flag.ContinueOnError)
	set.SetOutput(io.Discard)
	set.BoolVar(&force, "f", false, "覆盖已存在的配置文件")
	set.BoolVar(&force, "force", false, "覆盖已存在的配置文件")

	switch err := set.Parse(args[1:]); {
	case errors.Is(err, flag.ErrHelp):
		fmt.Fprintln(stdout, "usage: egent config init [--force]")
		return nil
	case err != nil:
		return fmt.Errorf("%w: %v", errUsage, err)
	}
	if rest := set.Args(); len(rest) > 0 {
		return fmt.Errorf("%w: unexpected argument %q", errUsage, rest[0])
	}

	path, err := config.InitFile(force)
	if err != nil {
		return err
	}
	fmt.Fprintf(stdout, "wrote config template to %s\n", path)
	fmt.Fprintln(stdout, "fill in llm.api_key, then run egent")
	return nil
}

// printOptionsUsage 是一次性命令的选项说明，顶层帮助和 -p --help 共用。
const printOptionsUsage = `Options:
  -p, --print            run a single turn; the prompt follows as an argument
  --cwd <dir>            working directory for tools (shorthand for EGENT_WORKDIR)
  --session <id>         continue an existing session
  -v, --verbose          print tool calls and reasoning to stderr

  Options go before the prompt: egent -p -v "<prompt>". Use -p - to read the
  prompt from stdin, and -- to pass one that starts with a dash:
  egent -p -- "-text". stdout carries the assistant text, stderr carries process
  output and a final "session <id> turn <n> <status>" line. Exit codes:
  0 completed, 1 failed, 2 usage error, 130 interrupted.
`

// printUsage 输出命令帮助信息。
func printUsage(stdout io.Writer) {
	fmt.Fprint(stdout, `egent - terminal coding agent

Usage:
  egent                        start the terminal UI
  egent -p [opts] "<prompt>"   run a single turn without the UI
  egent config init            write the default config template
  egent --version              print the version
  egent --help                 show this help

`)
	fmt.Fprint(stdout, printOptionsUsage)
	fmt.Fprint(stdout, `
Configuration:
  config file: ~/.egent/config.json (created on first user-mode run)
  dev mode:    ./.env containing EGENT_* is used as-is, without the config file
  priority:    environment variables > ./.env > config.json
  model:       optional; picked from EGENT_LLM_MODEL, the local selection, then the provider model list
`)
}

// printPrintUsage 输出一次性命令自己的帮助。
func printPrintUsage(stdout io.Writer) {
	fmt.Fprint(stdout, "Usage: egent -p [options] \"<prompt>\"\n\n")
	fmt.Fprint(stdout, printOptionsUsage)
}
