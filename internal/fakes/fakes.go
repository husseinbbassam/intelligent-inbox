// Package fakes holds in-memory implementations of the domain interfaces for tests.
package fakes

import (
	"context"
	"slices"
	"time"

	"github.com/google/uuid"

	"github.com/husseinbbassam/intelligent-inbox/internal/domain"
)

// Records is an in-memory domain.IngestedRecordRepository. If Err is set, every
// method returns it.
type Records struct {
	Items []*domain.IngestedRecord
	Now   func() time.Time
	Err   error
}

func (r *Records) now() time.Time {
	if r.Now != nil {
		return r.Now()
	}
	return time.Now()
}

func (r *Records) Create(_ context.Context, rec *domain.IngestedRecord) error {
	if r.Err != nil {
		return r.Err
	}
	rec.ID = uuid.New()
	rec.CreatedAt, rec.UpdatedAt = r.now(), r.now()
	r.Items = append(r.Items, rec)
	return nil
}

func (r *Records) GetByID(_ context.Context, id uuid.UUID) (*domain.IngestedRecord, error) {
	if r.Err != nil {
		return nil, r.Err
	}
	for _, rec := range r.Items {
		if rec.ID == id {
			return rec, nil
		}
	}
	return nil, domain.ErrNotFound
}

func (r *Records) List(_ context.Context, f domain.ListFilter) ([]*domain.IngestedRecord, error) {
	if r.Err != nil {
		return nil, r.Err
	}
	out := []*domain.IngestedRecord{}
	for _, rec := range slices.Backward(r.Items) {
		if (f.SystemID == nil || rec.SystemID == *f.SystemID) && (f.Status == nil || rec.AIStatus == *f.Status) {
			out = append(out, rec)
		}
	}
	out = out[min(f.Offset, len(out)):]
	return out[:min(f.Limit, len(out))], nil
}

func (r *Records) ListDue(_ context.Context, retryBefore time.Time, limit int) ([]*domain.IngestedRecord, error) {
	if r.Err != nil {
		return nil, r.Err
	}
	var out []*domain.IngestedRecord
	for _, rec := range r.Items {
		due := rec.AIStatus == domain.AIStatusPending ||
			rec.AIStatus == domain.AIStatusPendingRetry && rec.UpdatedAt.Before(retryBefore)
		if due && len(out) < limit {
			out = append(out, rec)
		}
	}
	return out, nil
}

func (r *Records) SaveJudgment(ctx context.Context, id uuid.UUID, result domain.JudgeResult) error {
	rec, err := r.GetByID(ctx, id)
	if err != nil {
		return err
	}
	rec.AIScore, rec.AIStatus, rec.AIReasoning, rec.UpdatedAt = &result.Score, result.Status, result.Reasoning, r.now()
	return nil
}

func (r *Records) SaveJudgeFailure(ctx context.Context, id uuid.UUID, status domain.AIStatus, attempts int, reason string) error {
	rec, err := r.GetByID(ctx, id)
	if err != nil {
		return err
	}
	rec.AIStatus, rec.AIAttempts, rec.AIReasoning, rec.UpdatedAt = status, attempts, reason, r.now()
	return nil
}

// Feedback is an in-memory domain.HumanFeedbackRepository.
type Feedback struct {
	Items []*domain.HumanFeedback
}

func (f *Feedback) Create(_ context.Context, fb *domain.HumanFeedback) error {
	fb.ID = uuid.New()
	f.Items = append(f.Items, fb)
	return nil
}

func (f *Feedback) LatestBySystem(_ context.Context, systemID domain.SystemID, n int) ([]*domain.HumanFeedback, error) {
	var out []*domain.HumanFeedback
	for _, fb := range slices.Backward(f.Items) {
		if fb.SystemID == systemID && len(out) < n {
			out = append(out, fb)
		}
	}
	return out, nil
}
