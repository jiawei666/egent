package domain

import "time"

type AssetKind string

const (
	AssetKindImage AssetKind = "image"
	AssetKindFile  AssetKind = "file"
)

type Asset struct {
	ID         string
	Kind       AssetKind
	MediaType  string
	FileName   string
	StorageKey string
	SizeBytes  int64
	SHA256     string
	CreatedAt  time.Time
}
