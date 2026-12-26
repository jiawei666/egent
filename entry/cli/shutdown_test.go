package cli

import (
	"bytes"
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	goproto "google.golang.org/protobuf/proto"

	"github.com/jiawei666/egent/proto"
	egentv2 "github.com/jiawei666/egent/proto/egent/v2"
)

// fakeKernel 用 Connect 的 JSON 编码应答 GetInfo 与 Shutdown，记录收到的关机请求。
type fakeKernel struct {
	// mu 保护 stopped。
	mu sync.Mutex
	// stopped 是收到的关机请求里的内核实例标识。
	stopped []string
}

func (f *fakeKernel) handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/egent.v2.SystemService/GetInfo", func(w http.ResponseWriter, _ *http.Request) {
		writeProto(w, &egentv2.GetInfoResponse{
			ProtocolVersion:  proto.ProtocolVersion,
			KernelInstanceId: "instance-1",
			BuildId:          "another-build",
			Pid:              42,
		})
	})
	mux.HandleFunc("/egent.v2.SystemService/Shutdown", func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		var request egentv2.ShutdownRequest
		if err := goproto.Unmarshal(body, &request); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		f.mu.Lock()
		f.stopped = append(f.stopped, request.GetKernelInstanceId())
		f.mu.Unlock()
		writeProto(w, &egentv2.ShutdownResponse{})
	})
	return mux
}

// writeProto 按 Connect 的 proto 编码写一条一元应答。
func writeProto(w http.ResponseWriter, message goproto.Message) {
	body, err := goproto.Marshal(message)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/proto")
	_, _ = w.Write(body)
}

// TestShutdown按实例标识停内核 挡住「停内核命令自己先启动或替换内核」的退化：
// 有内核时按实例标识停掉（哪怕它来自另一个构建），没有内核时直接报告、不启动一个。
func TestShutdown按实例标识停内核(t *testing.T) {
	t.Run("结束运行中的内核", func(t *testing.T) {
		shutdownStopsRunningKernel(t)
	})
	t.Run("内核未运行时不启动", func(t *testing.T) {
		shutdownReportsMissingKernel(t)
	})
}

func shutdownStopsRunningKernel(t *testing.T) {
	t.Helper()
	kernel := &fakeKernel{}
	service := httptest.NewServer(kernel.handler())
	defer service.Close()
	t.Setenv("EGENT_SERVE_ADDR", service.Listener.Addr().String())

	var stdout, stderr bytes.Buffer
	handled, err := Run(context.Background(), []string{"shutdown"}, "test", &stdout, &stderr)
	if err != nil {
		t.Fatal(err)
	}
	if !handled {
		t.Fatal("shutdown 应当作为子命令被处理，不进入 TUI")
	}
	if got := strings.TrimSpace(stdout.String()); got != "kernel stopped" {
		t.Errorf("输出 = %q，期望报告内核已停止", got)
	}
	if len(kernel.stopped) != 1 || kernel.stopped[0] != "instance-1" {
		t.Errorf("关机请求 = %v，期望按实例标识停掉内核", kernel.stopped)
	}
}

func shutdownReportsMissingKernel(t *testing.T) {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := listener.Addr().String()
	if err := listener.Close(); err != nil {
		t.Fatal(err)
	}
	t.Setenv("EGENT_SERVE_ADDR", addr)

	var stdout, stderr bytes.Buffer
	handled, err := Run(context.Background(), []string{"shutdown"}, "test", &stdout, &stderr)
	if err != nil {
		t.Fatal(err)
	}
	if !handled {
		t.Fatal("shutdown 应当作为子命令被处理")
	}
	if got := strings.TrimSpace(stdout.String()); got != "no kernel is running" {
		t.Errorf("输出 = %q，期望报告内核未运行", got)
	}
}
