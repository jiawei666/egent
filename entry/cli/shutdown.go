package cli

import (
	"context"
	"fmt"
	"io"

	"github.com/jiawei666/egent/config"
	"github.com/jiawei666/egent/entry/client"
)

// runShutdownCommand 结束本机共享内核进程。
//
// 只连接已经在运行的内核：内核没跑时不为了停它而先启动一个，也不校验构建是否一致，
// 因此旧构建残留的内核同样能从这个入口停掉。运行中的轮次会随内核退出被中断。
//
// 内核地址必须和其它入口同一来源，否则开发构建在仓库目录里停的会是正式版内核。
// 这里只载入 .env、不读完整配置：缺模型凭据或 mcp.json 写错时也要能停内核。
func runShutdownCommand(ctx context.Context, version string, stdout io.Writer) error {
	if err := config.LoadDotEnv(version); err != nil {
		return err
	}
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
