package session

import (
	"sync"
	"time"
)

type TraceAffinity struct {
	ChannelIndex int
	LastUsedAt   time.Time
}

type TraceAffinityManager struct {
	mu       sync.RWMutex
	affinity map[string]*TraceAffinity // key: user_id
	ttl      time.Duration
	stopCh   chan struct{}
}

func NewTraceAffinityManager() *TraceAffinityManager {
	mgr := &TraceAffinityManager{
		affinity: make(map[string]*TraceAffinity),
		ttl:      30 * time.Minute,
		stopCh:   make(chan struct{}),
	}

	go mgr.cleanupLoop()

	return mgr
}

func NewTraceAffinityManagerWithTTL(ttl time.Duration) *TraceAffinityManager {
	if ttl <= 0 {
		ttl = 30 * time.Minute
	}

	mgr := &TraceAffinityManager{
		affinity: make(map[string]*TraceAffinity),
		ttl:      ttl,
		stopCh:   make(chan struct{}),
	}

	go mgr.cleanupLoop()

	return mgr
}

func (m *TraceAffinityManager) GetPreferredChannel(userID string) (int, bool) {
	if userID == "" {
		return -1, false
	}

	m.mu.RLock()
	defer m.mu.RUnlock()

	affinity, exists := m.affinity[userID]
	if !exists {
		return -1, false
	}

	if time.Since(affinity.LastUsedAt) > m.ttl {
		return -1, false
	}

	return affinity.ChannelIndex, true
}

func (m *TraceAffinityManager) SetPreferredChannel(userID string, channelIndex int) {
	if userID == "" {
		return
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	m.affinity[userID] = &TraceAffinity{
		ChannelIndex: channelIndex,
		LastUsedAt:   time.Now(),
	}
}

func (m *TraceAffinityManager) UpdateLastUsed(userID string) {
	if userID == "" {
		return
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	if affinity, exists := m.affinity[userID]; exists {
		affinity.LastUsedAt = time.Now()
	}
}

func (m *TraceAffinityManager) Remove(userID string) {
	m.mu.Lock()
	defer m.mu.Unlock()

	delete(m.affinity, userID)
}

func (m *TraceAffinityManager) RemoveByChannel(channelIndex int) {
	m.mu.Lock()
	defer m.mu.Unlock()

	for userID, affinity := range m.affinity {
		if affinity.ChannelIndex == channelIndex {
			delete(m.affinity, userID)
		}
	}
}

func (m *TraceAffinityManager) Cleanup() int {
	m.mu.Lock()
	defer m.mu.Unlock()

	now := time.Now()
	cleaned := 0

	for userID, affinity := range m.affinity {
		if now.Sub(affinity.LastUsedAt) > m.ttl {
			delete(m.affinity, userID)
			cleaned++
		}
	}

	return cleaned
}

func (m *TraceAffinityManager) cleanupLoop() {
	ticker := time.NewTicker(5 * time.Minute)
	defer ticker.Stop()

	for {
		select {
		case <-ticker.C:
			m.Cleanup()
		case <-m.stopCh:
			return
		}
	}
}

func (m *TraceAffinityManager) Stop() {
	close(m.stopCh)
}

func (m *TraceAffinityManager) Size() int {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return len(m.affinity)
}

func (m *TraceAffinityManager) GetTTL() time.Duration {
	return m.ttl
}

func (m *TraceAffinityManager) GetAll() map[string]TraceAffinity {
	m.mu.RLock()
	defer m.mu.RUnlock()

	result := make(map[string]TraceAffinity, len(m.affinity))
	for userID, affinity := range m.affinity {
		result[userID] = *affinity
	}
	return result
}
