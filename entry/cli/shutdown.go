package cli

import (
	"context"
	"fmt"
	"io"

	"github.com/jiawei666/egent/entry/client"
)

// runShutdownCommand 结束本机共享内核进程。
//
// 只连接已经在运行的内核：内核没跑时不为了停它而先启动一个，也不校验构建是否一致，
// 因此旧构建残留的内核同样能从这个入口停掉。运行中的轮次会随内核退出被中断。
func runShutdownCommand(ctx context.Context, stdout io.Writer) error {
	c, err := client.AttachRunningKernel(ctx)
	if err != nil {
		return err
	}
	if c == nil {
		fmt.Fprintln(stdout, "no kernel is running")
		return nil
	}
	defer c.Disconnect()
	if err := c.Shutdown(ctx); err != nil {
		return err
	}
	fmt.Fprintln(stdout, "kernel stopped")
	return nil
}
