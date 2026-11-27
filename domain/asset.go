// Package domain 定义与具体存储和模型提供商无关的核心领域模型。
package domain

import "time"

// AssetKind 标识附件在消息中扮演的媒体类型。
type AssetKind string

const (
	// AssetKindImage 表示图片附件。
	AssetKindImage AssetKind = "image"
	// AssetKindFile 表示普通文件附件。
	AssetKindFile AssetKind = "file"
)

// Asset 描述一个已上传附件的元数据。
//
// 二进制内容由存储层按 StorageKey 保存，消息只持有附件 ID 引用。
type Asset struct {
	// ID 是附件在持久化存储中的唯一标识。
	ID string
	// Kind 表示附件是图片还是普通文件。
	Kind AssetKind
	// MediaType 是 MIME 类型。
	MediaType string
	// FileName 是面向用户的原始文件名。
	FileName string
	// StorageKey 是对象存储中的内容键。
	StorageKey string
	// SizeBytes 是附件内容的字节数。
	SizeBytes int64
	// SHA256 是附件内容的 SHA-256 摘要。
	SHA256 string
	// CreatedAt 是附件元数据创建时间。
	CreatedAt time.Time
}
