package cli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"

	"golang.org/x/term"

	"github.com/jiawei666/egent/entry/bridge"
	apperrors "github.com/jiawei666/egent/pkg/errors"
)

// runBridgeCommand 只在交互终端自动展示一次性邀请，避免重定向到日志。
func runBridgeCommand(ctx context.Context, args []string, stdout io.Writer) error {
	set := flag.NewFlagSet("egent bridge", flag.ContinueOnError)
	set.SetOutput(io.Discard)
	port := set.Int("port", 18766, "网关回环端口，0 表示随机端口")
	kernelPort := set.Int("kernel-port", 8765, "运行中的内核回环端口")
	noPair := set.Bool("no-pair", false, "启动时不生成配对码")
	if err := set.Parse(args); errors.Is(err, flag.ErrHelp) {
		fmt.Fprintln(stdout, "用法：egent bridge [-port 18766] [-kernel-port 8765] [-no-pair]")
		fmt.Fprintln(stdout, "保持网关运行。输入 pair 刷新二维码、pair-json 手动配对、list 列出设备、revoke <设备 ID> 撤销、quit 退出。")
		return nil
	} else if err != nil {
		return fmt.Errorf("%w: %v", apperrors.ErrCLIUsage, err)
	}
	if set.NArg() != 0 || *port < 0 || *port > 65535 || *kernelPort < 1 || *kernelPort > 65535 || *port == *kernelPort {
		return fmt.Errorf("%w: invalid bridge arguments; run egent bridge --help", apperrors.ErrCLIUsage)
	}
	file, ok := stdout.(*os.File)
	showCode := !*noPair && ok && term.IsTerminal(int(file.Fd()))
	return bridge.Run(ctx, *port, *kernelPort, os.Stdin, stdout, showCode)
}
