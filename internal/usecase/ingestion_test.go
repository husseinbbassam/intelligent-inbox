package usecase

import (
	"errors"
	"testing"

	"github.com/husseinbbassam/intelligent-inbox/internal/domain"
	"github.com/husseinbbassam/intelligent-inbox/internal/fakes"
)

func TestIngestValidatesPayload(t *testing.T) {
	tests := []struct {
		name    string
		system  domain.SystemID
		payload string
		ok      bool
	}{
		{"invoice", domain.SystemProcurement, `{"invoice_id":"1","vendor_name":"a","total_amount":5,"description":"d"}`, true},
		{"invoice with zero total", domain.SystemProcurement, `{"invoice_id":"1","vendor_name":"a","total_amount":0,"description":"d"}`, true},
		{"invoice with negative total is left to the judge", domain.SystemProcurement, `{"invoice_id":"1","vendor_name":"a","total_amount":-5,"description":"d"}`, true},
		{"invoice without total", domain.SystemProcurement, `{"invoice_id":"1","vendor_name":"a","description":"d"}`, false},
		{"invoice without vendor", domain.SystemProcurement, `{"invoice_id":"1","total_amount":5,"description":"d"}`, false},
		{"telemetry with zero value", domain.SystemIoT, `{"device_id":"d","sensor_type":"t","value":0,"timestamp":"2026-01-15T10:30:00Z"}`, true},
		{"telemetry without value", domain.SystemIoT, `{"device_id":"d","sensor_type":"t","timestamp":"2026-01-15T10:30:00Z"}`, false},
		{"telemetry without timestamp", domain.SystemIoT, `{"device_id":"d","sensor_type":"t","value":1}`, false},
		{"generic", domain.SystemThree, `{"source_key":"k","data":[1]}`, true},
		{"generic without data", domain.SystemFour, `{"source_key":"k"}`, false},
		{"generic with null data", domain.SystemFour, `{"source_key":"k","data":null}`, false},
		{"wrong type", domain.SystemIoT, `[]`, false},
		{"unknown system", "nope", `{}`, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			records := &fakes.Records{}
			rec, err := NewIngestionUseCase(records).Ingest(t.Context(), tt.system, []byte(tt.payload))
			if tt.ok {
				if err != nil || rec.AIStatus != domain.AIStatusPending || len(records.Items) != 1 {
					t.Fatalf("want one stored PENDING record, got %+v, %v", rec, err)
				}
				return
			}
			if !errors.Is(err, domain.ErrInvalidInput) || len(records.Items) != 0 {
				t.Fatalf("want ErrInvalidInput and nothing stored, got %v, %d stored", err, len(records.Items))
			}
		})
	}
}
