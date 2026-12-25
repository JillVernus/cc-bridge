package metrics

import (
	"log"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
)

type RequestRecord struct {
	Timestamp time.Time
	Success   bool
}

type RecentCall struct {
	Success           bool      `json:"success"`
	StatusCode        int       `json:"statusCode,omitempty"`
	Timestamp         time.Time `json:"timestamp,omitempty"`
	Model             string    `json:"model,omitempty"`
	ChannelName       string    `json:"channelName,omitempty"`
	RoutedChannelName string    `json:"routedChannelName,omitempty"`
}

type ChannelMetrics struct {
	ChannelIndex        int          `json:"channelIndex"`
	ChannelID           string       `json:"channelId,omitempty"`
	RequestCount        int64        `json:"requestCount"`
	SuccessCount        int64        `json:"successCount"`
	FailureCount        int64        `json:"failureCount"`
	ConsecutiveFailures int64        `json:"consecutiveFailures"`
	LastSuccessAt       *time.Time   `json:"lastSuccessAt,omitempty"`
	LastFailureAt       *time.Time   `json:"lastFailureAt,omitempty"`
	CircuitBrokenAt     *time.Time   `json:"circuitBrokenAt,omitempty"`
	RecentCalls         []RecentCall `json:"recentCalls,omitempty"`
	recentResults       []bool       // true=success, false=failure
	requestHistory      []RequestRecord
	boundChannelName    string
	boundChannelID      string
}

type TimeWindowStats struct {
	RequestCount int64   `json:"requestCount"`
	SuccessCount int64   `json:"successCount"`
	FailureCount int64   `json:"failureCount"`
	SuccessRate  float64 `json:"successRate"`
}

// ChannelIdentityExpectation describes expected channel identity at a given index.
type ChannelIdentityExpectation struct {
	ChannelIndex int
	ChannelID    string
	ChannelName  string
}

type MetricsManager struct {
	mu                  sync.RWMutex
	metrics             map[int]*ChannelMetrics    // runtime view keyed by channelIndex
	metricsByIdentity   map[string]*ChannelMetrics // primary storage keyed by channel UID (fallback: legacy index key)
	windowSize          int
	failureThreshold    float64
	circuitRecoveryTime time.Duration
	stopCh              chan struct{}
}

const recentCallsLimit = 20
const legacyIndexIdentityPrefix = "__idx__:"

func NewMetricsManager() *MetricsManager {
	m := &MetricsManager{
		metrics:             make(map[int]*ChannelMetrics),
		metricsByIdentity:   make(map[string]*ChannelMetrics),
		windowSize:          10,
		failureThreshold:    0.5,
		circuitRecoveryTime: 15 * time.Minute,
		stopCh:              make(chan struct{}),
	}
	go m.cleanupCircuitBreakers()
	return m
}

func NewMetricsManagerWithConfig(windowSize int, failureThreshold float64) *MetricsManager {
	if windowSize <= 0 {
		windowSize = 10
	}
	if failureThreshold <= 0 || failureThreshold > 1 {
		failureThreshold = 0.5
	}
	m := &MetricsManager{
		metrics:             make(map[int]*ChannelMetrics),
		metricsByIdentity:   make(map[string]*ChannelMetrics),
		windowSize:          windowSize,
		failureThreshold:    failureThreshold,
		circuitRecoveryTime: 15 * time.Minute,
		stopCh:              make(chan struct{}),
	}
	go m.cleanupCircuitBreakers()
	return m
}

func legacyIdentityKey(channelIndex int) string {
	return legacyIndexIdentityPrefix + strconv.Itoa(channelIndex)
}

func identityKey(channelIndex int, channelID string) string {
	normalizedID := strings.TrimSpace(channelID)
	if normalizedID != "" {
		return normalizedID
	}
	return legacyIdentityKey(channelIndex)
}

