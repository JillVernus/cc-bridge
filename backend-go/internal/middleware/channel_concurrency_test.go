package middleware

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/JillVernus/cc-bridge/internal/config"
)

func newConcurrencyTestLimiter(t *testing.T) *ChannelRateLimiter {
	t.Helper()
	limiter := NewChannelRateLimiter()
	t.Cleanup(limiter.Stop)
	return limiter
}

// waitForQueued blocks until the channel reports the given number of waiters
func waitForQueued(t *testing.T, limiter *ChannelRateLimiter, upstream *config.UpstreamConfig, pool string, want int) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if limiter.GetConcurrencyStatus(upstream, pool).Queued == want {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("queued = %d, want %d", limiter.GetConcurrencyStatus(upstream, pool).Queued, want)
}

func TestAcquireConcurrencyWithoutQueue(t *testing.T) {
	tests := []struct {
		name        string
		limit       int
		acquires    int
		wantAllowed []bool
	}{
		{name: "disabled limit admits everything", limit: 0, acquires: 3, wantAllowed: []bool{true, true, true}},
		{name: "rejects past the limit", limit: 2, acquires: 3, wantAllowed: []bool{true, true, false}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			limiter := newConcurrencyTestLimiter(t)
			upstream := &config.UpstreamConfig{ID: "ch", Name: "ch", MaxConcurrent: tt.limit}

			for i := 0; i < tt.acquires; i++ {
				result := limiter.AcquireConcurrency(context.Background(), upstream, "messages")
				if result.Allowed != tt.wantAllowed[i] {
					t.Fatalf("acquire %d: allowed = %v, want %v", i, result.Allowed, tt.wantAllowed[i])
				}
				if result.Release == nil {
					t.Fatalf("acquire %d: Release is nil", i)
				}
				if !result.Allowed && result.Error == nil {
					t.Fatalf("acquire %d: rejected without an error", i)
				}
			}
		})
	}
}

func TestAcquireConcurrencyReleaseIsIdempotent(t *testing.T) {
	limiter := newConcurrencyTestLimiter(t)
	upstream := &config.UpstreamConfig{ID: "ch", MaxConcurrent: 2}

	first := limiter.AcquireConcurrency(context.Background(), upstream, "messages")
	second := limiter.AcquireConcurrency(context.Background(), upstream, "messages")
	if !first.Allowed || !second.Allowed {
		t.Fatal("expected both acquires to be admitted")
	}

	// The caller both defers Release and calls it after the attempt; the second call
	// must not free a slot the other request still holds.
	first.Release()
	first.Release()

	if got := limiter.GetConcurrencyStatus(upstream, "messages").InFlight; got != 1 {
		t.Fatalf("in flight = %d, want 1", got)
	}
	third := limiter.AcquireConcurrency(context.Background(), upstream, "messages")
	if !third.Allowed {
		t.Fatal("expected the freed slot to be available")
	}
	if fourth := limiter.AcquireConcurrency(context.Background(), upstream, "messages"); fourth.Allowed {
		t.Fatal("double release freed a second slot")
	}
}

func TestAcquireConcurrencyQueueGrantsInArrivalOrder(t *testing.T) {
	limiter := newConcurrencyTestLimiter(t)
	upstream := &config.UpstreamConfig{ID: "ch", MaxConcurrent: 1, ConcurrencyQueueEnabled: true}

	holder := limiter.AcquireConcurrency(context.Background(), upstream, "messages")
	if !holder.Allowed {
		t.Fatal("first acquire should be admitted")
	}

	order := make(chan int, 3)
	var wg sync.WaitGroup
	for i := 0; i < 3; i++ {
		wg.Add(1)
		go func(n int) {
			defer wg.Done()
			result := limiter.AcquireConcurrency(context.Background(), upstream, "messages")
			if !result.Allowed || !result.Queued {
				t.Errorf("waiter %d: allowed = %v queued = %v", n, result.Allowed, result.Queued)
				return
			}
			order <- n
			result.Release()
		}(i)
		// Enqueue one at a time so arrival order is deterministic
		waitForQueued(t, limiter, upstream, "messages", i+1)
	}

	holder.Release()
	wg.Wait()
	close(order)

	want := 0
	for got := range order {
		if got != want {
			t.Fatalf("granted waiter %d, want %d", got, want)
		}
		want++
	}
	if status := limiter.GetConcurrencyStatus(upstream, "messages"); status != (ChannelConcurrencyStatus{}) {
		t.Fatalf("status after drain = %+v, want empty", status)
	}
}

