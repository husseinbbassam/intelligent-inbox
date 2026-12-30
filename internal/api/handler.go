package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"math"
	"net/http"
	"strconv"

	"github.com/google/uuid"
	"github.com/labstack/echo/v4"

	"github.com/husseinbbassam/intelligent-inbox/internal/domain"
	"github.com/husseinbbassam/intelligent-inbox/internal/usecase"
)

// Handler holds the use-case dependencies for all HTTP endpoints.
type Handler struct {
	ingestion *usecase.IngestionUseCase
	feedback  *usecase.FeedbackUseCase
	records   domain.IngestedRecordRepository
}

// NewHandler creates a new Handler.
func NewHandler(
	ingestion *usecase.IngestionUseCase,
	feedback *usecase.FeedbackUseCase,
	records domain.IngestedRecordRepository,
) *Handler {
	return &Handler{
		ingestion: ingestion,
		feedback:  feedback,
		records:   records,
	}
}

// HealthCheck godoc
// GET /health
func (h *Handler) HealthCheck(c echo.Context) error {
	return c.JSON(http.StatusOK, echo.Map{"status": "ok"})
}

// Ingest godoc
// POST /api/v1/ingest/:systemId
// Accepts a raw JSON body and creates a new PENDING ingested record.
func (h *Handler) Ingest(c echo.Context) error {
	systemID := domain.SystemID(c.Param("systemId"))

	raw, err := io.ReadAll(c.Request().Body)
	if err != nil {
		var httpErr *echo.HTTPError // set by the body limit
		if errors.As(err, &httpErr) {
			return httpErr
		}
		return echo.NewHTTPError(http.StatusBadRequest, "could not read request body")
	}
	if !json.Valid(raw) {
		return echo.NewHTTPError(http.StatusBadRequest, "request body must be valid JSON")
	}

	record, err := h.ingestion.Ingest(c.Request().Context(), systemID, raw)
	if err != nil {
		return toHTTPError(err)
	}

	return c.JSON(http.StatusAccepted, record)
}

// ListRecords godoc
// GET /api/v1/records?system_id=&status=&limit=&offset=
func (h *Handler) ListRecords(c echo.Context) error {
	var filter domain.ListFilter

	if s := c.QueryParam("system_id"); s != "" {
		sid := domain.SystemID(s)
		if !sid.Valid() {
			return echo.NewHTTPError(http.StatusBadRequest, "unknown system_id")
		}
		filter.SystemID = &sid
	}
	if s := c.QueryParam("status"); s != "" {
		st := domain.AIStatus(s)
		if !st.Valid() {
			return echo.NewHTTPError(http.StatusBadRequest, "unknown status")
		}
		filter.Status = &st
	}

	var err error
	if filter.Limit, err = queryInt(c, "limit", 50, 1, 200); err != nil {
		return err
	}
	if filter.Offset, err = queryInt(c, "offset", 0, 0, math.MaxInt32); err != nil {
		return err
	}

	records, err := h.records.List(c.Request().Context(), filter)
	if err != nil {
		return toHTTPError(err)
	}

	return c.JSON(http.StatusOK, records)
}

// GetRecord godoc
// GET /api/v1/records/:id
func (h *Handler) GetRecord(c echo.Context) error {
	id, err := uuid.Parse(c.Param("id"))
	if err != nil {
		return echo.NewHTTPError(http.StatusBadRequest, "invalid record id")
	}

	record, err := h.records.GetByID(c.Request().Context(), id)
	if err != nil {
		return toHTTPError(err)
	}

	return c.JSON(http.StatusOK, record)
}

// SubmitFeedback godoc
// POST /api/v1/feedback
// Body: { "record_id": "<uuid>", "correct_label": "CLEAN|NOISE", "correction_note": "..." }
func (h *Handler) SubmitFeedback(c echo.Context) error {
	var req struct {
		RecordID       string          `json:"record_id"`
		CorrectLabel   domain.AIStatus `json:"correct_label"`
		CorrectionNote string          `json:"correction_note"`
	}

	if err := c.Bind(&req); err != nil {
		return echo.NewHTTPError(http.StatusBadRequest, "invalid request body")
	}

	recordID, err := uuid.Parse(req.RecordID)
	if err != nil {
		return echo.NewHTTPError(http.StatusBadRequest, "invalid record_id")
	}

	fb, err := h.feedback.SubmitFeedback(
		c.Request().Context(),
		recordID,
		req.CorrectLabel,
		req.CorrectionNote,
	)
	if err != nil {
		return toHTTPError(err)
	}

	return c.JSON(http.StatusCreated, fb)
}

// toHTTPError maps domain errors to status codes. Anything unexpected is logged
// and hidden from the client.
func toHTTPError(err error) error {
	switch {
	case errors.Is(err, domain.ErrNotFound):
		return echo.NewHTTPError(http.StatusNotFound, domain.ErrNotFound.Error())
	case errors.Is(err, domain.ErrInvalidInput):
		return echo.NewHTTPError(http.StatusUnprocessableEntity, err.Error())
	default:
		log.Printf("ERROR: %v", err)
		return echo.NewHTTPError(http.StatusInternalServerError, "internal error")
	}
}

// queryInt reads an integer query parameter and checks its range.
func queryInt(c echo.Context, key string, defaultVal, lo, hi int) (int, error) {
	v := c.QueryParam(key)
	if v == "" {
		return defaultVal, nil
	}
	n, err := strconv.Atoi(v)
	if err != nil || n < lo || n > hi {
		return 0, echo.NewHTTPError(http.StatusBadRequest, fmt.Sprintf("%s must be a number from %d to %d", key, lo, hi))
	}
	return n, nil
}