func (m *MetricsManager) getOrCreateByIdentityLocked(channelIndex int, channelID, channelName string) *ChannelMetrics {
	key := identityKey(channelIndex, channelID)
	normalizedID := strings.TrimSpace(channelID)
	normalizedName := strings.TrimSpace(channelName)

	metrics, exists := m.metricsByIdentity[key]
	if !exists && normalizedID != "" {
		// Migrate legacy index-keyed bucket to stable UID key once identity is available.
		legacyKey := legacyIdentityKey(channelIndex)
		if legacy, ok := m.metricsByIdentity[legacyKey]; ok {
			legacyBoundID := strings.TrimSpace(legacy.boundChannelID)
			// Guard against stale legacy aliases from previous index reuse.
			// Only migrate when legacy bucket is unbound or already bound to the same UID.
			if legacyBoundID == "" || legacyBoundID == normalizedID {
				delete(m.metricsByIdentity, legacyKey)
				m.metricsByIdentity[key] = legacy
				metrics = legacy
				exists = true
			}
		}
	}
	if !exists {
		metrics = &ChannelMetrics{
			ChannelIndex:  channelIndex,
			recentResults: make([]bool, 0, m.windowSize),
			RecentCalls:   make([]RecentCall, 0, recentCallsLimit),
		}
		m.metricsByIdentity[key] = metrics
	}

	previousIndex := metrics.ChannelIndex
	if previousIndex != channelIndex {
		if bound, ok := m.metrics[previousIndex]; ok && bound == metrics {
			delete(m.metrics, previousIndex)
		}
	}
	metrics.ChannelIndex = channelIndex
	if normalizedID != "" {
		metrics.boundChannelID = normalizedID
	}
	if normalizedName != "" {
		metrics.boundChannelName = normalizedName
	}
	m.metrics[channelIndex] = metrics
	return metrics
}

func (m *MetricsManager) getByIdentityLocked(channelIndex int, channelID string) *ChannelMetrics {
	if metrics, exists := m.metrics[channelIndex]; exists {
		if channelID == "" || strings.TrimSpace(metrics.boundChannelID) == strings.TrimSpace(channelID) {
			return metrics
		}
	}
	key := identityKey(channelIndex, channelID)
	if metrics, exists := m.metricsByIdentity[key]; exists {
		return metrics
	}
	if channelID != "" {
		if metrics, exists := m.metricsByIdentity[strings.TrimSpace(channelID)]; exists {
			return metrics
		}
	}
	return nil
}

func (m *MetricsManager) getOrCreate(channelIndex int) *ChannelMetrics {
	return m.getOrCreateByIdentityLocked(channelIndex, "", "")
}

func (m *MetricsManager) RecordSuccess(channelIndex int) {
	m.RecordSuccessWithStatus(channelIndex, 0)
}

func (m *MetricsManager) RecordSuccessWithStatus(channelIndex int, statusCode int) {
	m.RecordSuccessWithStatusDetail(channelIndex, statusCode, "", "")
}

func (m *MetricsManager) RecordSuccessWithStatusDetail(channelIndex int, statusCode int, model, channelName string, routedChannelName ...string) {
	m.RecordSuccessWithStatusDetailByIdentity(channelIndex, "", statusCode, model, channelName, routedChannelName...)
}

// RecordSuccessWithStatusDetailByIdentity records success using stable channel identity.
func (m *MetricsManager) RecordSuccessWithStatusDetailByIdentity(channelIndex int, channelID string, statusCode int, model, channelName string, routedChannelName ...string) {
	m.mu.Lock()
	defer m.mu.Unlock()

	metrics := m.getOrCreateByIdentityLocked(channelIndex, channelID, channelName)
	metrics.RequestCount++
	metrics.SuccessCount++
	metrics.ConsecutiveFailures = 0

	now := time.Now()
	metrics.LastSuccessAt = &now

	if metrics.CircuitBrokenAt != nil {
		metrics.CircuitBrokenAt = nil
		log.Printf("✅ channel [%d] textstatus", channelIndex)
	}

	m.appendToWindow(metrics, true)

	m.appendToHistory(metrics, now, true)

	routed := ""
	if len(routedChannelName) > 0 {
		routed = routedChannelName[0]
	}
	m.appendRecentCall(metrics, true, statusCode, model, channelName, routed)
}

