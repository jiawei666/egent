package repository

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jiawei666/egent/domain"
	"github.com/jiawei666/egent/storage"
	"gorm.io/gorm"
)

type AssetStore struct {
	db       *gorm.DB
	location *time.Location
}

func NewAssetStore(db *gorm.DB, location *time.Location) *AssetStore {
	return &AssetStore{
		db:       db,
		location: location,
	}
}

type assetRecord struct {
	ID         string    `gorm:"column:id;primaryKey;type:text"`
	Kind       string    `gorm:"column:kind;not null"`
	MediaType  string    `gorm:"column:media_type;not null;default:''"`
	FileName   string    `gorm:"column:file_name;not null;default:''"`
	StorageKey string    `gorm:"column:storage_key;not null"`
	SizeBytes  int64     `gorm:"column:size_bytes;not null;default:0"`
	SHA256     string    `gorm:"column:sha256;not null;default:''"`
	CreatedAt  time.Time `gorm:"column:created_at;not null"`
}

func (assetRecord) TableName() string {
	return "assets"
}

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

func (s *AssetStore) Get(ctx context.Context, assetID string) (*domain.Asset, error) {
	var row assetRecord
	if err := s.db.WithContext(ctx).
		Where("id = ?", assetID).
		First(&row).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, storage.ErrNotFound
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
