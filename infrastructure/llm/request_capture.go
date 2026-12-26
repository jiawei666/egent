package llm

import (
	"encoding/json"
	"io"
	"net/http"

	"github.com/jiawei666/egent/application/model"
)

// requestCapture 只属于一次 SDK 调用，流式与非流式请求共用同一套采集逻辑。
type requestCapture struct {
	// enabled 由当前模型调用的观测中间件决定。
	enabled bool
	// body 只保存 SDK 序列化后的正文，不包含地址或认证头。
	body json.RawMessage
}

// record 从 SDK 提供的独立副本读取，无法复制时仍原样发送请求。
func (c *requestCapture) record(req *http.Request, next func(*http.Request) (*http.Response, error)) (*http.Response, error) {
	if c.enabled && req.GetBody != nil {
		if copyBody, err := req.GetBody(); err == nil && copyBody != nil {
			body, err := io.ReadAll(copyBody)
			copyBody.Close()
			if err == nil {
				c.body = body
			}
		}
	}
	return next(req)
}

// attach 在返回时统一附上正文，包括 HTTP 失败、增量回调失败及流式断开。
func (c *requestCapture) attach(out *model.LLMResponse) {
	out.RawRequest = c.body
}