func (m *MetricsManager) RecordFailure(channelIndex int) {
	m.RecordFailureWithStatus(channelIndex, 0)
}

func (m *MetricsManager) RecordFailureWithStatus(channelIndex int, statusCode int) {
	m.RecordFailureWithStatusDetail(channelIndex, statusCode, "", "")
}

func (m *MetricsManager) RecordFailureWithStatusDetail(channelIndex int, statusCode int, model, channelName string, routedChannelName ...string) {
	m.RecordFailureWithStatusDetailByIdentity(channelIndex, "", statusCode, model, channelName, routedChannelName...)
}

// RecordFailureWithStatusDetailByIdentity records failure using stable channel identity.
func (m *MetricsManager) RecordFailureWithStatusDetailByIdentity(channelIndex int, channelID string, statusCode int, model, channelName string, routedChannelName ...string) {
	m.mu.Lock()
	defer m.mu.Unlock()

	metrics := m.getOrCreateByIdentityLocked(channelIndex, channelID, channelName)
	metrics.RequestCount++
	metrics.FailureCount++
	metrics.ConsecutiveFailures++

	now := time.Now()
	metrics.LastFailureAt = &now

	if !isRequestFaultStatus(statusCode) {
		m.appendToWindow(metrics, false)

		if metrics.CircuitBrokenAt == nil && m.isCircuitBroken(metrics) {
			metrics.CircuitBrokenAt = &now
			log.Printf("⚡ channel [%d] textstatus（text: %.1f%%）", channelIndex, m.calculateFailureRateInternal(metrics)*100)
		}
	}

	m.appendToHistory(metrics, now, false)

	routed := ""
	if len(routedChannelName) > 0 {
		routed = routedChannelName[0]
	}
	m.appendRecentCall(metrics, false, statusCode, model, channelName, routed)
}

func (m *MetricsManager) ReconcileChannelIdentity(channelIndex int, expectedChannelID, expectedChannelName string) {
	// Keep backward compatibility for single-index reconcile callers (tests/legacy paths):
	// preserve existing index view expectations and only override the target index.
	m.mu.RLock()
	expectations := make([]ChannelIdentityExpectation, 0, len(m.metrics)+1)
	expectations = append(expectations, ChannelIdentityExpectation{
		ChannelIndex: channelIndex,
		ChannelID:    expectedChannelID,
		ChannelName:  expectedChannelName,
	})
	for idx, metrics := range m.metrics {
		if idx == channelIndex || metrics == nil {
			continue
		}
		channelName := strings.TrimSpace(metrics.boundChannelName)
		if channelName == "" {
			channelName = inferRecentChannelName(metrics.RecentCalls)
		}
		expectations = append(expectations, ChannelIdentityExpectation{
			ChannelIndex: idx,
			ChannelID:    strings.TrimSpace(metrics.boundChannelID),
			ChannelName:  channelName,
		})
	}
	m.mu.RUnlock()

	m.ReconcileChannelIdentities(expectations)
}

