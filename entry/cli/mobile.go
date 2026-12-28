package cli

import (
	"context"
	"fmt"
	"io"
	"net"
	"time"

	"github.com/jiawei666/egent/entry/bridge"
	"github.com/jiawei666/egent/entry/mobile"
	apperrors "github.com/jiawei666/egent/pkg/errors"
)

const mobileUsage = `用法：
  egent mobile enable        开启手机访问并随登录启动（macOS）
  egent mobile disable       停止托管的网关和隧道，保留内核和配对
  egent mobile status        检查访问链路并列出已配对设备
  egent mobile pair [--json] 显示一次性二维码或 JSON 邀请
  egent mobile revoke <id>   撤销设备授权`

func runMobile(ctx context.Context, args []string, version string, out io.Writer) error {
	if len(args) == 0 || len(args) == 1 && (args[0] == "--help" || args[0] == "-h" || args[0] == "help") {
		fmt.Fprintln(out, mobileUsage)
		return nil
	}
	if len(args) == 1 {
		switch args[0] {
		case "enable":
			if enabled, err := mobile.Enabled(ctx); err != nil {
				return err
			} else if !enabled {
				listener, err := net.Listen("tcp4", "127.0.0.1:18766")
				if err != nil {
					return fmt.Errorf("请先停止旧网关，手机访问需要独占 18766：%w", err)
				}
				listener.Close()
				if bridge.Control(ctx, []string{"list"}, io.Discard) == nil {
					return fmt.Errorf("请先停止已有的手机网关")
				}
			}
			if err := mobile.Enable(ctx); err != nil {
				return err
			}
			fmt.Fprintln(out, "已启用手机访问，正在等待网关就绪…")
			wait, cancel := context.WithTimeout(ctx, 25*time.Second)
			defer cancel()
			for bridge.Control(wait, []string{"list"}, io.Discard) != nil {
				select {
				case <-wait.Done():
					return fmt.Errorf("网关未就绪，请检查 ~/Library/Logs/me.yuanjiawei.egent.mobile/stderr.log：%w", wait.Err())
				case <-time.After(250 * time.Millisecond):
				}
			}
			fmt.Fprintln(out, "网关已就绪。使用 egent mobile status 检查公网连接。")
			return nil
		case "disable":
			if err := mobile.Disable(ctx); err != nil {
				return err
			}
			fmt.Fprintln(out, "已停用托管的手机访问，保留共享内核和配对。")
			return nil
		case "status":
			return mobile.Status(ctx, out)
		case "run":
			return mobile.Run(ctx, version)
		case "pair":
			return runBridgeControl(ctx, args, out)
		}
	}
	if len(args) == 2 {
		if args[0] == "pair" && args[1] == "--json" {
			return runBridgeControl(ctx, []string{"pair-json"}, out)
		}
		if args[0] == "revoke" && args[1] != "" {
			return runBridgeControl(ctx, args, out)
		}
	}
	return fmt.Errorf("%w: %s", apperrors.ErrCLIUsage, mobileUsage)
}
