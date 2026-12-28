package cli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"

	"golang.org/x/term"

	"github.com/jiawei666/egent/config"
	"github.com/jiawei666/egent/entry/bridge"
	"github.com/jiawei666/egent/entry/mobile"
	apperrors "github.com/jiawei666/egent/pkg/errors"
)

// runBridgeControl 在连接前检查参数，避免无效输入刷新邀请或停止网关。
func runBridgeControl(ctx context.Context, args []string, stdout io.Writer) error {
	usage := "egent " + args[0]
	count := 1
	if args[0] == "revoke" {
		usage += " <设备 ID>"
		count++
	}
	if len(args) == 2 && (args[1] == "--help" || args[1] == "-h") {
		fmt.Fprintln(stdout, "用法："+usage+"（操作本机正在运行的手机网关）")
		return nil
	}
	if len(args) != count {
		return fmt.Errorf("%w: usage: %s", apperrors.ErrCLIUsage, usage)
	}
	if err := bridge.Control(ctx, args, stdout); err != nil {
		return err
	}
	switch args[0] {
	case "quit":
		fmt.Fprintln(stdout, "手机网关已退出，内核保持运行。")
	case "revoke":
		fmt.Fprintln(stdout, "已撤销设备配对。")
	}
	return nil
}

// runBridgeCommand 只在交互终端自动展示一次性邀请，避免重定向到日志。
func runBridgeCommand(ctx context.Context, args []string, version string, stdout io.Writer) error {
	set := flag.NewFlagSet("egent bridge", flag.ContinueOnError)
	set.SetOutput(io.Discard)
	port := set.Int("port", 18766, "网关回环端口，0 表示随机端口")
	kernelPort := set.Int("kernel-port", 8765, "运行中的内核回环端口")
	noPair := set.Bool("no-pair", false, "启动时不生成配对码")
	if err := set.Parse(args); errors.Is(err, flag.ErrHelp) {
		fmt.Fprintln(stdout, "用法：egent bridge [-port 18766] [-kernel-port 8765] [-no-pair]")
		fmt.Fprintln(stdout, "保持网关运行。在其他终端使用 egent pair、egent pair-json、egent list、egent revoke <设备 ID>、egent quit。")
		return nil
	} else if err != nil {
		return fmt.Errorf("%w: %v", apperrors.ErrCLIUsage, err)
	}
	if set.NArg() != 0 || *port < 0 || *port > 65535 || *kernelPort < 1 || *kernelPort > 65535 || *port == *kernelPort {
		return fmt.Errorf("%w: invalid bridge arguments; run egent bridge --help", apperrors.ErrCLIUsage)
	}
	file, ok := stdout.(*os.File)
	showCode := !*noPair && ok && term.IsTerminal(int(file.Fd()))
	m, err := config.LoadMobile(version)
	if err != nil {
		return err
	}
	m, err = m.Resolve(*port)
	if err != nil {
		return err
	}
	return bridge.Run(ctx, mobile.Host(m), *port, *kernelPort, os.Stdin, stdout, showCode)
}
