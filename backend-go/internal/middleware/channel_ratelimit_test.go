package middleware

import (
	"testing"
	"time"
)

func TestReleaseLoopExpiresQueuedRequestWhileWindowIsFull(t *testing.T) {
	limiter := NewChannelRateLimiter()
	t.Cleanup(limiter.Stop)

	state := limiter.getOrCreateState("messages:0")
	done := make(chan struct{})
	state.mu.Lock()
	now := time.Now()
	state.count = 1
	state.windowEnd = now.Add(time.Minute)
	req := &queuedRequest{
		done:       done,
		queuedAt:   now.Add(-2 * time.Second),
		timeout:    time.Second,
		channelKey: "messages:0",
	}
	state.queue = append(state.queue, req)
	state.mu.Unlock()

	go limiter.releaseLoop("messages:0", "test", 1)

	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("queued request did not time out while the window was full")
	}

	state.mu.Lock()
	defer state.mu.Unlock()
	if len(state.queue) != 0 {
		t.Fatalf("queue length = %d, want 0", len(state.queue))
	}
	// The request error is consumed by Acquire; verify the signal was not an
	// early release by observing that the window counter remains full.
	if state.count != 1 {
		t.Fatalf("window count = %d, want 1", state.count)
	}
	if req.err == nil || req.err.Error() != "queue timeout exceeded (1s)" {
		t.Fatalf("request error = %v, want queue timeout error", req.err)
	}
}
