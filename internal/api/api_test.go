package api

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/husseinbbassam/intelligent-inbox/internal/domain"
	"github.com/husseinbbassam/intelligent-inbox/internal/fakes"
	"github.com/husseinbbassam/intelligent-inbox/internal/usecase"
)

func newServer() (http.Handler, *fakes.Records, *fakes.Feedback) {
	records, feedback := &fakes.Records{}, &fakes.Feedback{}
	return NewRouter(NewHandler(
		usecase.NewIngestionUseCase(records),
		usecase.NewFeedbackUseCase(records, feedback),
		records,
	)), records, feedback
}

func call(h http.Handler, method, path, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	return w
}

const reading = `{"device_id":"d","sensor_type":"t","value":1,"timestamp":"2026-01-15T10:30:00Z"}`

func TestIngestReadAndCorrect(t *testing.T) {
	h, _, feedback := newServer()

	w := call(h, "POST", "/api/v1/ingest/iot", reading)
	if w.Code != http.StatusAccepted {
		t.Fatalf("ingest: %d %s", w.Code, w.Body)
	}
	var rec domain.IngestedRecord
	if err := json.Unmarshal(w.Body.Bytes(), &rec); err != nil {
		t.Fatal(err)
	}
	if w := call(h, "GET", "/api/v1/records/"+rec.ID.String(), ""); w.Code != http.StatusOK {
		t.Errorf("get: %d %s", w.Code, w.Body)
	}
	w = call(h, "GET", "/api/v1/records?system_id=iot&status=PENDING&limit=1", "")
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), rec.ID.String()) {
		t.Errorf("list: %d %s", w.Code, w.Body)
	}
	w = call(h, "POST", "/api/v1/feedback", `{"record_id":"`+rec.ID.String()+`","correct_label":"NOISE","correction_note":"n"}`)
	if w.Code != http.StatusCreated || len(feedback.Items) != 1 || feedback.Items[0].RecordID != rec.ID {
		t.Errorf("feedback: %d %s", w.Code, w.Body)
	}
}

func TestErrorStatusCodes(t *testing.T) {
	unknown := uuid.NewString()
	tests := []struct {
		name, method, path, body string
		want                     int
	}{
		{"not JSON", "POST", "/api/v1/ingest/iot", `{`, 400},
		{"empty body", "POST", "/api/v1/ingest/iot", ``, 400},
		{"missing fields", "POST", "/api/v1/ingest/iot", `{}`, 422},
		{"unknown system", "POST", "/api/v1/ingest/nope", `{}`, 422},
		{"too large", "POST", "/api/v1/ingest/iot", `"` + strings.Repeat("x", 9000) + `"`, 413},
		{"bad id", "GET", "/api/v1/records/1", ``, 400},
		{"unknown id", "GET", "/api/v1/records/" + unknown, ``, 404},
		{"feedback for unknown record", "POST", "/api/v1/feedback", `{"record_id":"` + unknown + `","correct_label":"CLEAN"}`, 404},
		{"feedback with bad label", "POST", "/api/v1/feedback", `{"record_id":"` + unknown + `","correct_label":"PENDING"}`, 422},
		{"bad status filter", "GET", "/api/v1/records?status=bogus", ``, 400},
		{"bad system filter", "GET", "/api/v1/records?system_id=bogus", ``, 400},
		{"limit too high", "GET", "/api/v1/records?limit=1000000", ``, 400},
		{"limit not a number", "GET", "/api/v1/records?limit=10abc", ``, 400},
		{"negative offset", "GET", "/api/v1/records?offset=-1", ``, 400},
	}
	h, _, _ := newServer()
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if w := call(h, tt.method, tt.path, tt.body); w.Code != tt.want {
				t.Fatalf("got %d, want %d: %s", w.Code, tt.want, w.Body)
			}
		})
	}
}

func TestDatabaseFailureIsNotShownToClients(t *testing.T) {
	h, records, _ := newServer()
	records.Err = errors.New("dial tcp 10.0.0.5:5432: secret detail")
	id := uuid.NewString()
	for _, w := range []*httptest.ResponseRecorder{
		call(h, "POST", "/api/v1/ingest/iot", reading),
		call(h, "GET", "/api/v1/records", ""),
		call(h, "GET", "/api/v1/records/"+id, ""),
		call(h, "POST", "/api/v1/feedback", `{"record_id":"`+id+`","correct_label":"CLEAN"}`),
	} {
		if w.Code != http.StatusInternalServerError || strings.Contains(w.Body.String(), "secret") {
			t.Errorf("got %d %s", w.Code, w.Body)
		}
	}
}
