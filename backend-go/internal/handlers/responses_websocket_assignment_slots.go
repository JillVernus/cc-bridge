package handlers

import (
	"context"
	"sync"

	"github.com/JillVernus/cc-bridge/internal/config"
	"github.com/JillVernus/cc-bridge/internal/middleware"
	"github.com/tidwall/gjson"
)

// Slots belong to response turns, not idle WebSocket connections.
type responsesWebSocketAssignmentSlots struct {
	ctx      context.Context
	cancel   context.CancelFunc
	limiter  *middleware.ChannelRateLimiter
	upstream *config.UpstreamConfig
	mu       sync.Mutex
	pending  []func()
}

func (s *responsesWebSocketAssignmentSlots) acquire(payload []byte) error {
	if s == nil || gjson.GetBytes(payload, "type").String() != "response.create" {
		return nil
	}
	slot := s.limiter.AcquireConcurrency(s.ctx, s.upstream, "responses")
	if !slot.Allowed {
		return slot.Error
	}
	if s.limiter != nil && s.upstream.RateLimitRpm > 0 {
		rate := s.limiter.Acquire(s.ctx, s.upstream, "responses")
		if !rate.Allowed {
			slot.Release()
			return rate.Error
		}
	}
	s.mu.Lock()
	if err := s.ctx.Err(); err != nil {
		s.mu.Unlock()
		slot.Release()
		return err
	}
	s.pending = append(s.pending, slot.Release)
	s.mu.Unlock()
	return nil
}

func (s *responsesWebSocketAssignmentSlots) release() {
	if s == nil {
		return
	}
	s.mu.Lock()
	var release func()
	if len(s.pending) > 0 {
		release = s.pending[0]
		s.pending = s.pending[1:]
	}
	s.mu.Unlock()
	if release != nil {
		release()
	}
}

func (s *responsesWebSocketAssignmentSlots) observe(payload []byte) {
	if s == nil {
		return
	}
	switch gjson.GetBytes(payload, "type").String() {
	case "response.completed", "response.done", "response.failed", "response.incomplete", "error":
		s.release()
	}
}

func (s *responsesWebSocketAssignmentSlots) close() {
	s.cancel()
	s.mu.Lock()
	pending := s.pending
	s.pending = nil
	s.mu.Unlock()
	for _, release := range pending {
		release()
	}
}
