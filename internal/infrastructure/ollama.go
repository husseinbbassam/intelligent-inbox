// Package infrastructure contains the model client behind domain.AIJudge.
package infrastructure

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"time"

	"github.com/husseinbbassam/intelligent-inbox/internal/domain"
)

const (
	contextTokens   = 8192
	maxAnswerTokens = 512

	// requestTimeout is long because a CPU-only machine may first have to load the model.
	requestTimeout = 5 * time.Minute
)

// answerSchema asks Ollama to constrain the model's output to this shape.
var answerSchema = json.RawMessage(`{
	"type": "object",
	"properties": {
		"score": {"type": "number"},
		"status": {"type": "string", "enum": ["CLEAN", "NOISE"]},
		"reasoning": {"type": "string"}
	},
	"required": ["score", "status", "reasoning"]
}`)

type ollamaJudge struct {
	client *http.Client
	url    string
	model  string
}

// NewOllamaJudge returns an AIJudge that asks a model served by Ollama.
func NewOllamaJudge(baseURL, model string) domain.AIJudge {
	return &ollamaJudge{
		client: &http.Client{Timeout: requestTimeout},
		url:    strings.TrimRight(baseURL, "/") + "/api/chat",
		model:  model,
	}
}

type chatMessage struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

type chatRequest struct {
	Model    string          `json:"model"`
	Messages []chatMessage   `json:"messages"`
	Stream   bool            `json:"stream"`
	Format   json.RawMessage `json:"format"`
	Options  map[string]any  `json:"options"`
}

func (j *ollamaJudge) Judge(
	ctx context.Context,
	systemID domain.SystemID,
	rawData []byte,
	fewShots []*domain.HumanFeedback,
) (*domain.JudgeResult, error) {
	body, err := json.Marshal(chatRequest{
		Model: j.model,
		Messages: []chatMessage{
			{Role: "system", Content: systemPrompt},
			{Role: "user", Content: buildPrompt(systemID, rawData, fewShots)},
		},
		Format:  answerSchema,
		Options: map[string]any{"temperature": 0, "num_ctx": contextTokens, "num_predict": maxAnswerTokens},
	})
	if err != nil {
		return nil, fmt.Errorf("encode ollama request: %w", err)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, j.url, bytes.NewReader(body))
	if err != nil {
		return nil, fmt.Errorf("create ollama request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := j.client.Do(req)
	if err != nil {
		return nil, classify(err)
	}
	defer resp.Body.Close()

	data, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return nil, classify(err)
	}
	if resp.StatusCode != http.StatusOK {
		return nil, statusError(resp.StatusCode, data)
	}

	var answer struct {
		Message chatMessage `json:"message"`
	}
	if err := json.Unmarshal(data, &answer); err != nil {
		return nil, fmt.Errorf("decode ollama response: %w", err)
	}
	return parseJudgeResponse(answer.Message.Content)
}

// classify separates "Ollama cannot be reached" from "Ollama accepted this
// record but took too long", which may be the record's fault.
func classify(err error) error {
	var opErr *net.OpError
	dialFailed := errors.As(err, &opErr) && opErr.Op == "dial"

	var netErr net.Error
	if !dialFailed && errors.As(err, &netErr) && netErr.Timeout() {
		return fmt.Errorf("ollama did not answer in time: %w", err)
	}
	return fmt.Errorf("%w: %w", domain.ErrJudgeUnavailable, err)
}

func statusError(code int, body []byte) error {
	var detail struct {
		Error string `json:"error"`
	}
	_ = json.Unmarshal(body, &detail) // best effort: only improves the message
	err := fmt.Errorf("ollama returned HTTP %d: %s", code, detail.Error)

	// Ollama answers 404 when the model has not been pulled.
	if code == http.StatusNotFound || code == http.StatusTooManyRequests || code >= 500 {
		return fmt.Errorf("%w: %w", domain.ErrJudgeUnavailable, err)
	}
	return err
}
