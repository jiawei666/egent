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

type SessionStore struct {
	db       *gorm.DB
	location *time.Location
}

func NewSessionStore(db *gorm.DB, location *time.Location) *SessionStore {
	return &SessionStore{
		db:       db,
		location: location,
	}
}

type sessionRecord struct {
	ID                 string    `gorm:"column:id;primaryKey;type:text"`
	Title              string    `gorm:"column:title;not null;default:''"`
	InitialInstruction string    `gorm:"column:initial_instruction;not null;default:''"`
	CreatedAt          time.Time `gorm:"column:created_at;not null"`
	UpdatedAt          time.Time `gorm:"column:updated_at;not null"`
}

func (sessionRecord) TableName() string {
	return "sessions"
}

func (s *SessionStore) Create(ctx context.Context, session *domain.Session) error {
	if session == nil {
		return fmt.Errorf("session is nil")
	}

	row := sessionRecord{
		ID:                 session.ID,
		Title:              session.Title,
		InitialInstruction: session.InitialInstruction,
		CreatedAt:          inLocation(session.CreatedAt, s.location),
		UpdatedAt:          inLocation(session.UpdatedAt, s.location),
	}
	if err := s.db.WithContext(ctx).Create(&row).Error; err != nil {
		return fmt.Errorf("create session: %w", err)
	}
	return nil
}

func (s *SessionStore) Get(ctx context.Context, sessionID string) (*domain.Session, error) {
	var row sessionRecord
	if err := s.db.WithContext(ctx).
		Where("id = ?", sessionID).
		First(&row).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, storage.ErrNotFound
		}
		return nil, fmt.Errorf("get session: %w", err)
	}

	return &domain.Session{
		ID:                 row.ID,
		Title:              row.Title,
		InitialInstruction: row.InitialInstruction,
		CreatedAt:          inLocation(row.CreatedAt, s.location),
		UpdatedAt:          inLocation(row.UpdatedAt, s.location),
	}, nil
}
