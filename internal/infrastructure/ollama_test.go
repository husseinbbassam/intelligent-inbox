package infrastructure

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/husseinbbassam/intelligent-inbox/internal/domain"
)

func answer(content string) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"message": map[string]string{"role": "assistant", "content": content}})
	}
}

func TestJudgeSendsRequestAndReadsVerdict(t *testing.T) {
	var got struct {
		Model    string
		Messages []chatMessage
		Stream   *bool
		Format   map[string]any
		Options  map[string]float64
	}
	var path string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path = r.URL.Path
		if err := json.NewDecoder(r.Body).Decode(&got); err != nil {
			t.Error(err)
		}
		answer(`{"score":0.1,"status":"NOISE","reasoning":"impossible value"}`)(w, r)
	}))
	defer srv.Close()

	res, err := NewOllamaJudge(srv.URL+"/", "m1").Judge(t.Context(), domain.SystemIoT, []byte(`{"value":-9999}`), []*domain.HumanFeedback{
		{OriginalData: []byte(`{"value":1}`), CorrectLabel: domain.AIStatusClean, CorrectionNote: "test rig"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if *res != (domain.JudgeResult{Score: 0.1, Status: domain.AIStatusNoise, Reasoning: "impossible value"}) {
		t.Errorf("verdict = %+v", res)
	}
	if path != "/api/chat" || got.Model != "m1" || got.Stream == nil || *got.Stream || got.Format["type"] != "object" || got.Options["num_ctx"] != contextTokens {
		t.Errorf("request = %s %+v", path, got)
	}
	if len(got.Messages) != 2 || got.Messages[0].Role != "system" {
		t.Fatalf("messages = %+v", got.Messages)
	}
	for _, want := range []string{"iot", `{"value":-9999}`, `{"value":1}`, "Human label: CLEAN", "test rig"} {
		if !strings.Contains(got.Messages[1].Content, want) {
			t.Errorf("prompt lacks %q:\n%s", want, got.Messages[1].Content)
		}
	}
}

func TestJudgeTellsOutagesFromRecordProblems(t *testing.T) {
	status := func(code int) http.HandlerFunc {
		return func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(code) }
	}
	tests := []struct {
		name    string
		handler http.HandlerFunc
		outage  bool
	}{
		{"model not pulled", status(http.StatusNotFound), true},
		{"too many requests", status(http.StatusTooManyRequests), true},
		{"server error", status(http.StatusServiceUnavailable), true},
		{"bad request", status(http.StatusBadRequest), false},
		{"timeout", func(_ http.ResponseWriter, r *http.Request) {
			select {
			case <-r.Context().Done():
			case <-time.After(2 * time.Second):
			}
		}, false},
		{"answer is not JSON", answer("It looks clean to me."), false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv := httptest.NewServer(tt.handler)
			defer srv.Close()
			judge := NewOllamaJudge(srv.URL, "m").(*ollamaJudge)
			judge.client.Timeout = 200 * time.Millisecond

			_, err := judge.Judge(t.Context(), domain.SystemIoT, []byte(`{}`), nil)
			if err == nil || errors.Is(err, domain.ErrJudgeUnavailable) != tt.outage {
				t.Fatalf("outage should be %v, got error %v", tt.outage, err)
			}
		})
	}

	t.Run("not running", func(t *testing.T) {
		srv := httptest.NewServer(nil)
		srv.Close()
		_, err := NewOllamaJudge(srv.URL, "m").Judge(t.Context(), domain.SystemIoT, []byte(`{}`), nil)
		if !errors.Is(err, domain.ErrJudgeUnavailable) {
			t.Fatalf("got %v", err)
		}
	})
}

func TestParseJudgeResponse(t *testing.T) {
	tests := []struct {
		name, in string
		want     *domain.JudgeResult
	}{
		{"plain", `{"score":0.5,"status":"CLEAN","reasoning":"r"}`, &domain.JudgeResult{Score: 0.5, Status: domain.AIStatusClean, Reasoning: "r"}},
		{"fenced, lower case", "```json\n{\"score\":1,\"status\":\"noise\"}\n```", &domain.JudgeResult{Score: 1, Status: domain.AIStatusNoise}},
		{"score out of range", `{"score":95,"status":"CLEAN"}`, &domain.JudgeResult{Score: 1, Status: domain.AIStatusClean}},
		{"NUL in reasoning", `{"score":0,"status":"NOISE","reasoning":"a\u0000b"}`, &domain.JudgeResult{Status: domain.AIStatusNoise, Reasoning: "ab"}},
		{"no score", `{"status":"CLEAN"}`, nil},
		{"unknown status", `{"score":1,"status":"MAYBE"}`, nil},
		{"cut off", `{"score":1,"status":"CLE`, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := parseJudgeResponse(tt.in)
			if tt.want == nil {
				if err == nil {
					t.Fatalf("want an error, got %+v", got)
				}
				return
			}
			if err != nil || *got != *tt.want {
				t.Fatalf("got %+v, %v", got, err)
			}
		})
	}
}

func TestPromptLeavesOutCorrectionsThatDoNotFit(t *testing.T) {
	prompt := buildPrompt(domain.SystemIoT, []byte(`"record"`), []*domain.HumanFeedback{
		{OriginalData: []byte(`"small"`), CorrectLabel: domain.AIStatusClean},
		{OriginalData: []byte(strings.Repeat("x", maxExampleBytes)), CorrectLabel: domain.AIStatusClean},
		{OriginalData: []byte(`"later"`), CorrectLabel: domain.AIStatusClean},
	})
	if strings.Contains(prompt, "xxx") || !strings.Contains(prompt, `"small"`) || !strings.Contains(prompt, `"later"`) || !strings.Contains(prompt, `"record"`) {
		t.Fatalf("unexpected prompt:\n%.500s", prompt)
	}
}