func TestAcquireConcurrencyWaiterGivesUp(t *testing.T) {
	tests := []struct {
		name    string
		timeout int
		cancel  bool
	}{
		{name: "client disconnect", timeout: 60, cancel: true},
		{name: "queue timeout", timeout: 1},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			limiter := newConcurrencyTestLimiter(t)
			upstream := &config.UpstreamConfig{ID: "ch", MaxConcurrent: 1, ConcurrencyQueueEnabled: true, ConcurrencyQueueTimeout: tt.timeout}

			holder := limiter.AcquireConcurrency(context.Background(), upstream, "messages")

			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			done := make(chan ChannelConcurrencyResult, 1)
			go func() { done <- limiter.AcquireConcurrency(ctx, upstream, "messages") }()
			waitForQueued(t, limiter, upstream, "messages", 1)
			if tt.cancel {
				cancel()
			}

			select {
			case result := <-done:
				if result.Allowed || !result.Queued || result.Error == nil {
					t.Fatalf("result = %+v, want queued rejection with an error", result)
				}
			case <-time.After(3 * time.Second):
				t.Fatal("waiter never gave up")
			}

			if status := limiter.GetConcurrencyStatus(upstream, "messages"); status.InFlight != 1 || status.Queued != 0 {
				t.Fatalf("status = %+v, want 1 in flight and nothing queued", status)
			}
			holder.Release()
			if status := limiter.GetConcurrencyStatus(upstream, "messages"); status != (ChannelConcurrencyStatus{}) {
				t.Fatalf("status after release = %+v, want empty", status)
			}
		})
	}
}

func TestAcquireConcurrencyScopesByPoolAndChannel(t *testing.T) {
	limiter := newConcurrencyTestLimiter(t)
	a := &config.UpstreamConfig{ID: "a", MaxConcurrent: 1}
	b := &config.UpstreamConfig{ID: "b", MaxConcurrent: 1}

	for _, tc := range []struct {
		upstream *config.UpstreamConfig
		pool     string
	}{{a, "messages"}, {b, "messages"}, {a, "responses"}} {
		if result := limiter.AcquireConcurrency(context.Background(), tc.upstream, tc.pool); !result.Allowed {
			t.Fatalf("%s/%s should have its own slot", tc.pool, tc.upstream.ID)
		}
	}
}

func TestAcquireConcurrencyNeverExceedsLimit(t *testing.T) {
	limiter := newConcurrencyTestLimiter(t)
	const limit = 3
	upstream := &config.UpstreamConfig{ID: "ch", MaxConcurrent: limit, ConcurrencyQueueEnabled: true}

	var inFlight, peak atomic.Int32
	var wg sync.WaitGroup
	for i := 0; i < 50; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			result := limiter.AcquireConcurrency(context.Background(), upstream, "chat")
			defer result.Release()
			if !result.Allowed {
				t.Errorf("request rejected: %v", result.Error)
				return
			}
			n := inFlight.Add(1)
			for {
				p := peak.Load()
				if n <= p || peak.CompareAndSwap(p, n) {
					break
				}
			}
			time.Sleep(time.Millisecond)
			inFlight.Add(-1)
		}()
	}
	wg.Wait()

	if got := peak.Load(); got > limit {
		t.Fatalf("peak in flight = %d, want <= %d", got, limit)
	}
	if status := limiter.GetConcurrencyStatus(upstream, "chat"); status != (ChannelConcurrencyStatus{}) {
		t.Fatalf("status after all requests = %+v, want empty", status)
	}
}

func TestAcquireConcurrencyNilLimiter(t *testing.T) {
	var limiter *ChannelRateLimiter
	result := limiter.AcquireConcurrency(context.Background(), &config.UpstreamConfig{MaxConcurrent: 1}, "messages")
	if !result.Allowed || result.Release == nil {
		t.Fatalf("nil limiter result = %+v, want allowed with a release func", result)
	}
	result.Release()
}

// stubLimitLookup stands in for the live channel config
type stubLimitLookup struct {
	mu      sync.Mutex
	limit   int
	deleted bool
}

func (s *stubLimitLookup) set(limit int, deleted bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.limit, s.deleted = limit, deleted
}

func (s *stubLimitLookup) lookup(pool, channelID string) (int, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.limit, !s.deleted
}