// ReconcileChannelIdentities performs a batch remap by stable channel identity.
// It preserves existing metrics on reorder/insert by remapping old index buckets
// to their new indices via channel ID first, then channel name fallback.
func (m *MetricsManager) ReconcileChannelIdentities(expected []ChannelIdentityExpectation) {
	if len(expected) == 0 {
		return
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	existingByID := make(map[string]*ChannelMetrics, len(m.metricsByIdentity))
	existingByName := make(map[string][]*ChannelMetrics, len(m.metricsByIdentity))
	pointerKey := make(map[*ChannelMetrics]string, len(m.metricsByIdentity))
	for key, metrics := range m.metricsByIdentity {
		if metrics == nil || key == "" {
			continue
		}
		pointerKey[metrics] = key
		channelID := strings.TrimSpace(metrics.boundChannelID)
		if channelID != "" {
			if _, exists := existingByID[channelID]; !exists {
				existingByID[channelID] = metrics
			}
		}

		channelName := strings.TrimSpace(metrics.boundChannelName)
		if channelName == "" {
			channelName = inferRecentChannelName(metrics.RecentCalls)
		}
		normalizedName := strings.ToLower(strings.TrimSpace(channelName))
		if normalizedName != "" {
			existingByName[normalizedName] = append(existingByName[normalizedName], metrics)
		}
	}

	assigned := make(map[*ChannelMetrics]bool, len(m.metricsByIdentity))
	indexView := make(map[int]*ChannelMetrics, len(expected))
	nextIdentity := make(map[string]*ChannelMetrics, len(expected))
	remappedByID := 0
	remappedByName := 0
	reboundLegacy := 0

	for _, exp := range expected {
		channelIndex := exp.ChannelIndex
		expectedID := strings.TrimSpace(exp.ChannelID)
		expectedName := strings.TrimSpace(exp.ChannelName)

		var candidate *ChannelMetrics
		candidateKey := ""

		// Fast path: existing index binding already matches expected identity.
		if current := m.metrics[channelIndex]; current != nil && !assigned[current] {
			currentID := strings.TrimSpace(current.boundChannelID)
			if expectedID != "" && currentID != "" && currentID == expectedID {
				candidate = current
				candidateKey = pointerKey[current]
			} else if expectedID == "" {
				currentName := strings.TrimSpace(current.boundChannelName)
				if currentName == "" {
					currentName = inferRecentChannelName(current.RecentCalls)
				}
				if strings.EqualFold(currentName, expectedName) {
					candidate = current
					candidateKey = pointerKey[current]
				}
			}
		}

		// Primary remap: stable channel ID.
		if candidate == nil && expectedID != "" {
			if byID, ok := m.metricsByIdentity[expectedID]; ok && !assigned[byID] {
				candidate = byID
				candidateKey = expectedID
				remappedByID++
			} else if byID, ok := existingByID[expectedID]; ok && !assigned[byID] {
				candidate = byID
				candidateKey = pointerKey[byID]
				remappedByID++
			}
		}

		// Secondary remap: unique name fallback (legacy/no-id buckets).
		if candidate == nil && expectedName != "" {
			normalizedName := strings.ToLower(expectedName)
			for _, byName := range existingByName[normalizedName] {
				if assigned[byName] {
					continue
				}
				candidate = byName
				candidateKey = pointerKey[byName]
				remappedByName++
				break
			}
		}

		// Legacy index-key fallback (only for channels without stable ID).
		if candidate == nil && expectedID == "" {
			legacyKey := legacyIdentityKey(channelIndex)
			if legacy, ok := m.metricsByIdentity[legacyKey]; ok && !assigned[legacy] {
				candidate = legacy
				candidateKey = legacyKey
			}
		}

		// No historical metrics for this channel yet.
		if candidate == nil {
			continue
		}

		candidate.ChannelIndex = channelIndex
		if expectedID != "" {
			candidate.boundChannelID = expectedID
		}
		if expectedName != "" {
			candidate.boundChannelName = expectedName
		}

		if expectedID != "" {
			if candidateKey != "" && candidateKey != expectedID {
				reboundLegacy++
			}
			nextIdentity[expectedID] = candidate
		} else {
			nextIdentity[legacyIdentityKey(channelIndex)] = candidate
		}

		indexView[channelIndex] = candidate
		assigned[candidate] = true
	}

	m.metrics = indexView
	m.metricsByIdentity = nextIdentity

	if remappedByID > 0 || remappedByName > 0 || reboundLegacy > 0 {
		log.Printf(
			"🔁 Rebuilt channel mappings (by channelID: %d, by channelName: %d, rebound: %d)",
			remappedByID,
			remappedByName,
			reboundLegacy,
		)
	}
}

// isRequestFaultStatus reports whether a failure was caused by the request or by its client leaving.
// It says nothing about the channel, so one user's bad requests must not take it from the others.
func isRequestFaultStatus(statusCode int) bool {
	switch statusCode {
	case http.StatusBadRequest, http.StatusRequestEntityTooLarge, http.StatusUnprocessableEntity, 499:
		return true
	default:
		return false
	}
}

func (m *MetricsManager) isCircuitBroken(metrics *ChannelMetrics) bool {
	minRequests := m.windowSize / 2
	if len(metrics.recentResults) < minRequests {
		return false
	}
	return m.calculateFailureRateInternal(metrics) >= m.failureThreshold
}

func (m *MetricsManager) calculateFailureRateInternal(metrics *ChannelMetrics) float64 {
	if len(metrics.recentResults) == 0 {
		return 0
	}
	failures := 0
	for _, success := range metrics.recentResults {
		if !success {
			failures++
		}
	}
	return float64(failures) / float64(len(metrics.recentResults))
}

func (m *MetricsManager) appendToWindow(metrics *ChannelMetrics, success bool) {
	metrics.recentResults = append(metrics.recentResults, success)
	if len(metrics.recentResults) > m.windowSize {
		metrics.recentResults = metrics.recentResults[1:]
	}
}

func (m *MetricsManager) appendToHistory(metrics *ChannelMetrics, timestamp time.Time, success bool) {
	metrics.requestHistory = append(metrics.requestHistory, RequestRecord{
		Timestamp: timestamp,
		Success:   success,
	})

	cutoff := time.Now().Add(-24 * time.Hour)
	newStart := 0
	for i, record := range metrics.requestHistory {
		if record.Timestamp.After(cutoff) {
			newStart = i
			break
		}
	}
	if newStart > 0 {
		metrics.requestHistory = metrics.requestHistory[newStart:]
	}
}

func (m *MetricsManager) appendRecentCall(metrics *ChannelMetrics, success bool, statusCode int, model, channelName, routedChannelName string) {
	if statusCode < 0 {
		statusCode = 0
	}
	normalizedChannelName := strings.TrimSpace(channelName)
	normalizedRoutedChannelName := strings.TrimSpace(routedChannelName)
	if strings.EqualFold(normalizedChannelName, normalizedRoutedChannelName) {
		normalizedRoutedChannelName = ""
	}
	if normalizedChannelName != "" {
		metrics.boundChannelName = normalizedChannelName
	}
	metrics.RecentCalls = append(metrics.RecentCalls, RecentCall{
		Success:           success,
		StatusCode:        statusCode,
		Timestamp:         time.Now(),
		Model:             model,
		ChannelName:       normalizedChannelName,
		RoutedChannelName: normalizedRoutedChannelName,
	})
	if len(metrics.RecentCalls) > recentCallsLimit {
		metrics.RecentCalls = metrics.RecentCalls[len(metrics.RecentCalls)-recentCallsLimit:]
	}
}

// SeedRecentCalls seeds recent calls for a channel (used for startup restore).
// This only restores visualization data and does not change scheduler counters.
func (m *MetricsManager) SeedRecentCalls(channelIndex int, calls []RecentCall) {
	m.SeedRecentCallsByIdentity(channelIndex, "", "", calls)
}

// SeedRecentCallsByIdentity seeds recent calls with stable channel identity.
func (m *MetricsManager) SeedRecentCallsByIdentity(channelIndex int, channelID, channelName string, calls []RecentCall) {
	m.mu.Lock()
	defer m.mu.Unlock()

	metrics := m.getOrCreateByIdentityLocked(channelIndex, channelID, channelName)

	if len(calls) == 0 {
		metrics.RecentCalls = make([]RecentCall, 0, recentCallsLimit)
		if strings.TrimSpace(channelName) != "" {
			metrics.boundChannelName = strings.TrimSpace(channelName)
		}
		metrics.boundChannelID = strings.TrimSpace(channelID)
		return
	}
	if len(calls) > recentCallsLimit {
		calls = calls[len(calls)-recentCallsLimit:]
	}

	seeded := make([]RecentCall, len(calls))
	copy(seeded, calls)
	for i := range seeded {
		if seeded[i].StatusCode < 0 {
			seeded[i].StatusCode = 0
		}
		seeded[i].ChannelName = strings.TrimSpace(seeded[i].ChannelName)
		seeded[i].RoutedChannelName = strings.TrimSpace(seeded[i].RoutedChannelName)
		if strings.EqualFold(seeded[i].ChannelName, seeded[i].RoutedChannelName) {
			seeded[i].RoutedChannelName = ""
		}
	}
	metrics.RecentCalls = seeded
	if strings.TrimSpace(channelName) != "" {
		metrics.boundChannelName = strings.TrimSpace(channelName)
	} else {
		metrics.boundChannelName = inferRecentChannelName(seeded)
	}
	metrics.boundChannelID = strings.TrimSpace(channelID)
}

func inferRecentChannelName(calls []RecentCall) string {
	for i := len(calls) - 1; i >= 0; i-- {
		channelName := strings.TrimSpace(calls[i].ChannelName)
		if channelName != "" {
			return channelName
		}
	}
	return ""
}

func (m *MetricsManager) GetTimeWindowStats(channelIndex int, duration time.Duration) TimeWindowStats {
	m.mu.RLock()
	defer m.mu.RUnlock()

	metrics, exists := m.metrics[channelIndex]
	if !exists {
		return TimeWindowStats{SuccessRate: 100}
	}

	cutoff := time.Now().Add(-duration)
	var requestCount, successCount, failureCount int64

	for _, record := range metrics.requestHistory {
		if record.Timestamp.After(cutoff) {
			requestCount++
			if record.Success {
				successCount++
			} else {
				failureCount++
			}
		}
	}

	successRate := float64(100)
	if requestCount > 0 {
		successRate = float64(successCount) / float64(requestCount) * 100
	}

	return TimeWindowStats{
		RequestCount: requestCount,
		SuccessCount: successCount,
		FailureCount: failureCount,
		SuccessRate:  successRate,
	}
}

func (m *MetricsManager) GetAllTimeWindowStats(channelIndex int) map[string]TimeWindowStats {
	return map[string]TimeWindowStats{
		"15m": m.GetTimeWindowStats(channelIndex, 15*time.Minute),
		"1h":  m.GetTimeWindowStats(channelIndex, 1*time.Hour),
		"6h":  m.GetTimeWindowStats(channelIndex, 6*time.Hour),
		"24h": m.GetTimeWindowStats(channelIndex, 24*time.Hour),
	}
}

func (m *MetricsManager) GetMetrics(channelIndex int) *ChannelMetrics {
	m.mu.RLock()
	defer m.mu.RUnlock()

	if metrics, exists := m.metrics[channelIndex]; exists {
		recentCalls := make([]RecentCall, len(metrics.RecentCalls))
		copy(recentCalls, metrics.RecentCalls)
		return &ChannelMetrics{
			ChannelIndex:        metrics.ChannelIndex,
			ChannelID:           strings.TrimSpace(metrics.boundChannelID),
			RequestCount:        metrics.RequestCount,
			SuccessCount:        metrics.SuccessCount,
			FailureCount:        metrics.FailureCount,
			ConsecutiveFailures: metrics.ConsecutiveFailures,
			LastSuccessAt:       metrics.LastSuccessAt,
			LastFailureAt:       metrics.LastFailureAt,
			CircuitBrokenAt:     metrics.CircuitBrokenAt,
			RecentCalls:         recentCalls,
		}
	}
	return nil
}

func (m *MetricsManager) GetAllMetrics() []*ChannelMetrics {
	m.mu.RLock()
	defer m.mu.RUnlock()

	result := make([]*ChannelMetrics, 0, len(m.metrics))
	for _, metrics := range m.metrics {
		recentCalls := make([]RecentCall, len(metrics.RecentCalls))
		copy(recentCalls, metrics.RecentCalls)
		result = append(result, &ChannelMetrics{
			ChannelIndex:        metrics.ChannelIndex,
			ChannelID:           strings.TrimSpace(metrics.boundChannelID),
			RequestCount:        metrics.RequestCount,
			SuccessCount:        metrics.SuccessCount,
			FailureCount:        metrics.FailureCount,
			ConsecutiveFailures: metrics.ConsecutiveFailures,
			LastSuccessAt:       metrics.LastSuccessAt,
			LastFailureAt:       metrics.LastFailureAt,
			CircuitBrokenAt:     metrics.CircuitBrokenAt,
			RecentCalls:         recentCalls,
		})
	}
	return result
}

func (m *MetricsManager) CalculateFailureRate(channelIndex int) float64 {
	m.mu.RLock()
	defer m.mu.RUnlock()

	metrics, exists := m.metrics[channelIndex]
	if !exists || len(metrics.recentResults) == 0 {
		return 0
	}

	failures := 0
	for _, success := range metrics.recentResults {
		if !success {
			failures++
		}
	}

	return float64(failures) / float64(len(metrics.recentResults))
}

// bindIndexLocked keeps the current index view updated for compatibility endpoints.
func (m *MetricsManager) bindIndexLocked(metrics *ChannelMetrics, channelIndex int) {
	previousIndex := metrics.ChannelIndex
	if previousIndex != channelIndex {
		if bound, ok := m.metrics[previousIndex]; ok && bound == metrics {
			delete(m.metrics, previousIndex)
		}
	}
	m.metrics[channelIndex] = metrics
	metrics.ChannelIndex = channelIndex
}

// CalculateFailureRateByIdentity calculates failure rate using stable channel identity.
func (m *MetricsManager) CalculateFailureRateByIdentity(channelIndex int, channelID string) float64 {
	m.mu.Lock()
	defer m.mu.Unlock()

	metrics := m.getByIdentityLocked(channelIndex, channelID)
	if metrics == nil || len(metrics.recentResults) == 0 {
		return 0
	}

	m.bindIndexLocked(metrics, channelIndex)

	failures := 0
	for _, success := range metrics.recentResults {
		if !success {
			failures++
		}
	}
	return float64(failures) / float64(len(metrics.recentResults))
}

func (m *MetricsManager) CalculateSuccessRate(channelIndex int) float64 {
	return 1 - m.CalculateFailureRate(channelIndex)
}

func (m *MetricsManager) IsChannelHealthy(channelIndex int) bool {
	return m.CalculateFailureRate(channelIndex) < m.failureThreshold
}

// IsChannelHealthyByIdentity reports whether the circuit breaker of a channel is closed. It does not
// look at the failure rate, so a channel is only ever skipped while its recovery timer runs.
func (m *MetricsManager) IsChannelHealthyByIdentity(channelIndex int, channelID string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()

	metrics := m.getByIdentityLocked(channelIndex, channelID)
	if metrics == nil {
		return true
	}
	m.bindIndexLocked(metrics, channelIndex)
	return metrics.CircuitBrokenAt == nil
}

func (m *MetricsManager) ShouldSuspend(channelIndex int) bool {
	m.mu.RLock()
	defer m.mu.RUnlock()

	metrics, exists := m.metrics[channelIndex]
	if !exists {
		return false
	}

	minRequests := m.windowSize / 2
	if len(metrics.recentResults) < minRequests {
		return false
	}

	return m.CalculateFailureRate(channelIndex) >= m.failureThreshold
}

func (m *MetricsManager) Reset(channelIndex int) {
	m.mu.Lock()
	defer m.mu.Unlock()

	if metrics, exists := m.metrics[channelIndex]; exists {
		metrics.ConsecutiveFailures = 0
		metrics.recentResults = make([]bool, 0, m.windowSize)
		metrics.CircuitBrokenAt = nil
		log.Printf("🔄 channel [%d] text", channelIndex)
	}
}

// ResetByIdentity resets channel metrics by stable identity.
func (m *MetricsManager) ResetByIdentity(channelIndex int, channelID string) {
	m.mu.Lock()
	defer m.mu.Unlock()

	metrics := m.getByIdentityLocked(channelIndex, channelID)
	if metrics == nil {
		return
	}
	metrics.ConsecutiveFailures = 0
	metrics.recentResults = make([]bool, 0, m.windowSize)
	metrics.CircuitBrokenAt = nil
	previousIndex := metrics.ChannelIndex
	if previousIndex != channelIndex {
		if bound, ok := m.metrics[previousIndex]; ok && bound == metrics {
			delete(m.metrics, previousIndex)
		}
	}
	metrics.ChannelIndex = channelIndex
	m.metrics[channelIndex] = metrics
	log.Printf("🔄 channel [%d] text", channelIndex)
}

func (m *MetricsManager) ResetAll() {
	m.mu.Lock()
	defer m.mu.Unlock()

	m.metrics = make(map[int]*ChannelMetrics)
	m.metricsByIdentity = make(map[string]*ChannelMetrics)
}

func (m *MetricsManager) Stop() {
	close(m.stopCh)
}

func (m *MetricsManager) cleanupCircuitBreakers() {
	ticker := time.NewTicker(1 * time.Minute)
	defer ticker.Stop()

	for {
		select {
		case <-ticker.C:
			m.recoverExpiredCircuitBreakers()
		case <-m.stopCh:
			return
		}
	}
}

func (m *MetricsManager) recoverExpiredCircuitBreakers() {
	m.mu.Lock()
	defer m.mu.Unlock()

	now := time.Now()
	for _, metrics := range m.metricsByIdentity {
		if metrics.CircuitBrokenAt != nil {
			elapsed := now.Sub(*metrics.CircuitBrokenAt)
			if elapsed > m.circuitRecoveryTime {
				metrics.ConsecutiveFailures = 0
				metrics.recentResults = make([]bool, 0, m.windowSize)
				metrics.CircuitBrokenAt = nil
				log.Printf("✅ Channel [%d] recovered (recovery time %v)", metrics.ChannelIndex, m.circuitRecoveryTime)
			}
		}
	}
}

func (m *MetricsManager) GetCircuitRecoveryTime() time.Duration {
	return m.circuitRecoveryTime
}

func (m *MetricsManager) GetFailureThreshold() float64 {
	return m.failureThreshold
}

func (m *MetricsManager) GetWindowSize() int {
	return m.windowSize
}

type MetricsResponse struct {
	ChannelIndex        int     `json:"channelIndex"`
	RequestCount        int64   `json:"requestCount"`
	SuccessCount        int64   `json:"successCount"`
	FailureCount        int64   `json:"failureCount"`
	SuccessRate         float64 `json:"successRate"`
	ErrorRate           float64 `json:"errorRate"`
	ConsecutiveFailures int64   `json:"consecutiveFailures"`
	Latency             int64   `json:"latency"`
	LastSuccessAt       *string `json:"lastSuccessAt,omitempty"`
	LastFailureAt       *string `json:"lastFailureAt,omitempty"`
	CircuitBrokenAt     *string `json:"circuitBrokenAt,omitempty"`
}

func (m *MetricsManager) ToResponse(channelIndex int, latency int64) *MetricsResponse {
	m.mu.RLock()
	defer m.mu.RUnlock()

	metrics, exists := m.metrics[channelIndex]
	if !exists {
		return &MetricsResponse{
			ChannelIndex: channelIndex,
			SuccessRate:  100,
			ErrorRate:    0,
			Latency:      latency,
		}
	}

	failureRate := m.CalculateFailureRate(channelIndex)
	successRate := (1 - failureRate) * 100

	resp := &MetricsResponse{
		ChannelIndex:        channelIndex,
		RequestCount:        metrics.RequestCount,
		SuccessCount:        metrics.SuccessCount,
		FailureCount:        metrics.FailureCount,
		SuccessRate:         successRate,
		ErrorRate:           failureRate * 100,
		ConsecutiveFailures: metrics.ConsecutiveFailures,
		Latency:             latency,
	}

	if metrics.LastSuccessAt != nil {
		t := metrics.LastSuccessAt.Format(time.RFC3339)
		resp.LastSuccessAt = &t
	}
	if metrics.LastFailureAt != nil {
		t := metrics.LastFailureAt.Format(time.RFC3339)
		resp.LastFailureAt = &t
	}
	if metrics.CircuitBrokenAt != nil {
		t := metrics.CircuitBrokenAt.Format(time.RFC3339)
		resp.CircuitBrokenAt = &t
	}

	return resp
}
