// Package repository 提供领域实体到 SQLite 表的持久化实现。
package repository

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jiawei666/egent/domain"
	apperrors "github.com/jiawei666/egent/pkg/errors"
	"gorm.io/gorm"
)

// AssetStore 负责附件元数据表的读写。
type AssetStore struct {
	// db 是底层 GORM 数据库句柄。
	db *gorm.DB
	// location 是写入和读取时间时使用的时区。
	location *time.Location
}

// NewAssetStore 创建附件仓储。
func NewAssetStore(db *gorm.DB, location *time.Location) *AssetStore {
	return &AssetStore{
		db:       db,
		location: location,
	}
}

// assetRecord 是 assets 表的行映射。
type assetRecord struct {
	// ID 是附件主键。
	ID string `gorm:"column:id;primaryKey;type:text"`
	// Kind 是附件类型。
	Kind string `gorm:"column:kind;not null"`
	// MediaType 是附件 MIME 类型。
	MediaType string `gorm:"column:media_type;not null;default:''"`
	// FileName 是原始文件名。
	FileName string `gorm:"column:file_name;not null;default:''"`
	// StorageKey 是内容存储键。
	StorageKey string `gorm:"column:storage_key;not null"`
	// SizeBytes 是内容字节数。
	SizeBytes int64 `gorm:"column:size_bytes;not null;default:0"`
	// SHA256 是内容摘要。
	SHA256 string `gorm:"column:sha256;not null;default:''"`
	// CreatedAt 是附件创建时间。
	CreatedAt time.Time `gorm:"column:created_at;not null"`
}

// TableName 返回附件记录对应的数据库表名。
func (assetRecord) TableName() string {
	return "assets"
}

// Save 保存一个附件元数据记录。
func (s *AssetStore) Save(ctx context.Context, asset *domain.Asset) error {
	if asset == nil {
		return fmt.Errorf("asset is nil")
	}

	row := assetRecord{
		ID:         asset.ID,
		Kind:       string(asset.Kind),
		MediaType:  asset.MediaType,
		FileName:   asset.FileName,
		StorageKey: asset.StorageKey,
		SizeBytes:  asset.SizeBytes,
		SHA256:     asset.SHA256,
		CreatedAt:  inLocation(asset.CreatedAt, s.location),
	}
	if err := s.db.WithContext(ctx).Create(&row).Error; err != nil {
		return fmt.Errorf("save asset: %w", err)
	}
	return nil
}

// Get 按标识读取附件元数据；不存在时返回统一的未找到错误。
func (s *AssetStore) Get(ctx context.Context, assetID string) (*domain.Asset, error) {
	var row assetRecord
	if err := s.db.WithContext(ctx).
		Where("id = ?", assetID).
		First(&row).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, apperrors.ErrStorageNotFound
		}
		return nil, fmt.Errorf("get asset: %w", err)
	}

	return &domain.Asset{
		ID:         row.ID,
		Kind:       domain.AssetKind(row.Kind),
		MediaType:  row.MediaType,
		FileName:   row.FileName,
		StorageKey: row.StorageKey,
		SizeBytes:  row.SizeBytes,
		SHA256:     row.SHA256,
		CreatedAt:  inLocation(row.CreatedAt, s.location),
	}, nil
}
