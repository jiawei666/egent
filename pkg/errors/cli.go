// Package apperrors 定义可跨包识别和匹配的哨兵错误。
package apperrors

import "errors"

// ErrCLIUsage 标记命令行用法错误。
//
// 它是跨包匹配的：`cli.Run` 返回它，`main.go` 用 `errors.Is` 判断后固定用退出码
// 2，所以哨兵必须留在本包，不能定义在 `cli` 里。
var ErrCLIUsage = errors.New("usage error")
