package bridge

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"syscall"
	"time"
)

// 控制命令只走用户私有目录内的本机套接字，不进入隧道或手机 HTTP 路由。
const controlSocket = "control.sock"

type controlReply struct {
	Host   Host
	Output string
	Error  string
}

func bridgeDir() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Abs(filepath.Join(home, ".egent", "bridge"))
}

// Windows 的本地套接字在计划任务被终止后可能留下路径，Winsock 用 10061 表示拒绝连接。
func controlRefused(err error) bool {
	return errors.Is(err, syscall.ECONNREFUSED) || runtime.GOOS == "windows" && errors.Is(err, syscall.Errno(10061))
}

func listenControl(dir string) (net.Listener, error) {
	info, err := os.Lstat(dir)
	if err != nil {
		return nil, err
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("网关控制目录无效：%s", dir)
	}
	if runtime.GOOS != "windows" && info.Mode().Perm()&0077 != 0 {
		if err := os.Chmod(dir, 0700); err != nil {
			return nil, err
		}
	}
	path := filepath.Join(dir, controlSocket)
	// 异常退出可能留下套接字。只有确认旧端点拒绝连接才清理，保留普通文件和运行中的实例。
	if old, err := os.Lstat(path); err == nil && old.Mode()&os.ModeSocket != 0 {
		probe, err := net.DialTimeout("unix", path, time.Second)
		if err == nil {
			probe.Close()
			return nil, errors.New("手机网关已运行，请执行 egent pair")
		}
		if controlRefused(err) {
			if current, err := os.Lstat(path); err == nil && os.SameFile(old, current) {
				if err := os.Remove(path); err != nil {
					return nil, err
				}
			}
		}
	}
	return net.Listen("unix", path)
}

func (g *gateway) serveControl(listener net.Listener) error {
	for {
		conn, err := listener.Accept()
		if err != nil {
			return err
		}
		quit := g.handleControl(conn)
		conn.Close()
		if quit {
			return nil
		}
	}
}

func (g *gateway) handleControl(conn net.Conn) bool {
	conn.SetDeadline(time.Now().Add(3 * time.Second))
	var args []string
	if err := json.NewDecoder(io.LimitReader(conn, 1024)).Decode(&args); err != nil {
		return false
	}
	quit := len(args) == 1 && args[0] == "quit"
	reply := controlReply{Host: g.host}
	if !quit {
		var out bytes.Buffer
		if err := g.execute(args, &out); err != nil {
			reply.Error = err.Error()
		} else {
			reply.Output = out.String()
		}
	}
	return json.NewEncoder(conn).Encode(reply) == nil && quit
}

// Control 将独立终端发出的命令交给运行中的网关，邀请只回显在请求终端。
func Control(ctx context.Context, args []string, out io.Writer) error {
	var reply controlReply
	if err := requestControl(ctx, args, &reply); err != nil {
		return err
	}
	_, err := io.WriteString(out, reply.Output)
	return err
}

// Inspect 在同一次查询中返回网关实际使用的主机信息和已配对设备，不生成邀请。
func Inspect(ctx context.Context) (Host, string, error) {
	var reply controlReply
	err := requestControl(ctx, []string{"list"}, &reply)
	return reply.Host, reply.Output, err
}

func requestControl(ctx context.Context, args []string, reply *controlReply) error {
	dir, err := bridgeDir()
	if err != nil {
		return err
	}
	dialer := net.Dialer{Timeout: 2 * time.Second}
	conn, err := dialer.DialContext(ctx, "unix", filepath.Join(dir, controlSocket))
	if err != nil {
		if errors.Is(err, os.ErrNotExist) || controlRefused(err) {
			return errors.New("未连接到手机网关，请先执行 egent mobile enable 或手动运行 egent bridge")
		}
		return err
	}
	defer conn.Close()
	conn.SetDeadline(time.Now().Add(5 * time.Second))
	if err := json.NewEncoder(conn).Encode(args); err != nil {
		return err
	}
	if err := json.NewDecoder(io.LimitReader(conn, 1<<20)).Decode(reply); err != nil {
		return err
	}
	if reply.Error != "" {
		return errors.New(reply.Error)
	}
	return nil
}
