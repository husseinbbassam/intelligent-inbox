package usecase

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/husseinbbassam/intelligent-inbox/internal/domain"
	"github.com/husseinbbassam/intelligent-inbox/internal/fakes"
)

type judgeFunc func(raw string, fewShots []*domain.HumanFeedback) (*domain.JudgeResult, error)

func (f judgeFunc) Judge(_ context.Context, _ domain.SystemID, raw []byte, fewShots []*domain.HumanFeedback) (*domain.JudgeResult, error) {
	return f(string(raw), fewShots)
}

// fixture is a worker over in-memory stores with a clock the test controls.
type fixture struct {
	uc       *AIJudgeUseCase
	records  *fakes.Records
	feedback *fakes.Feedback
	clock    time.Time
}

func newFixture(judge judgeFunc) *fixture {
	f := &fixture{feedback: &fakes.Feedback{}, clock: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)}
	now := func() time.Time { return f.clock }
	f.records = &fakes.Records{Now: now}
	f.uc = NewAIJudgeUseCase(f.records, f.feedback, judge)
	f.uc.now = now
	return f
}

func (f *fixture) add(t *testing.T, raw string) *domain.IngestedRecord {
	t.Helper()
	rec := &domain.IngestedRecord{SystemID: domain.SystemIoT, RawData: []byte(raw), AIStatus: domain.AIStatusPending}
	if err := f.records.Create(t.Context(), rec); err != nil {
		t.Fatal(err)
	}
	return rec
}

func clean(string, []*domain.HumanFeedback) (*domain.JudgeResult, error) {
	return &domain.JudgeResult{Score: 0.9, Status: domain.AIStatusClean, Reasoning: "fine"}, nil
}

func TestBatchStoresVerdict(t *testing.T) {
	f := newFixture(clean)
	rec := f.add(t, "1")
	if err := f.uc.ProcessBatch(t.Context()); err != nil {
		t.Fatal(err)
	}
	if rec.AIStatus != domain.AIStatusClean || *rec.AIScore != 0.9 || rec.AIReasoning != "fine" {
		t.Fatalf("verdict not stored: %+v", rec)
	}
}

func TestUnavailableJudgeStopsBatchAndRecordIsRetriedLater(t *testing.T) {
	up, calls := false, 0
	f := newFixture(func(raw string, fs []*domain.HumanFeedback) (*domain.JudgeResult, error) {
		calls++
		if !up {
			return nil, fmt.Errorf("%w: connection refused", domain.ErrJudgeUnavailable)
		}
		return clean(raw, fs)
	})
	first, second := f.add(t, "1"), f.add(t, "2")

	if err := f.uc.ProcessBatch(t.Context()); !errors.Is(err, domain.ErrJudgeUnavailable) {
		t.Fatalf("want ErrJudgeUnavailable, got %v", err)
	}
	if calls != 1 || first.AIStatus != domain.AIStatusPendingRetry || first.AIAttempts != 0 || second.AIStatus != domain.AIStatusPending {
		t.Fatalf("calls=%d first=%s/%d second=%s", calls, first.AIStatus, first.AIAttempts, second.AIStatus)
	}

	up = true
	if err := f.uc.ProcessBatch(t.Context()); err != nil {
		t.Fatal(err)
	}
	if first.AIStatus != domain.AIStatusPendingRetry || second.AIStatus != domain.AIStatusClean {
		t.Fatalf("during cooldown: first=%s second=%s", first.AIStatus, second.AIStatus)
	}

	f.clock = f.clock.Add(retryCooldown + time.Second)
	if err := f.uc.ProcessBatch(t.Context()); err != nil {
		t.Fatal(err)
	}
	if first.AIStatus != domain.AIStatusClean {
		t.Fatalf("after cooldown: first=%s", first.AIStatus)
	}
}

func TestRecordThatKeepsFailingIsGivenUpWithoutBlockingOthers(t *testing.T) {
	calls := 0
	f := newFixture(func(raw string, fs []*domain.HumanFeedback) (*domain.JudgeResult, error) {
		if raw == "bad" {
			calls++
			return nil, errors.New("model answer is not JSON")
		}
		return clean(raw, fs)
	})
	bad, good := f.add(t, "bad"), f.add(t, "1")

	for range maxAttempts + 2 {
		if err := f.uc.ProcessBatch(t.Context()); err != nil {
			t.Fatal(err)
		}
		f.clock = f.clock.Add(retryCooldown + time.Second)
	}
	if good.AIStatus != domain.AIStatusClean {
		t.Fatalf("good record is %s", good.AIStatus)
	}
	if bad.AIStatus != domain.AIStatusFailed || calls != maxAttempts || bad.AIScore != nil {
		t.Fatalf("bad record is %s after %d calls, score %v", bad.AIStatus, calls, bad.AIScore)
	}
}

func TestShutdownLeavesRecordUntouched(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	f := newFixture(func(string, []*domain.HumanFeedback) (*domain.JudgeResult, error) {
		cancel()
		return nil, context.Canceled
	})
	rec := f.add(t, "1")
	if err := f.uc.ProcessBatch(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("want context.Canceled, got %v", err)
	}
	if rec.AIStatus != domain.AIStatusPending || rec.AIAttempts != 0 {
		t.Fatalf("record changed to %s/%d", rec.AIStatus, rec.AIAttempts)
	}
}

func TestFeedbackReachesTheNextJudgment(t *testing.T) {
	var seen []*domain.HumanFeedback
	f := newFixture(func(raw string, fs []*domain.HumanFeedback) (*domain.JudgeResult, error) {
		seen = fs
		return clean(raw, fs)
	})
	old := f.add(t, `"old"`)
	feedback := NewFeedbackUseCase(f.records, f.feedback)
	if _, err := feedback.SubmitFeedback(t.Context(), old.ID, domain.AIStatusNoise, "test device"); err != nil {
		t.Fatal(err)
	}
	if err := f.uc.ProcessBatch(t.Context()); err != nil {
		t.Fatal(err)
	}
	if len(seen) != 1 || string(seen[0].OriginalData) != `"old"` || seen[0].CorrectionNote != "test device" {
		t.Fatalf("judge got %+v", seen)
	}
}
