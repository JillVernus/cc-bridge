package requestlog

import (
	"path/filepath"
	"testing"
	"time"
)

func TestManagerUpdateInvokesCreditDebitRecorderForPricedLog(t *testing.T) {
	m := newTestManager(t)
	var called []string
	m.SetCreditDebitRecorder(func(requestLogID string) {
		called = append(called, requestLogID)
	})

	record := pendingRequestLogForTest("req-credit")
	if err := m.Add(record); err != nil {
		t.Fatalf("Add() error = %v", err)
	}
	record.Status = StatusCompleted
	record.Price = 1.25
	if err := m.Update(record.ID, record); err != nil {
		t.Fatalf("Update() error = %v", err)
	}

	if len(called) != 1 || called[0] != "req-credit" {
		t.Fatalf("called = %#v, want req-credit once", called)
	}
}

func TestManagerUpdateDoesNotInvokeCreditDebitRecorderForZeroPrice(t *testing.T) {
	m := newTestManager(t)
	var called []string
	m.SetCreditDebitRecorder(func(requestLogID string) {
		called = append(called, requestLogID)
	})

	record := pendingRequestLogForTest("req-zero-price")
	if err := m.Add(record); err != nil {
		t.Fatalf("Add() error = %v", err)
	}
	record.Status = StatusCompleted
	record.Price = 0
	if err := m.Update(record.ID, record); err != nil {
		t.Fatalf("Update() error = %v", err)
	}

	if len(called) != 0 {
		t.Fatalf("called = %#v, want no calls", called)
	}
}

func TestManagerUpdateDoesNotInvokeCreditDebitRecorderForTransientStatuses(t *testing.T) {
	tests := []struct {
		name   string
		status string
	}{
		{name: "pending", status: StatusPending},
		{name: "failover", status: StatusFailover},
		{name: "retry wait", status: StatusRetryWait},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m := newTestManager(t)
			var called []string
			m.SetCreditDebitRecorder(func(requestLogID string) {
				called = append(called, requestLogID)
			})

			record := pendingRequestLogForTest("req-" + tt.status)
			if err := m.Add(record); err != nil {
				t.Fatalf("Add() error = %v", err)
			}
			record.Status = tt.status
			record.Price = 1.25
			if err := m.Update(record.ID, record); err != nil {
				t.Fatalf("Update() error = %v", err)
			}

			if len(called) != 0 {
				t.Fatalf("called = %#v, want no calls", called)
			}
		})
	}
}

func newTestManager(t *testing.T) *Manager {
	t.Helper()

	m, err := NewManager(filepath.Join(t.TempDir(), "request_logs.db"))
	if err != nil {
		t.Fatalf("NewManager() error = %v", err)
	}
	t.Cleanup(func() {
		_ = m.Close()
	})

	return m
}

func pendingRequestLogForTest(id string) *RequestLog {
	return &RequestLog{
		ID:            id,
		Status:        StatusPending,
		InitialTime:   time.Date(2026, 3, 28, 12, 0, 0, 0, time.UTC),
		Type:          "claude",
		ProviderName:  "messages-a",
		Model:         "claude-sonnet-4",
		ResponseModel: "claude-sonnet-4",
		Stream:        true,
		Endpoint:      "/v1/messages",
	}
}
