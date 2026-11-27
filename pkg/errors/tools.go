package apperrors

import "errors"

// ErrToolsBinaryFile 表示文件被探测为二进制文件，不能按文本处理。
var ErrToolsBinaryFile = errors.New("tools: binary file")
