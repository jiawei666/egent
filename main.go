// Package main 管理进程信号、入口选择与退出码。
package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"github.com/jiawei666/egent/entry/cli"
	"github.com/jiawei666/egent/entry/tui"
	"github.com/jiawei666/egent/kernel"
	apperrors "github.com/jiawei666/egent/pkg/errors"
)

// version 是发布时通过 -ldflags 注入的版本号。
var version = "dev"

// main 建立可取消的进程上下文，选择服务、一次性命令或终端界面。
func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	var err error
	if len(os.Args) > 1 && os.Args[1] == "serve" {
		err = kernel.Start(ctx, version)
	} else if handled, cliErr := cli.Run(ctx, os.Args[1:], version, os.Stdout, os.Stderr); handled {
		exitFor(cliErr)
		return
	} else {
		err = tui.Start(ctx, version)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "egent:", err)
		os.Exit(1)
	}
}

// 一次性命令的退出码供脚本和 CI 判断结果。
const (
	// exitOK 表示一次性命令正常完成。
	exitOK = 0
	// exitFailure 表示轮次失败或其他运行错误。
	exitFailure = 1
	// exitUsage 表示命令行用法错误。
	exitUsage = 2
	// exitInterrupted 表示进程被信号中断。
	exitInterrupted = 130
)

// exitCode 按一次性命令的错误类型选择退出码，用法错误优先于中断。
func exitCode(err error) int {
	switch {
	case err == nil:
		return exitOK
	case errors.Is(err, apperrors.ErrCLIUsage):
		return exitUsage
	case errors.Is(err, context.Canceled):
		return exitInterrupted
	default:
		return exitFailure
	}
}

// exitFor 打印错误并按 exitCode 的结论退出进程。
func exitFor(err error) {
	code := exitCode(err)
	if code == exitOK {
		return
	}
	if code == exitInterrupted {
		fmt.Fprintln(os.Stderr, "egent: interrupted")
	} else {
		fmt.Fprintln(os.Stderr, "egent:", err)
	}
	os.Exit(code)
}
