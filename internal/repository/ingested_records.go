package repository

import (
	"context"
	"fmt"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/husseinbbassam/intelligent-inbox/internal/domain"
)

// ingestedRecordRepo is the GORM-backed implementation of domain.IngestedRecordRepository.
type ingestedRecordRepo struct {
	db *gorm.DB
}

// NewIngestedRecordRepository creates a new repository backed by the given *gorm.DB.
func NewIngestedRecordRepository(db *gorm.DB) domain.IngestedRecordRepository {
	return &ingestedRecordRepo{db: db}
}

func (r *ingestedRecordRepo) Create(ctx context.Context, record *domain.IngestedRecord) error {
	if err := r.db.WithContext(ctx).Create(record).Error; err != nil {
		return fmt.Errorf("create ingested record: %w", mapError(err))
	}
	return nil
}

func (r *ingestedRecordRepo) GetByID(ctx context.Context, id uuid.UUID) (*domain.IngestedRecord, error) {
	var record domain.IngestedRecord
	if err := r.db.WithContext(ctx).First(&record, "id = ?", id).Error; err != nil {
		return nil, fmt.Errorf("get ingested record by id: %w", mapError(err))
	}
	return &record, nil
}

func (r *ingestedRecordRepo) List(ctx context.Context, filter domain.ListFilter) ([]*domain.IngestedRecord, error) {
	query := r.db.WithContext(ctx).Model(&domain.IngestedRecord{})

	if filter.SystemID != nil {
		query = query.Where("system_id = ?", *filter.SystemID)
	}
	if filter.Status != nil {
		query = query.Where("ai_status = ?", *filter.Status)
	}

	limit := filter.Limit
	if limit <= 0 {
		limit = 50
	}
	query = query.Limit(limit).Offset(filter.Offset).Order("created_at DESC")

	var records []*domain.IngestedRecord
	if err := query.Find(&records).Error; err != nil {
		return nil, fmt.Errorf("list ingested records: %w", err)
	}
	return records, nil
}

func (r *ingestedRecordRepo) ListDue(ctx context.Context, retryBefore time.Time, limit int) ([]*domain.IngestedRecord, error) {
	var records []*domain.IngestedRecord
	if err := r.db.WithContext(ctx).
		Where("ai_status = ? OR (ai_status = ? AND updated_at < ?)",
			domain.AIStatusPending, domain.AIStatusPendingRetry, retryBefore).
		Order("created_at ASC").
		Limit(limit).
		Find(&records).Error; err != nil {
		return nil, fmt.Errorf("list due records: %w", err)
	}
	return records, nil
}

func (r *ingestedRecordRepo) SaveJudgment(ctx context.Context, id uuid.UUID, result domain.JudgeResult) error {
	return r.update(ctx, id, map[string]any{
		"ai_score":     result.Score,
		"ai_status":    result.Status,
		"ai_reasoning": result.Reasoning,
	})
}

func (r *ingestedRecordRepo) SaveJudgeFailure(ctx context.Context, id uuid.UUID, status domain.AIStatus, attempts int, reason string) error {
	return r.update(ctx, id, map[string]any{
		"ai_status":    status,
		"ai_attempts":  attempts,
		"ai_reasoning": reason,
	})
}

func (r *ingestedRecordRepo) update(ctx context.Context, id uuid.UUID, fields map[string]any) error {
	result := r.db.WithContext(ctx).Model(&domain.IngestedRecord{}).Where("id = ?", id).Updates(fields)
	if result.Error != nil {
		return fmt.Errorf("update record %s: %w", id, result.Error)
	}
	if result.RowsAffected == 0 {
		return fmt.Errorf("update record %s: %w", id, domain.ErrNotFound)
	}
	return nil
}
