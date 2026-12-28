package config

import (
	"testing"
	"time"
)

func TestStoredResetTime(t *testing.T) {
	if got := storedResetTime(time.Time{}); got != nil {
		t.Errorf("zero time = %v, want none", got)
	}
	resetAt := time.Date(2026, 12, 28, 16, 0, 0, 0, time.UTC)
	if got := storedResetTime(resetAt); got == nil || !got.Equal(resetAt) {
		t.Errorf("stored time = %v, want %v", got, resetAt)
	}
}
