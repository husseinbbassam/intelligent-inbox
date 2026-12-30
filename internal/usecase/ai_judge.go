package usecase

import (
	"context"
	"errors"
	"fmt"
	"log"
	"time"

	"github.com/husseinbbassam/intelligent-inbox/internal/domain"
)

const (
	// fewShotCount is the number of recent human corrections added to the prompt.
	fewShotCount = 5

	// workerInterval is how often the worker looks for records to judge.
	workerInterval = 10 * time.Second

	// retryCooldown is how long a record waits after a failed attempt.
	retryCooldown = time.Minute

	// maxAttempts is how many failures caused by a record itself are allowed
	// before it is marked FAILED.
	maxAttempts = 3

	batchSize = 100
)

// AIJudgeUseCase runs the asynchronous evaluation of ingested records.
type AIJudgeUseCase struct {
	records  domain.IngestedRecordRepository
	feedback domain.HumanFeedbackRepository
	judge    domain.AIJudge
	now      func() time.Time
}

// NewAIJudgeUseCase creates a new AIJudgeUseCase.
func NewAIJudgeUseCase(
	records domain.IngestedRecordRepository,
	feedback domain.HumanFeedbackRepository,
	judge domain.AIJudge,
) *AIJudgeUseCase {
	return &AIJudgeUseCase{records: records, feedback: feedback, judge: judge, now: time.Now}
}

// StartWorker runs the polling loop until ctx is cancelled.
func (uc *AIJudgeUseCase) StartWorker(ctx context.Context) {
	log.Println("AI judge worker started")
	defer log.Println("AI judge worker stopped")

	ticker := time.NewTicker(workerInterval)
	defer ticker.Stop()

	for {
		if err := uc.ProcessBatch(ctx); err != nil && ctx.Err() == nil {
			log.Printf("WARN: AI judge batch stopped: %v", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

// ProcessBatch judges the records that are due, oldest first. It stops early
// when the model is unavailable, because the remaining records would fail too.
func (uc *AIJudgeUseCase) ProcessBatch(ctx context.Context) error {
	records, err := uc.records.ListDue(ctx, uc.now().Add(-retryCooldown), batchSize)
	if err != nil {
		return err
	}
	for _, rec := range records {
		if err := uc.evaluate(ctx, rec); err != nil {
			return err
		}
	}
	return nil
}

// evaluate judges one record and stores the outcome. It returns an error only
// when the rest of the batch should not be attempted.
func (uc *AIJudgeUseCase) evaluate(ctx context.Context, rec *domain.IngestedRecord) error {
	fewShots, err := uc.feedback.LatestBySystem(ctx, rec.SystemID, fewShotCount)
	if err != nil {
		return fmt.Errorf("load corrections: %w", err)
	}

	result, judgeErr := uc.judge.Judge(ctx, rec.SystemID, rec.RawData, fewShots)
	if ctx.Err() != nil {
		return ctx.Err() // shutting down: leave the record as it was
	}

	switch {
	case judgeErr == nil:
		if err := uc.records.SaveJudgment(ctx, rec.ID, *result); err != nil {
			return err
		}
		log.Printf("AI judge: record %s is %s (score %.2f)", rec.ID, result.Status, result.Score)
		return nil

	case errors.Is(judgeErr, domain.ErrJudgeUnavailable):
		// Not the record's fault, so it does not count as an attempt.
		if err := uc.records.SaveJudgeFailure(ctx, rec.ID, domain.AIStatusPendingRetry, rec.AIAttempts, judgeErr.Error()); err != nil {
			return err
		}
		return judgeErr

	default:
		attempts, status := rec.AIAttempts+1, domain.AIStatusPendingRetry
		if attempts >= maxAttempts {
			status = domain.AIStatusFailed
		}
		log.Printf("WARN: AI judge: record %s attempt %d failed, now %s: %v", rec.ID, attempts, status, judgeErr)
		return uc.records.SaveJudgeFailure(ctx, rec.ID, status, attempts, judgeErr.Error())
	}
}
