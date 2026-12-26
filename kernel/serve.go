// Package kernel 是内核进程入口：装配应用、基础设施与协议服务，并把内核暴露为
// 本地 Connect 服务。
//
// 只监听回环地址：主机发现、连接凭据、TLS 与授权策略属于部署设计，未完成前不开放
// 远程监听。客户端（TUI、`egent -p`、将来的手机端）通过同一套协议接入。
package kernel

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"time"

	"github.com/jiawei666/egent/config"
)

// Options 描述一次服务运行。
type Options struct {
	// Addr 是监听地址，必须落在回环接口上。
	Addr string
	// Handler 是已经装配好的协议处理器。
	Handler http.Handler
}

// Run 监听并服务请求，直到上下文取消。
func Run(ctx context.Context, options Options) error {
	if options.Handler == nil {
		return errors.New("serve: handler is required")
	}
	addr := options.Addr
	if addr == "" {
		addr = config.DefaultAddr()
	}
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		return fmt.Errorf("serve: parse addr: %w", err)
	}
	if !config.Loopback(host) {
		return fmt.Errorf("serve: %s is not a loopback address", host)
	}

	listener, err := net.Listen("tcp", addr)
	if err != nil {
		return fmt.Errorf("serve: listen: %w", err)
	}
	// 超时与连接上限是服务端的自我保护：没有它们，一个慢客户端就能占满进程。
	server := &http.Server{
		Handler:           options.Handler,
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      0, // 事件流是长连接，写超时由流本身控制
		IdleTimeout:       2 * time.Minute,
		MaxHeaderBytes:    1 << 20,
		BaseContext:       func(net.Listener) context.Context { return ctx },
	}
	slogger := slog.With("addr", listener.Addr().String())
	slogger.Info("egent serve listening")

	done := make(chan error, 1)
	go func() { done <- server.Serve(listener) }()
	select {
	case err := <-done:
		if errors.Is(err, http.ErrServerClosed) {
			return nil
		}
		return fmt.Errorf("serve: %w", err)
	case <-ctx.Done():
		shutdownCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		if err := server.Shutdown(shutdownCtx); err != nil {
			return fmt.Errorf("serve: shutdown: %w", err)
		}
		return nil
	}
}
