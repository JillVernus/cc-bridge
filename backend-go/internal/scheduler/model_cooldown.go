package scheduler

import (
	"sort"
	"strings"
	"sync"
	"time"
)

// ModelCooldown remembers channels that recently answered with a model other than the one
// they were asked for, so composite routing can skip them for a while instead of paying a
// wasted upstream round trip on every request.
//
// State is deliberately in memory, like FailoverTracker's counters: it is a sub-hour timer,
// not durable runtime state. A restart clears it, which simply means the next request
// probes the channel again — consistent with the self-healing this is for.
//
// Entries are keyed by channel *and* model because substitution is decided per model. A
// channel serving one model badly may serve another correctly, and excluding the healthy
// one would cost a channel for nothing.
type ModelCooldown struct {
	mu      sync.RWMutex
	entries map[cooldownKey]time.Time
}

type cooldownKey struct {
	channelID string
	model     string
}

// ModelCooldownEntry is one cooling pair, as reported to the admin API.
type ModelCooldownEntry struct {
	ChannelID string    `json:"channelId"`
	Model     string    `json:"model"`
	Until     time.Time `json:"until"`
	// RemainingSeconds is rounded up, so a pair with any time left never reads as 0.
	RemainingSeconds int `json:"remainingSeconds"`
}

func NewModelCooldown() *ModelCooldown {
	return &ModelCooldown{entries: make(map[cooldownKey]time.Time)}
}

func makeCooldownKey(channelID, model string) (cooldownKey, bool) {
	id := strings.TrimSpace(channelID)
	if id == "" {
		return cooldownKey{}, false
	}
	return cooldownKey{channelID: id, model: strings.ToLower(strings.TrimSpace(model))}, true
}

// Record puts a pair into cooldown for d. A non-positive duration records nothing, which
// is how the feature stays off at its default of zero.
func (m *ModelCooldown) Record(channelID, model string, d time.Duration) {
	if m == nil || d <= 0 {
		return
	}
	key, ok := makeCooldownKey(channelID, model)
	if !ok {
		return
	}

	m.mu.Lock()
	defer m.mu.Unlock()
	until := time.Now().Add(d)
	// Never shorten an existing cooldown: a later, smaller T should not undo a longer one
	// already in flight.
	if existing, found := m.entries[key]; found && existing.After(until) {
		return
	}
	m.entries[key] = until
}

// Cooling reports whether a pair is currently being routed around.
func (m *ModelCooldown) Cooling(channelID, model string) bool {
	if m == nil {
		return false
	}
	key, ok := makeCooldownKey(channelID, model)
	if !ok {
		return false
	}

	m.mu.RLock()
	until, found := m.entries[key]
	m.mu.RUnlock()
	if !found {
		return false
	}
	if time.Now().Before(until) {
		return true
	}

	// Lapsed: drop it here rather than growing the map until something else sweeps.
	m.mu.Lock()
	if current, still := m.entries[key]; still && !time.Now().Before(current) {
		delete(m.entries, key)
	}
	m.mu.Unlock()
	return false
}

// Active returns the pairs still cooling, soonest to lapse first, and drops any that have
// expired. Ordering is stable so the admin view does not reshuffle between polls.
func (m *ModelCooldown) Active() []ModelCooldownEntry {
	if m == nil {
		return nil
	}

	now := time.Now()
	m.mu.Lock()
	defer m.mu.Unlock()

	entries := make([]ModelCooldownEntry, 0, len(m.entries))
	for key, until := range m.entries {
		if !now.Before(until) {
			delete(m.entries, key)
			continue
		}
		entries = append(entries, ModelCooldownEntry{
			ChannelID:        key.channelID,
			Model:            key.model,
			Until:            until,
			RemainingSeconds: int(until.Sub(now).Round(time.Second) / time.Second),
		})
	}

	sort.Slice(entries, func(i, j int) bool {
		if entries[i].Until.Equal(entries[j].Until) {
			if entries[i].ChannelID == entries[j].ChannelID {
				return entries[i].Model < entries[j].Model
			}
			return entries[i].ChannelID < entries[j].ChannelID
		}
		return entries[i].Until.Before(entries[j].Until)
	})
	return entries
}

// Clear resumes cooling pairs immediately and reports how many it released. An empty model
// clears every model on that channel; an empty channel clears everything. Admins reach for
// this when they know an upstream has recovered before its cooldown lapses.
func (m *ModelCooldown) Clear(channelID, model string) int {
	if m == nil {
		return 0
	}

	id := strings.TrimSpace(channelID)
	wantModel := strings.ToLower(strings.TrimSpace(model))

	m.mu.Lock()
	defer m.mu.Unlock()

	cleared := 0
	for key := range m.entries {
		if id != "" && key.channelID != id {
			continue
		}
		if wantModel != "" && key.model != wantModel {
			continue
		}
		delete(m.entries, key)
		cleared++
	}
	return cleared
}
