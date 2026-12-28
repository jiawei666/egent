// Package cli 是 egent 的命令行入口：子命令分发、一次性命令的选项解析、
// config 子命令，以及帮助与版本输出。
//
// 一次性命令交给 runHeadless，进程退出码由 main 根据返回的错误决定。
package cli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/jiawei666/egent/config"
	"github.com/jiawei666/egent/entry/mobile"
	apperrors "github.com/jiawei666/egent/pkg/errors"
)

// Run 处理版本、帮助、一次性轮次和配置初始化等命令。
//
// 返回的 handled 为 true 表示命令已处理，调用方不应继续启动 TUI。
// version 由入口注入，避免本包依赖构建期的 -ldflags 变量。
// 子命令名走一小段分发（标准库 flag 不支持子命令）；以连字符开头的调用一律
// 视为选项，交给对应命令的选项集，因此 -p 与其他选项的顺序不受限制。
func Run(
	ctx context.Context,
	args []string,
	version string,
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
		case "mobile":
			return true, runMobile(ctx, args[1:], version, stdout)
		case "bridge":
			return true, runBridgeCommand(ctx, args[1:], stdout)
		case "pair", "pair-json", "list", "revoke", "quit":
			if args[0] == "quit" && len(args) == 1 && runtime.GOOS == "darwin" {
				if enabled, err := mobile.Enabled(ctx); err == nil && enabled {
					return true, runMobile(ctx, []string{"disable"}, version, stdout)
				}
			}
			return true, runBridgeControl(ctx, args, stdout)
		case "shutdown":
			return true, runShutdownCommand(ctx, version, stdout)
		default:
			return true, fmt.Errorf("%w: unknown command %q; run egent --help", apperrors.ErrCLIUsage, args[0])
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
		return true, runPrint(ctx, args, version, stdout, stderr)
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
	version string,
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
		return fmt.Errorf("%w: %v", apperrors.ErrCLIUsage, err)
	}
	if !options.print {
		return fmt.Errorf("%w: one-shot mode needs -p; run egent --help", apperrors.ErrCLIUsage)
	}

	prompt := options.prompt
	if prompt == "" || prompt == "-" {
		prompt, err = readPromptFromStdin()
		if err != nil {
			return err
		}
	}
	if strings.TrimSpace(prompt) == "" {
		return fmt.Errorf("%w: empty prompt; give it as an argument or pipe it on stdin", apperrors.ErrCLIUsage)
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

	err = runHeadless(ctx, runOptions{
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
	// runHeadless 把取消当作正常结束；一次性命令要把它映射成非零退出码。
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
			apperrors.ErrCLIUsage,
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
		return fmt.Errorf("%w: usage: egent config init [--force]", apperrors.ErrCLIUsage)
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
		return fmt.Errorf("%w: %v", apperrors.ErrCLIUsage, err)
	}
	if rest := set.Args(); len(rest) > 0 {
		return fmt.Errorf("%w: unexpected argument %q", apperrors.ErrCLIUsage, rest[0])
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
  egent serve                  run the local Connect service (loopback only)
  egent mobile enable          enable mobile access at login (macOS)
  egent mobile disable         stop managed mobile access and remove auto-start
  egent mobile status          check connectivity and list paired devices
  egent mobile pair [--json]   show a one-time pairing invitation
  egent mobile revoke <id>     revoke a mobile device
  egent shutdown               stop the running kernel process
  egent config init            write the default config template
  egent --version              print the version
  egent --help                 show this help

`)
	fmt.Fprint(stdout, printOptionsUsage)
	fmt.Fprint(stdout, `
Configuration:
  config file: ~/.egent/config.json (created on first user-mode run)
  dev mode:    dev builds (go run / go build) read ./.env containing EGENT_* as-is;
               release builds only use the config file
  priority:    environment variables > ./.env > config.json
  model:       optional; picked from EGENT_LLM_MODEL, the local selection, then the provider model list
`)
}

// printPrintUsage 输出一次性命令自己的帮助。
func printPrintUsage(stdout io.Writer) {
	fmt.Fprint(stdout, "Usage: egent -p [options] \"<prompt>\"\n\n")
	fmt.Fprint(stdout, printOptionsUsage)
}