// startWaiter queues one request and returns a channel that receives its result
func startWaiter(t *testing.T, limiter *ChannelRateLimiter, upstream *config.UpstreamConfig, wantQueued int) <-chan ChannelConcurrencyResult {
	t.Helper()
	done := make(chan ChannelConcurrencyResult, 1)
	go func() { done <- limiter.AcquireConcurrency(context.Background(), upstream, "messages") }()
	waitForQueued(t, limiter, upstream, "messages", wantQueued)
	return done
}

func expectResult(t *testing.T, done <-chan ChannelConcurrencyResult, wantAllowed bool) ChannelConcurrencyResult {
	t.Helper()
	select {
	case result := <-done:
		if result.Allowed != wantAllowed {
			t.Fatalf("waiter allowed = %v, want %v (err=%v)", result.Allowed, wantAllowed, result.Error)
		}
		return result
	case <-time.After(2 * time.Second):
		t.Fatalf("waiter still blocked, want allowed = %v", wantAllowed)
		return ChannelConcurrencyResult{}
	}
}

func expectBlocked(t *testing.T, done <-chan ChannelConcurrencyResult) {
	t.Helper()
	select {
	case result := <-done:
		t.Fatalf("waiter finished early: %+v", result)
	case <-time.After(100 * time.Millisecond):
	}
}

// Requests already holding or waiting for a slot follow later config changes
func TestConcurrencyFollowsConfigChanges(t *testing.T) {
	t.Run("lowered limit applies to grants on release", func(t *testing.T) {
		limiter := newConcurrencyTestLimiter(t)
		stub := &stubLimitLookup{limit: 2}
		limiter.SetConcurrencyLimitLookup(stub.lookup)
		upstream := &config.UpstreamConfig{ID: "ch", MaxConcurrent: 2, ConcurrencyQueueEnabled: true}

		first := limiter.AcquireConcurrency(context.Background(), upstream, "messages")
		second := limiter.AcquireConcurrency(context.Background(), upstream, "messages")
		waiter := startWaiter(t, limiter, upstream, 1)

		stub.set(1, false)
		first.Release()
		expectBlocked(t, waiter) // one still in flight, and the limit is now 1
		second.Release()
		expectResult(t, waiter, true).Release()
	})

	t.Run("disabled limit lets waiters through without a release", func(t *testing.T) {
		limiter := newConcurrencyTestLimiter(t)
		stub := &stubLimitLookup{limit: 1}
		limiter.SetConcurrencyLimitLookup(stub.lookup)
		upstream := &config.UpstreamConfig{ID: "ch", MaxConcurrent: 1, ConcurrencyQueueEnabled: true}

		holder := limiter.AcquireConcurrency(context.Background(), upstream, "messages")
		defer holder.Release()
		waiter := startWaiter(t, limiter, upstream, 1)

		stub.set(0, false)
		limiter.syncConcurrencyLimits()
		expectResult(t, waiter, true).Release()
	})

	t.Run("deleted channel turns waiters away", func(t *testing.T) {
		limiter := newConcurrencyTestLimiter(t)
		stub := &stubLimitLookup{limit: 1}
		limiter.SetConcurrencyLimitLookup(stub.lookup)
		upstream := &config.UpstreamConfig{ID: "ch", MaxConcurrent: 1, ConcurrencyQueueEnabled: true}

		holder := limiter.AcquireConcurrency(context.Background(), upstream, "messages")
		waiter := startWaiter(t, limiter, upstream, 1)

		stub.set(1, true)
		limiter.syncConcurrencyLimits()
		if result := expectResult(t, waiter, false); result.Error == nil {
			t.Fatal("rejected waiter carries no error")
		}
		if status := limiter.GetConcurrencyStatus(upstream, "messages"); status.InFlight != 1 || status.Queued != 0 {
			t.Fatalf("status = %+v, want the holder kept and no waiters", status)
		}
		holder.Release()
		if status := limiter.GetConcurrencyStatus(upstream, "messages"); status != (ChannelConcurrencyStatus{}) {
			t.Fatalf("status after release = %+v, want empty", status)
		}
	})

	t.Run("deletion seen on release never hands the slot on", func(t *testing.T) {
		limiter := newConcurrencyTestLimiter(t)
		stub := &stubLimitLookup{limit: 1}
		limiter.SetConcurrencyLimitLookup(stub.lookup)
		upstream := &config.UpstreamConfig{ID: "ch", MaxConcurrent: 1, ConcurrencyQueueEnabled: true}

		holder := limiter.AcquireConcurrency(context.Background(), upstream, "messages")
		waiter := startWaiter(t, limiter, upstream, 1)

		stub.set(1, true)
		holder.Release() // before any sync tick
		expectResult(t, waiter, false)
	})
}
