package domain

import (
	"context"
	"time"

	"github.com/google/uuid"
)

// IngestedRecordRepository defines persistence operations for IngestedRecord.
type IngestedRecordRepository interface {
	// Create persists a new record and fills in its generated ID. It returns
	// ErrInvalidInput if the store cannot represent the payload.
	Create(ctx context.Context, record *IngestedRecord) error

	// GetByID fetches a single record, or returns ErrNotFound.
	GetByID(ctx context.Context, id uuid.UUID) (*IngestedRecord, error)

	// List returns records matching the filter, newest first.
	List(ctx context.Context, filter ListFilter) ([]*IngestedRecord, error)

	// ListDue returns records waiting for the judge, oldest first: every PENDING
	// record, and PENDING_RETRY records last updated before retryBefore.
	ListDue(ctx context.Context, retryBefore time.Time, limit int) ([]*IngestedRecord, error)

	// SaveJudgment stores the judge's verdict on a record.
	SaveJudgment(ctx context.Context, id uuid.UUID, result JudgeResult) error

	// SaveJudgeFailure stores why a record has no verdict yet, its new status and
	// the number of failed attempts so far.
	SaveJudgeFailure(ctx context.Context, id uuid.UUID, status AIStatus, attempts int, reason string) error
}

// HumanFeedbackRepository defines persistence operations for HumanFeedback.
type HumanFeedbackRepository interface {
	// Create persists a new human-feedback entry.
	Create(ctx context.Context, feedback *HumanFeedback) error

	// LatestBySystem returns the most recent n feedback entries for a given system.
	// These are used as few-shot examples in the prompt.
	LatestBySystem(ctx context.Context, systemID SystemID, n int) ([]*HumanFeedback, error)
}

// AIJudge classifies a payload. The rest of the application knows the model
// only through this interface.
type AIJudge interface {
	// Judge evaluates a raw JSON payload from the given system, optionally
	// guided by earlier human corrections. It returns ErrJudgeUnavailable when
	// the model service itself is the problem; any other error is about this record.
	Judge(ctx context.Context, systemID SystemID, rawData []byte, fewShots []*HumanFeedback) (*JudgeResult, error)
}

// ListFilter contains optional predicates for listing ingested records.
type ListFilter struct {
	SystemID *SystemID
	Status   *AIStatus
	Limit    int
	Offset   int
}
