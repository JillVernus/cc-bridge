package middleware

import (
	"context"
	"fmt"
	"log"
	"math"
	"strings"
	"sync"
	"time"

	"github.com/JillVernus/cc-bridge/internal/config"
)

// Per-channel concurrency limiting. Unlike the RPM window, a concurrency slot is not
// returned by the clock: the caller must release it when the upstream call is over.
// AcquireConcurrency therefore hands back an idempotent release func, meant to be both
// deferred and called as soon as the attempt returns, so no exit path can leak a slot.
//
// Requests holding or waiting for a slot outlive config changes, so the limiter re-reads
// the channel's limit through a lookup (see SetConcurrencyLimitLookup) before every
// release and once a second: a lowered limit applies to the next grant, a disabled limit
// lets waiters through, and a deleted channel's waiters are turned away.

// concurrencySyncInterval bounds how long waiters can miss a config change while no
// request on the channel finishes
const concurrencySyncInterval = time.Second

// ConcurrencyLimitLookup reports a channel's current concurrency limit by pool and stable
// channel ID; exists is false once the channel has been deleted.
type ConcurrencyLimitLookup func(pool, channelID string) (limit int, exists bool)

// concurrencyState tracks in-flight requests and FIFO waiters for one channel
type concurrencyState struct {
	pool      string
	channelID string // empty when the channel has no stable ID; such state is never re-synced
	inFlight  int
	limit     int
	queue     []*concurrencyWaiter
}

type concurrencyWaiter struct {
	ready   chan struct{}
	granted bool
	err     error // set instead of granted when the waiter is turned away
}

// ChannelConcurrencyResult is the outcome of AcquireConcurrency. Release is always
// non-nil and safe to call any number of times; it is a no-op unless Allowed.
type ChannelConcurrencyResult struct {
	Allowed      bool
	Queued       bool
	WaitDuration time.Duration
	Error        error
	Release      func()
}

// ChannelConcurrencyStatus is a point-in-time view of one channel's slots
type ChannelConcurrencyStatus struct {
	InFlight int
	Queued   int
}

func noopRelease() {}

// concurrencyKey scopes state by pool and stable channel ID, so reordering or deleting
// channels never lets one channel inherit another's in-flight count.
func concurrencyKey(upstream *config.UpstreamConfig, pool string) string {
	if id := strings.TrimSpace(upstream.ID); id != "" {
		return pool + ":" + id
	}
	return fmt.Sprintf("%s:idx:%d:%s", pool, upstream.Index, upstream.Name)
}

// AcquireConcurrency takes an in-flight slot on the channel, waiting in FIFO order when
// the channel is full and its concurrency queue is enabled. pool is "messages",
// "responses", "gemini" or "chat", matching the RPM limiter.
func (crl *ChannelRateLimiter) AcquireConcurrency(ctx context.Context, upstream *config.UpstreamConfig, pool string) ChannelConcurrencyResult {
	if crl == nil || upstream == nil || upstream.MaxConcurrent <= 0 {
		return ChannelConcurrencyResult{Allowed: true, Release: noopRelease}
	}

	key := concurrencyKey(upstream, pool)
	limit := upstream.MaxConcurrent

	crl.concMu.Lock()
	state := crl.concurrency[key]
	if state == nil {
		state = &concurrencyState{pool: pool, channelID: strings.TrimSpace(upstream.ID)}
		crl.concurrency[key] = state
	}
	state.limit = limit
	crl.grantWaitersLocked(state)

	// Waiters go first: a free slot with a non-empty queue belongs to the queue.
	if state.inFlight < limit && len(state.queue) == 0 {
		state.inFlight++
		crl.concMu.Unlock()
		return ChannelConcurrencyResult{Allowed: true, Release: crl.releaseFunc(key)}
	}

	if !upstream.ConcurrencyQueueEnabled {
		inFlight := state.inFlight
		crl.concMu.Unlock()
		return ChannelConcurrencyResult{
			Release: noopRelease,
			Error:   fmt.Errorf("channel concurrency limit reached (%d/%d in flight)", inFlight, limit),
		}
	}

	waiter := &concurrencyWaiter{ready: make(chan struct{})}
	state.queue = append(state.queue, waiter)
	queueDepth := len(state.queue)
	crl.concMu.Unlock()

	timeout := time.Duration(upstream.GetConcurrencyQueueTimeout()) * time.Second
	queuedAt := time.Now()
	log.Printf("⏳ [Channel Concurrency] Channel %s (%s): request queued (%d waiting, limit %d), timeout=%v",
		key, upstream.Name, queueDepth, limit, timeout)

	timer := time.NewTimer(timeout)
	defer timer.Stop()

	var waitErr error
	select {
	case <-waiter.ready:
		if waiter.err != nil {
			return ChannelConcurrencyResult{Queued: true, WaitDuration: time.Since(queuedAt), Error: waiter.err, Release: noopRelease}
		}
		return ChannelConcurrencyResult{Allowed: true, Queued: true, WaitDuration: time.Since(queuedAt), Release: crl.releaseFunc(key)}
	case <-ctx.Done():
		waitErr = ctx.Err()
	case <-timer.C:
		waitErr = fmt.Errorf("channel concurrency queue timeout exceeded (%v)", timeout)
	case <-crl.stopChan:
		waitErr = fmt.Errorf("rate limiter stopped")
	}

	// Leaving the queue races with a release granting us the slot; if we lost the race
	// the slot is ours and must be passed on rather than dropped.
	crl.concMu.Lock()
	if waiter.granted {
		crl.concMu.Unlock()
		crl.release(key)
	} else {
		for i, w := range state.queue {
			if w == waiter {
				state.queue = append(state.queue[:i], state.queue[i+1:]...)
				break
			}
		}
		crl.dropIfIdleLocked(key, state)
		crl.concMu.Unlock()
	}

	return ChannelConcurrencyResult{Queued: true, WaitDuration: time.Since(queuedAt), Error: waitErr, Release: noopRelease}
}

