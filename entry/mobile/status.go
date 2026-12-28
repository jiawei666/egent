package mobile

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/jiawei666/egent/config"
	"github.com/jiawei666/egent/entry/bridge"
	"github.com/jiawei666/egent/entry/client"
)

// Status 分别报告系统注册、内核、网关控制端点和公网入口，不生成邀请。
func Status(ctx context.Context, out io.Writer) error {
	enabled, managerErr := Enabled(ctx)
	if managerErr != nil {
		fmt.Fprintln(out, "自动启动状态不可用：", managerErr)
	} else if enabled {
		fmt.Fprintln(out, "手机访问：已启用")
	} else {
		fmt.Fprintln(out, "手机访问：未启用自动启动")
	}
	kernelErr := client.KernelReady(ctx, kernelPort)
	if kernelErr != nil {
		fmt.Fprintln(out, "内核：", kernelErr)
	} else {
		fmt.Fprintln(out, "内核：正常")
	}
	// 读取运行中网关的地址，避免配置文件更改后误探测另一台主机。
	host, devices, gatewayErr := bridge.Inspect(ctx)
	if gatewayErr != nil {
		if enabled {
			fmt.Fprintln(out, "网关：", gatewayErr)
			return gatewayErr
		}
		fmt.Fprintln(out, "网关：未连接")
		return managerErr
	}
	fmt.Fprintf(out, "网关：正常\n已配对设备（%d）：\n%s", strings.Count(devices, "\n"), devices)
	if host.Endpoint == "" {
		// 旧版网关的控制响应不含主机信息。
		host.Endpoint = config.LegacyMobileEndpoint
	}
	if host.Name != "" {
		fmt.Fprintf(out, "主机：%s\n", host.Name)
	}
	err := checkEndpoint(ctx, host.Endpoint)
	if err != nil {
		fmt.Fprintln(out, "隧道：", err)
	} else {
		fmt.Fprintln(out, "隧道：公网可达", host.Endpoint)
	}
	if err != nil || kernelErr != nil {
		return fmt.Errorf("手机访问尚未就绪")
	}
	return managerErr
}

// 未签名的只读请求应被网关拒绝，重定向、登录页和 Cloudflare 错误页均不能算成功。
func checkEndpoint(ctx context.Context, endpoint string) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint+"/egent.v2.SystemService/GetInfo", strings.NewReader("{}"))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	c := http.Client{Timeout: 5 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := c.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 64))
	if err != nil {
		return err
	}
	if resp.StatusCode != http.StatusUnauthorized || strings.TrimSpace(string(body)) != "Unauthorized" {
		return fmt.Errorf("公网入口响应异常 HTTP %d", resp.StatusCode)
	}
	return nil
}
