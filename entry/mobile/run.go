// Package mobile 管理手机访问，内核独立驻留，网关和隧道随服务退出。
package mobile

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"sync"
	"time"

	"github.com/jiawei666/egent/config"
	"github.com/jiawei666/egent/entry/bridge"
	"github.com/jiawei666/egent/entry/client"
)

const kernelPort = 8765
const gatewayPort = 18766

// Host 供独立网关和托管入口共用。配对协议只需要主机名称和公开地址。
func Host(m config.Mobile) bridge.Host {
	return bridge.Host{Name: m.Name, Endpoint: m.Endpoint, LegacyQR: m.LegacyQR}
}

// Run 只在本进程成功绑定网关后开放隧道。网关退出时回收隧道，由系统重新拉起服务。
func Run(ctx context.Context, version string) error {
	cfg, err := config.Load(version)
	if err != nil {
		return err
	}
	if config.DefaultAddr() != "127.0.0.1:8765" {
		return fmt.Errorf("手机访问要求内核监听 127.0.0.1:8765")
	}
	m, err := cfg.Mobile.Resolve(gatewayPort)
	if err != nil {
		return err
	}
	if err := client.EnsureRunning(ctx, cfg); err != nil {
		return err
	}
	ready := make(chan struct{})
	done := make(chan error, 1)
	go func() { done <- bridge.RunManaged(ctx, Host(m), gatewayPort, kernelPort, ready) }()
	select {
	case err := <-done:
		return err
	case <-ready:
	}
	workers, cancel := context.WithCancel(ctx)
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		superviseTunnel(workers, m)
	}()
	go func() {
		defer wg.Done()
		monitorKernel(workers, cfg)
	}()
	err = <-done
	cancel()
	wg.Wait()
	return err
}

func monitorKernel(ctx context.Context, cfg config.Config) {
	ticker := time.NewTicker(5 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if err := client.EnsureRunning(ctx, cfg); err != nil && ctx.Err() == nil {
				fmt.Fprintln(os.Stderr, "内核检查失败：", err)
			}
		}
	}
}

func superviseTunnel(ctx context.Context, m config.Mobile) {
	delay := time.Second
	for ctx.Err() == nil {
		start := time.Now()
		err := runTunnel(ctx, m)
		if ctx.Err() != nil {
			return
		}
		if time.Since(start) > time.Minute {
			delay = time.Second
		}
		fmt.Fprintf(os.Stderr, "隧道退出（%v），%s 后重试\n", err, delay)
		select {
		case <-ctx.Done():
			return
		case <-time.After(delay):
		}
		delay = min(delay*2, time.Minute)
	}
}

func runTunnel(ctx context.Context, m config.Mobile) error {
	if err := validateTunnel(ctx, m); err != nil {
		return err
	}
	cmd := exec.CommandContext(ctx, "cloudflared", "tunnel", "--config", m.TunnelConfig, "run")
	cmd.Stderr = os.Stderr
	cmd.Cancel = func() error { return cmd.Process.Signal(os.Interrupt) }
	cmd.WaitDelay = 4 * time.Second
	return waitTunnel(cmd)
}