func (crl *ChannelRateLimiter) releaseFunc(key string) func() {
	var once sync.Once
	return func() {
		once.Do(func() { crl.release(key) })
	}
}

func (crl *ChannelRateLimiter) release(key string) {
	// Re-read the limit before handing the slot on, outside concMu so the lookup's own
	// locking never nests inside it. The state cannot be dropped meanwhile: this caller
	// still holds a slot on it.
	crl.concMu.Lock()
	state := crl.concurrency[key]
	lookup := crl.concLimitLookup
	crl.concMu.Unlock()
	if state == nil {
		return
	}
	limit, exists, synced := 0, false, false
	if lookup != nil && state.channelID != "" {
		limit, exists = lookup(state.pool, state.channelID)
		synced = true
	}

	crl.concMu.Lock()
	defer crl.concMu.Unlock()
	if state.inFlight > 0 {
		state.inFlight--
	}
	if synced {
		crl.applyLimitLocked(state, limit, exists)
	} else {
		crl.grantWaitersLocked(state)
	}
	crl.dropIfIdleLocked(key, state)
}

// applyLimitLocked brings a channel's state in line with its current config. Caller
// holds concMu.
func (crl *ChannelRateLimiter) applyLimitLocked(state *concurrencyState, limit int, exists bool) {
	if !exists {
		// Deleted: turn waiters away rather than send them to a channel that is gone.
		// Holders keep their slots until they finish.
		for _, waiter := range state.queue {
			waiter.err = fmt.Errorf("channel deleted while waiting for a concurrency slot")
			close(waiter.ready)
		}
		state.queue = nil
		return
	}
	if limit <= 0 {
		limit = math.MaxInt // limit disabled: everyone waiting may go
	}
	state.limit = limit
	crl.grantWaitersLocked(state)
}

// SetConcurrencyLimitLookup connects the limiter to the live channel config
func (crl *ChannelRateLimiter) SetConcurrencyLimitLookup(lookup ConcurrencyLimitLookup) {
	crl.concMu.Lock()
	defer crl.concMu.Unlock()
	crl.concLimitLookup = lookup
}

// syncConcurrencyLimits applies config changes to every tracked channel. It catches the
// cases release alone would miss: waiters on a channel whose limit was raised, disabled
// or deleted while nothing on it finished.
func (crl *ChannelRateLimiter) syncConcurrencyLimits() {
	type target struct {
		key   string
		state *concurrencyState
	}
	crl.concMu.Lock()
	lookup := crl.concLimitLookup
	targets := make([]target, 0, len(crl.concurrency))
	for key, state := range crl.concurrency {
		if state.channelID != "" {
			targets = append(targets, target{key, state})
		}
	}
	crl.concMu.Unlock()
	if lookup == nil {
		return
	}

	for _, t := range targets {
		limit, exists := lookup(t.state.pool, t.state.channelID)
		crl.concMu.Lock()
		// Skip state dropped (and possibly recreated) since the snapshot
		if crl.concurrency[t.key] == t.state {
			crl.applyLimitLocked(t.state, limit, exists)
			crl.dropIfIdleLocked(t.key, t.state)
		}
		crl.concMu.Unlock()
	}
}

func (crl *ChannelRateLimiter) concurrencySyncLoop() {
	ticker := time.NewTicker(concurrencySyncInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ticker.C:
			crl.syncConcurrencyLimits()
		case <-crl.stopChan:
			return
		}
	}
}

// grantWaitersLocked hands free slots to waiters in arrival order. Caller holds concMu.
func (crl *ChannelRateLimiter) grantWaitersLocked(state *concurrencyState) {
	for state.inFlight < state.limit && len(state.queue) > 0 {
		waiter := state.queue[0]
		state.queue = state.queue[1:]
		state.inFlight++
		waiter.granted = true
		close(waiter.ready)
	}
}

// dropIfIdleLocked forgets channels with nothing in flight, so state never accumulates
// for deleted channels. Caller holds concMu.
func (crl *ChannelRateLimiter) dropIfIdleLocked(key string, state *concurrencyState) {
	if state.inFlight == 0 && len(state.queue) == 0 {
		delete(crl.concurrency, key)
	}
}

// GetConcurrencyStatus reports the channel's in-flight and waiting request counts
func (crl *ChannelRateLimiter) GetConcurrencyStatus(upstream *config.UpstreamConfig, pool string) ChannelConcurrencyStatus {
	if crl == nil || upstream == nil {
		return ChannelConcurrencyStatus{}
	}
	crl.concMu.Lock()
	defer crl.concMu.Unlock()

	state := crl.concurrency[concurrencyKey(upstream, pool)]
	if state == nil {
		return ChannelConcurrencyStatus{}
	}
	return ChannelConcurrencyStatus{InFlight: state.inFlight, Queued: len(state.queue)}
}
