// Package buildid 用可执行文件自身标识一次构建。
//
// 内核与客户端来自同一个可执行文件。开发时每次 `go run main.go` 都编译出一个新的
// 临时二进制，而内核会脱离父进程继续驻留：客户端按这个标识区分「自己启动的内核」
// 与「上一次构建留下的内核」，避免改了代码却连到旧内核上。
package buildid

import (
	"fmt"
	"os"
)

// Self 返回当前可执行文件的构建标识。
//
// 取绝对路径、大小与修改时间：同一份二进制重复运行得到同一个标识，重新编译（哪怕
// 输出到同一个路径）得到不同的标识。取不到可执行文件信息时返回空串，此时调用方
// 不做构建一致性判断，避免因为环境限制把正常连接挡在门外。
func Self() string {
	path, err := os.Executable()
	if err != nil || path == "" {
		return ""
	}
	info, err := os.Stat(path)
	if err != nil {
		return ""
	}
	return fmt.Sprintf("%s:%d:%d", path, info.Size(), info.ModTime().UnixNano())
}
