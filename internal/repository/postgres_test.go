package repository

import (
	"errors"
	"os"
	"testing"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/husseinbbassam/intelligent-inbox/internal/domain"
)

// testDB returns a transaction on a real Postgres that is rolled back after the
// test, so the database's own data is never changed.
func testDB(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := os.Getenv("TEST_POSTGRES_DSN")
	if dsn == "" {
		t.Skip("TEST_POSTGRES_DSN is not set")
	}
	db, err := NewDB(dsn)
	if err != nil {
		t.Fatal(err)
	}
	tx := db.Begin()
	t.Cleanup(func() {
		tx.Rollback()
		if conn, err := db.DB(); err == nil {
			conn.Close()
		}
	})
	return tx
}

func add(t *testing.T, repo domain.IngestedRecordRepository, status domain.AIStatus, age time.Duration) *domain.IngestedRecord {
	t.Helper()
	at := time.Now().Add(-age)
	rec := &domain.IngestedRecord{
		SystemID: domain.SystemIoT, RawData: []byte(`{"value": 1}`), AIStatus: status, CreatedAt: at, UpdatedAt: at,
	}
	if err := repo.Create(t.Context(), rec); err != nil {
		t.Fatal(err)
	}
	return rec
}

func TestSavingOutcomes(t *testing.T) {
	repo := NewIngestedRecordRepository(testDB(t))
	rec := add(t, repo, domain.AIStatusPending, time.Hour)

	if err := repo.SaveJudgeFailure(t.Context(), rec.ID, domain.AIStatusPendingRetry, 2, "why"); err != nil {
		t.Fatal(err)
	}
	got, err := repo.GetByID(t.Context(), rec.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.AIStatus != domain.AIStatusPendingRetry || got.AIAttempts != 2 || got.AIReasoning != "why" || got.AIScore != nil {
		t.Errorf("after failure: %+v", got)
	}
	if time.Since(got.UpdatedAt) > time.Minute {
		t.Errorf("updated_at was not moved, so the retry cooldown would not work: %v", got.UpdatedAt)
	}

	if err := repo.SaveJudgment(t.Context(), rec.ID, domain.JudgeResult{Score: 0.25, Status: domain.AIStatusNoise, Reasoning: "r"}); err != nil {
		t.Fatal(err)
	}
	if got, err = repo.GetByID(t.Context(), rec.ID); err != nil {
		t.Fatal(err)
	}
	if got.AIStatus != domain.AIStatusNoise || got.AIScore == nil || *got.AIScore != 0.25 || got.AIReasoning != "r" {
		t.Errorf("after judgment: %+v", got)
	}
}

func TestListDue(t *testing.T) {
	repo := NewIngestedRecordRepository(testDB(t))
	const year = 365 * 24 * time.Hour // older than anything already in the database
	cooledDown := add(t, repo, domain.AIStatusPendingRetry, 12*year)
	pending := add(t, repo, domain.AIStatusPending, 11*year)
	excluded := map[uuid.UUID]bool{
		add(t, repo, domain.AIStatusClean, 10*year).ID:  true,
		add(t, repo, domain.AIStatusFailed, 10*year).ID: true,
		add(t, repo, domain.AIStatusPendingRetry, 0).ID: true,
	}

	due, err := repo.ListDue(t.Context(), time.Now().Add(-time.Minute), 1000)
	if err != nil {
		t.Fatal(err)
	}
	if len(due) < 2 || due[0].ID != cooledDown.ID || due[1].ID != pending.ID {
		t.Fatalf("want the two due records first, oldest first, got %d records", len(due))
	}
	for _, rec := range due {
		if excluded[rec.ID] {
			t.Errorf("record with status %s should not be due", rec.AIStatus)
		}
	}
}

func TestListFiltersAndPages(t *testing.T) {
	repo := NewIngestedRecordRepository(testDB(t))
	future := -24 * time.Hour // newer than anything already in the database
	older := add(t, repo, domain.AIStatusFailed, future)
	newer := add(t, repo, domain.AIStatusFailed, future-time.Hour)
	add(t, repo, domain.AIStatusClean, future-2*time.Hour)

	system, status := domain.SystemIoT, domain.AIStatusFailed
	for offset, want := range []*domain.IngestedRecord{newer, older} {
		got, err := repo.List(t.Context(), domain.ListFilter{SystemID: &system, Status: &status, Limit: 1, Offset: offset})
		if err != nil || len(got) != 1 || got[0].ID != want.ID {
			t.Fatalf("offset %d: got %v, %v", offset, got, err)
		}
	}
}

func TestErrorMapping(t *testing.T) {
	db := testDB(t)
	repo := NewIngestedRecordRepository(db)
	if _, err := repo.GetByID(t.Context(), uuid.New()); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("unknown record: %v", err)
	}
	if err := repo.SaveJudgment(t.Context(), uuid.New(), domain.JudgeResult{}); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("update of unknown record: %v", err)
	}
	err := repo.Create(t.Context(), &domain.IngestedRecord{SystemID: domain.SystemThree, RawData: []byte(`"\u0000"`)})
	if !errors.Is(err, domain.ErrInvalidInput) {
		t.Errorf("payload Postgres cannot store: %v", err)
	}
}

func TestLatestFeedbackIsPerSystemAndNewestFirst(t *testing.T) {
	repo := NewHumanFeedbackRepository(testDB(t))
	for i, fb := range []domain.HumanFeedback{
		{SystemID: domain.SystemIoT, CorrectionNote: "old"},
		{SystemID: domain.SystemIoT, CorrectionNote: "middle"},
		{SystemID: domain.SystemIoT, CorrectionNote: "new"},
		{SystemID: domain.SystemThree, CorrectionNote: "other system"},
	} {
		fb.OriginalData, fb.CorrectLabel = []byte(`{}`), domain.AIStatusClean
		fb.CreatedAt = time.Now().Add(time.Duration(24+i) * time.Hour)
		if err := repo.Create(t.Context(), &fb); err != nil {
			t.Fatal(err)
		}
	}
	got, err := repo.LatestBySystem(t.Context(), domain.SystemIoT, 2)
	if err != nil || len(got) != 2 || got[0].CorrectionNote != "new" || got[1].CorrectionNote != "middle" {
		t.Fatalf("got %+v, %v", got, err)
	}
}
