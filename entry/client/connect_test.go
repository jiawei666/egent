package client

import (
	"context"
	"errors"
	"net"
	"net/http/httptest"
	"os"
	"sync"
	"testing"
	"time"

	"connectrpc.com/connect"

	"github.com/jiawei666/egent/config"
	"github.com/jiawei666/egent/pkg/buildid"
	"github.com/jiawei666/egent/proto"
	egentv2 "github.com/jiawei666/egent/proto/egent/v2"
	"github.com/jiawei666/egent/proto/egent/v2/egentv2connect"
)

// fakeKernel 是只回答 GetInfo 与 Shutdown 的内核。
type fakeKernel struct {
	// info 是 GetInfo 的应答。
	info *egentv2.GetInfoResponse
	// mu 保护 stopped。
	mu sync.Mutex
	// stopped 记录收到的关机请求的实例标识。
	stopped []string
	// onStop 在收到关机请求后调用，用于模拟进程退出。
	onStop func()
}

func (f *fakeKernel) GetInfo(
	_ context.Context,
	_ *connect.Request[egentv2.GetInfoRequest],
) (*connect.Response[egentv2.GetInfoResponse], error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return connect.NewResponse(f.info), nil
}

func (f *fakeKernel) Shutdown(
	_ context.Context,
	request *connect.Request[egentv2.ShutdownRequest],
) (*connect.Response[egentv2.ShutdownResponse], error) {
	f.mu.Lock()
	f.stopped = append(f.stopped, request.Msg.GetKernelInstanceId())
	onStop := f.onStop
	f.mu.Unlock()
	if onStop != nil {
		onStop()
	}
	return connect.NewResponse(&egentv2.ShutdownResponse{}), nil
}

func (*fakeKernel) ListModels(
	context.Context,
	*connect.Request[egentv2.ListModelsRequest],
) (*connect.Response[egentv2.ListModelsResponse], error) {
	return nil, connect.NewError(connect.CodeUnimplemented, nil)
}

func (*fakeKernel) SelectModel(
	context.Context,
	*connect.Request[egentv2.SelectModelRequest],
) (*connect.Response[egentv2.SelectModelResponse], error) {
	return nil, connect.NewError(connect.CodeUnimplemented, nil)
}

func (*fakeKernel) ListSkills(
	context.Context,
	*connect.Request[egentv2.ListSkillsRequest],
) (*connect.Response[egentv2.ListSkillsResponse], error) {
	return nil, connect.NewError(connect.CodeUnimplemented, nil)
}

// Test内核连接与构建一致性 用一个用例覆盖内核发现的三条行为：已有内核只连不换、
// 内核未运行时不启动、不同构建的内核先停掉再换新。
func Test内核连接与构建一致性(t *testing.T) {
	oldKernel := func(onStop func()) *fakeKernel {
		return &fakeKernel{
			info: &egentv2.GetInfoResponse{
				ProtocolVersion:  proto.ProtocolVersion,
				KernelInstanceId: "instance-old",
				BuildId:          "another-build",
			},
			onStop: onStop,
		}
	}

	t.Run("只连接不启动也不替换", func(t *testing.T) {
		kernel := oldKernel(nil)
		_, handler := egentv2connect.NewSystemServiceHandler(kernel)
		service := httptest.NewServer(handler)
		defer service.Close()
		t.Setenv("EGENT_SERVE_ADDR", service.Listener.Addr().String())

		c, err := AttachRunningKernel(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		if c == nil {
			t.Fatal("内核在运行时应当返回可用的客户端")
		}
		defer c.Disconnect()
		if err := EnsureRunning(t.Context(), config.Config{}); err != nil {
			t.Fatal(err)
		}
		if len(kernel.stopped) != 0 {
			t.Fatalf("连接不应触发关机：%v", kernel.stopped)
		}
	})

	t.Run("内核未运行时返回空", func(t *testing.T) {
		listener, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		addr := listener.Addr().String()
		if err := listener.Close(); err != nil {
			t.Fatal(err)
		}
		t.Setenv("EGENT_SERVE_ADDR", addr)

		c, err := AttachRunningKernel(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		if c != nil {
			t.Fatalf("内核未运行时不应返回客户端：%v", c)
		}
	})

	t.Run("构建不一致的内核被停掉", func(t *testing.T) {
		var service *httptest.Server
		kernel := oldKernel(func() { go service.Close() })
		_, handler := egentv2connect.NewSystemServiceHandler(kernel)
		service = httptest.NewServer(handler)
		defer service.Close()
		addr := service.Listener.Addr().String()
		t.Setenv("EGENT_SERVE_ADDR", addr)

		c := New(nil, "http://"+addr)
		info, err := probe(context.Background(), c)
		if err != nil {
			t.Fatal(err)
		}
		if info == nil {
			t.Fatal("探测应当拿到内核信息")
		}
		if buildMatches(info) {
			t.Fatal("另一个构建的内核不应算作一致")
		}
		if err := stopKernel(context.Background(), c, addr, info); err != nil {
			t.Fatal(err)
		}
		if len(kernel.stopped) != 1 || kernel.stopped[0] != "instance-old" {
			t.Fatalf("关机请求 = %v，期望按实例标识停掉旧内核", kernel.stopped)
		}
	})

	t.Run("旧内核停止监听但进程仍在清理时不能启动新内核", func(t *testing.T) {
		var service *httptest.Server
		kernel := oldKernel(func() { go service.Close() })
		// 用测试进程模拟停止监听后仍持有目录锁的旧内核。
		kernel.info.Pid = uint32(os.Getpid())
		_, handler := egentv2connect.NewSystemServiceHandler(kernel)
		service = httptest.NewServer(handler)
		defer service.Close()
		ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
		defer cancel()
		err := stopKernel(ctx, New(nil, service.URL), service.Listener.Addr().String(), kernel.info)
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("旧内核进程仍存活，应等待至上下文到期，得到 %v", err)
		}
	})

	t.Run("构建标识判断", func(t *testing.T) {
		self := buildid.Self()
		if self == "" {
			t.Skip("当前环境取不到可执行文件标识")
		}
		// 同一可执行文件重复取值必须一致，否则每次启动都算新构建、内核会被反复替换。
		if again := buildid.Self(); again != self {
			t.Fatalf("同一进程两次取值不同：%q vs %q", self, again)
		}
		if !buildMatches(&egentv2.GetInfoResponse{BuildId: self}) {
			t.Fatal("同一构建的内核应当算作一致")
		}
		// 取不到标识时不做判断，避免挡住正常连接。
		if !buildMatches(&egentv2.GetInfoResponse{}) {
			t.Fatal("任一侧没有标识时不应判为不一致")
		}
	})
}
