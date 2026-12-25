package metrics

import (
	"net/http"
	"testing"
	"time"
)

func TestRequestFaultsDoNotOpenTheCircuit(t *testing.T) {
	tests := map[string]struct {
		status  int
		healthy bool
	}{
		"bad request":      {http.StatusBadRequest, true},
		"too large":        {http.StatusRequestEntityTooLarge, true},
		"unprocessable":    {http.StatusUnprocessableEntity, true},
		"client left":      {499, true},
		"bad channel key":  {http.StatusUnauthorized, false},
		"rate limited":     {http.StatusTooManyRequests, false},
		"upstream failure": {http.StatusBadGateway, false},
		"no answer (dial)": {0, false},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			m := NewMetricsManager()
			defer m.Stop()
			for i := 0; i < 10; i++ {
				m.RecordFailureWithStatusDetailByIdentity(0, "ch", tt.status, "m", "Channel")
			}
			if got := m.IsChannelHealthyByIdentity(0, "ch"); got != tt.healthy {
				t.Fatalf("healthy = %v, want %v", got, tt.healthy)
			}
			if got := m.GetMetrics(0).FailureCount; got != 10 {
				t.Fatalf("failures = %d, want all 10 counted", got)
			}
		})
	}
}

// A channel that is skipped must have a recovery timer running, or it would stay skipped.
func TestUnhealthyChannelAlwaysRecovers(t *testing.T) {
	m := NewMetricsManager()
	defer m.Stop()
	fail := func() {
		m.RecordFailureWithStatusDetailByIdentity(0, "ch", http.StatusBadGateway, "m", "Channel")
	}

	fail()
	if !m.IsChannelHealthyByIdentity(0, "ch") {
		t.Fatal("one failure took the channel out with no timer running")
	}
	for i := 0; i < 9; i++ {
		fail()
	}
	if m.IsChannelHealthyByIdentity(0, "ch") {
		t.Fatal("the breaker did not open")
	}
	m.mu.Lock()
	opened := time.Now().Add(-m.circuitRecoveryTime - time.Minute)
	m.getByIdentityLocked(0, "ch").CircuitBrokenAt = &opened
	m.mu.Unlock()
	m.recoverExpiredCircuitBreakers()
	if !m.IsChannelHealthyByIdentity(0, "ch") {
		t.Fatal("the channel did not recover")
	}
}
