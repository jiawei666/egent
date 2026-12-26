package server

import (
	"encoding/base64"
	"errors"
	"strings"
	"time"
)

// pageOrder 表示列表的排序方向，决定续页比较的方向。
type pageOrder int

const (
	// pageDescending 表示按时间倒序（会话列表）。
	pageDescending pageOrder = iota
	// pageAscending 表示按时间升序（子会话列表）。
	pageAscending
)

// errPageToken 表示续页令牌无法解析。
var errPageToken = errors.New("egent: invalid page token")

// pageCursor 是会话列表的续页位置：最近更新时间与 ID。
//
// 令牌对客户端不透明：编码方式与含义都属于服务端实现，变化不需要改协议。
type pageCursor struct {
	// UpdatedAt 是上一页最后一条的更新时间；子会话列表用创建时间。
	UpdatedAt time.Time
	// ID 是上一页最后一条的标识，用于同一时间戳内的稳定排序。
	ID string
}

// encodePageToken 把游标编码成不透明令牌。
func encodePageToken(cursor pageCursor) string {
	if cursor.ID == "" {
		return ""
	}
	raw := cursor.UpdatedAt.UTC().Format(time.RFC3339Nano) + "|" + cursor.ID
	return base64.RawURLEncoding.EncodeToString([]byte(raw))
}

// decodePageToken 解析续页令牌。
func decodePageToken(token string) (pageCursor, error) {
	if token == "" {
		return pageCursor{}, nil
	}
	decoded, err := base64.RawURLEncoding.DecodeString(token)
	if err != nil {
		return pageCursor{}, errPageToken
	}
	parts := strings.SplitN(string(decoded), "|", 2)
	if len(parts) != 2 || parts[1] == "" {
		return pageCursor{}, errPageToken
	}
	updatedAt, err := time.Parse(time.RFC3339Nano, parts[0])
	if err != nil {
		return pageCursor{}, errPageToken
	}
	return pageCursor{UpdatedAt: updatedAt, ID: parts[1]}, nil
}

// After 报告游标是否排在 other 之后。
//
// 先比时间再比标识：同一时间戳内按 ID 字典序推进，保证翻页不重不漏。
func (c pageCursor) After(other pageCursor) bool {
	if c.UpdatedAt.After(other.UpdatedAt) {
		return true
	}
	if c.UpdatedAt.Before(other.UpdatedAt) {
		return false
	}
	return c.ID > other.ID
}
