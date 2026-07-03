package config

import (
	"strconv"
	"strings"
	"sync"
	"time"
)

// RetryAction defines what the handler should do after a failed request
type RetryAction int

const (
	ActionNone         RetryAction = iota // Return error to client (no retry)
	ActionFailoverKey                     // Switch to next key/channel
	ActionRetrySameKey                    // Wait and retry with same key
	ActionSuspendChan                     // Suspend channel until quota reset
)

// String returns a human-readable name for the action
func (a RetryAction) String() string {
	switch a {
	case ActionFailoverKey:
		return "failover_key"
	case ActionRetrySameKey:
		return "retry_same_key"
	case ActionSuspendChan:
		return "suspend_channel"
	default:
		return "none"
	}
}

// FailoverDecision contains the complete decision for handlers
type FailoverDecision struct {
	Action          RetryAction   // What action to take
	Wait            time.Duration // How long to wait (for RetrySameKey)
	MaxAttempts     int           // Max retry attempts for current step (for RetrySameKey)
	MarkKeyFailed   bool          // Should mark key as failed in config manager
	DeprioritizeKey bool          // Should deprioritize key (quota-related)
	SuspendChannel  bool          // Should suspend the entire channel
	Reason          string        // For logging: "quota_exhausted", "model_cooldown", etc.

	// Action chain info for handlers to track progress
	ChainStepIndex int  // Current step index in the action chain (0-based)
	ChainComplete  bool // True if this is the final action in the chain
}

type FailoverTracker struct {
	mu       sync.RWMutex
	counters map[string]map[string]int // key: "channelIdx:apiKey", value: map[errorCodeGroup]count
}

func NewFailoverTracker() *FailoverTracker {
	return &FailoverTracker{
		counters: make(map[string]map[string]int),
	}
}

func makeKey(channelIdx int, apiKey string) string {
	return strconv.Itoa(channelIdx) + ":" + apiKey
}

// MatchRule finds the best matching rule for a given error pattern
// It tries specific patterns first (e.g., "429:QUOTA_EXHAUSTED") then falls back to general patterns (e.g., "429")
// Returns the matched rule and the error group key for counter tracking
func MatchRule(parsedError *ParsedError, rules []FailoverRule) (*FailoverRule, string) {
	if parsedError == nil {
		return nil, ""
	}

	statusStr := intToStr(parsedError.StatusCode)
	specificPattern := parsedError.ErrorCodePattern() // e.g., "429:QUOTA_EXHAUSTED"

	// Phase 1: Try to match specific pattern (e.g., "429:QUOTA_EXHAUSTED")
	if parsedError.Subtype != "" {
		for i := range rules {
			rule := &rules[i]
			if rule.ErrorCodes == "others" {
				continue
			}
			codes := strings.Split(rule.ErrorCodes, ",")
			for _, code := range codes {
				if strings.TrimSpace(code) == specificPattern {
					return rule, specificPattern
				}
			}
		}
	}

	// Phase 2: Try to match general pattern (e.g., "429")
	for i := range rules {
		rule := &rules[i]
		if rule.ErrorCodes == "others" {
			continue
		}
		codes := strings.Split(rule.ErrorCodes, ",")
		for _, code := range codes {
			if strings.TrimSpace(code) == statusStr {
				return rule, statusStr
			}
		}
	}

	// Phase 3: Fall back to "others" rule
	for i := range rules {
		rule := &rules[i]
		if rule.ErrorCodes == "others" {
			return rule, "others"
		}
	}

	return nil, ""
}

// DecideAction determines the action for any error based on the new rule system
// This is the main entry point for quota channels
func (ft *FailoverTracker) DecideAction(channelIdx int, apiKey string, statusCode int, respBody []byte, failoverConfig *FailoverConfig) FailoverDecision {
	// Parse the error to get subtype information
	parsed := ParseError(statusCode, respBody, failoverConfig)

	// Get rules (use defaults if not configured)
	rules := failoverConfig.Rules
	if len(rules) == 0 {
		rules = GetDefaultFailoverRules()
	}

	// Find matching rule
	rule, errorGroup := MatchRule(parsed, rules)
	if rule == nil {
		// No matching rule - don't failover
		return FailoverDecision{
			Action: ActionNone,
			Reason: "no_matching_rule",
		}
	}

	// If rule has ActionChain (new format), use chain-based decision
	if len(rule.ActionChain) > 0 {
		return ft.decideWithActionChain(channelIdx, apiKey, errorGroup, rule.ActionChain, parsed)
	}

	// Legacy: Execute action based on old rule type (for backward compatibility)
	switch rule.Action {
	case ActionSuspendChannel:
		return FailoverDecision{
			Action:          ActionSuspendChan,
			Wait:            0,
			MarkKeyFailed:   false,
			DeprioritizeKey: false,
			SuspendChannel:  true,
			Reason:          parsed.Subtype,
		}

	case ActionFailoverImmediate:
		return FailoverDecision{
			Action:          ActionFailoverKey,
			Wait:            0,
			MarkKeyFailed:   true,
			DeprioritizeKey: false,
			Reason:          "immediate_failover",
		}

	case ActionRetryWait:
		waitDuration := parsed.WaitDuration
		if rule.WaitSeconds > 0 {
			// Use configured wait time instead of response-based
			waitDuration = time.Duration(rule.WaitSeconds) * time.Second
		}
		return FailoverDecision{
			Action:          ActionRetrySameKey,
			Wait:            waitDuration,
			MaxAttempts:     99, // Legacy retry_wait has unlimited retries
			MarkKeyFailed:   false,
			DeprioritizeKey: false,
			Reason:          parsed.Subtype,
		}

	case ActionFailoverThreshold:
		return ft.decideWithThreshold(channelIdx, apiKey, errorGroup, rule.Threshold, parsed.Subtype)

	default:
		// Unknown action type - use threshold behavior with default threshold
		return ft.decideWithThreshold(channelIdx, apiKey, errorGroup, 1, "unknown_action")
	}
}

// decideWithActionChain handles the new action chain format
// It tracks the current attempt count and determines which step in the chain to execute
func (ft *FailoverTracker) decideWithActionChain(channelIdx int, apiKey string, errorGroup string, chain []ActionStep, parsed *ParsedError) FailoverDecision {
	if len(chain) == 0 {
		return FailoverDecision{
			Action: ActionNone,
			Reason: "empty_action_chain",
		}
	}

	key := makeKey(channelIdx, apiKey)

	ft.mu.Lock()
	defer ft.mu.Unlock()

	if ft.counters[key] == nil {
		ft.counters[key] = make(map[string]int)
	}

	// Increment attempt counter for this error group
	ft.counters[key][errorGroup]++
	count := ft.counters[key][errorGroup]

	// Find the current step in the chain based on attempt count
	cumulativeAttempts := 0
	for stepIdx, step := range chain {
		isLastStep := stepIdx == len(chain)-1

		switch step.Action {
		case ActionRetry:
			maxAttempts := step.MaxAttempts
			if maxAttempts <= 0 {
				maxAttempts = 1
			}

			// Check if we're still in this retry step
			if count <= cumulativeAttempts+maxAttempts {
				// Determine wait duration
				waitDuration := time.Duration(step.WaitSeconds) * time.Second
				if step.WaitSeconds == 0 && parsed != nil {
					// Use auto-detected wait from response
					waitDuration = parsed.WaitDuration
				}

				reason := "retry"
				if parsed != nil && parsed.Subtype != "" {
					reason = parsed.Subtype
				}

				return FailoverDecision{
					Action:          ActionRetrySameKey,
					Wait:            waitDuration,
					MaxAttempts:     maxAttempts,
					MarkKeyFailed:   false,
					DeprioritizeKey: false,
					SuspendChannel:  false,
					Reason:          reason,
					ChainStepIndex:  stepIdx,
					ChainComplete:   false,
				}
			}
			cumulativeAttempts += maxAttempts

		case ActionFailover:
			// If we've exceeded all previous retry steps, execute failover
			if count > cumulativeAttempts {
				// Clear the counter since we're failing over
				delete(ft.counters[key], errorGroup)

				return FailoverDecision{
					Action:          ActionFailoverKey,
					Wait:            0,
					MarkKeyFailed:   true,
					DeprioritizeKey: true,
					SuspendChannel:  false,
					Reason:          "failover_chain",
					ChainStepIndex:  stepIdx,
					ChainComplete:   isLastStep,
				}
			}

		case ActionSuspend:
			// If we've exceeded all previous retry steps, execute suspend
			if count > cumulativeAttempts {
				// Clear the counter
				delete(ft.counters[key], errorGroup)

				reason := "suspend"
				if parsed != nil && parsed.Subtype != "" {
					reason = parsed.Subtype
				}

				return FailoverDecision{
					Action:          ActionSuspendChan,
					Wait:            0,
					MarkKeyFailed:   false,
					DeprioritizeKey: false,
					SuspendChannel:  true,
					Reason:          reason,
					ChainStepIndex:  stepIdx,
					ChainComplete:   isLastStep,
				}
			}

		case ActionReturnError:
			// If we've exceeded all previous retry steps, return error to client
			if count > cumulativeAttempts {
				// Clear the counter (terminal action)
				delete(ft.counters[key], errorGroup)

				reason := "explicit_return_error"
				if parsed != nil && parsed.Subtype != "" {
					reason = parsed.Subtype
				}

				return FailoverDecision{
					Action:          ActionNone,
					Wait:            0,
					MarkKeyFailed:   false,
					DeprioritizeKey: false,
					SuspendChannel:  false,
					Reason:          reason,
					ChainStepIndex:  stepIdx,
					ChainComplete:   true,
				}
			}
		}
	}

	// Should not reach here, but fallback to failover
	delete(ft.counters[key], errorGroup)
	return FailoverDecision{
		Action:        ActionFailoverKey,
		Wait:          0,
		MarkKeyFailed: true,
		Reason:        "chain_exhausted",
		ChainComplete: true,
	}
}

// decideWithThreshold handles threshold-based failover decisions
func (ft *FailoverTracker) decideWithThreshold(channelIdx int, apiKey string, errorGroup string, threshold int, reason string) FailoverDecision {
	if threshold <= 0 {
		threshold = 1
	}

	key := makeKey(channelIdx, apiKey)

	ft.mu.Lock()
	defer ft.mu.Unlock()

	if ft.counters[key] == nil {
		ft.counters[key] = make(map[string]int)
	}

	ft.counters[key][errorGroup]++
	count := ft.counters[key][errorGroup]

	if count >= threshold {
		// Threshold reached - failover
		delete(ft.counters[key], errorGroup)
		return FailoverDecision{
			Action:          ActionFailoverKey,
			Wait:            0,
			MarkKeyFailed:   true,
			DeprioritizeKey: true,
			Reason:          reason + "_threshold_reached",
		}
	}

	// Threshold not reached - return error to client
	return FailoverDecision{
		Action: ActionNone,
		Wait:   0,
		Reason: reason + "_threshold_not_reached",
	}
}

func findMatchingRule(statusCode int, rules []FailoverRule) (*FailoverRule, string) {
	statusStr := strconv.Itoa(statusCode)

	for i := range rules {
		rule := &rules[i]
		if rule.ErrorCodes == "others" {
			continue
		}

		codes := strings.Split(rule.ErrorCodes, ",")
		for _, code := range codes {
			trimmed := strings.TrimSpace(code)
			// Only match plain status codes (not patterns with subtypes)
			if !strings.Contains(trimmed, ":") && trimmed == statusStr {
				return rule, rule.ErrorCodes
			}
		}
	}

	for i := range rules {
		rule := &rules[i]
		if rule.ErrorCodes == "others" {
			return rule, "others"
		}
	}

	return nil, ""
}

// Deprecated: Use DecideAction() instead. This function is kept for rollback only.
// All handlers now use DecideAction() for unified failover logic.
func (ft *FailoverTracker) ShouldFailover(channelIdx int, apiKey string, statusCode int, failoverConfig *FailoverConfig) (shouldFailover bool, isQuotaRelated bool) {
	isQuotaRelated = statusCode == 429

	if failoverConfig == nil || !failoverConfig.Enabled {
		if statusCode == 429 || statusCode == 401 || statusCode == 403 {
			return true, isQuotaRelated
		}
		return false, isQuotaRelated
	}

	rules := failoverConfig.Rules
	if len(rules) == 0 {
		rules = GetDefaultFailoverRules()
	}

	rule, errorGroup := findMatchingRule(statusCode, rules)
	if rule == nil {
		return false, isQuotaRelated
	}

	// Handle different action types
	switch rule.Action {
	case ActionSuspendChannel, ActionFailoverImmediate:
		return true, isQuotaRelated
	case ActionRetryWait:
		return false, isQuotaRelated
	case ActionFailoverThreshold, "":
		// Threshold-based - use counter logic
		threshold := rule.Threshold
		if threshold <= 0 {
			threshold = 1
		}

		key := makeKey(channelIdx, apiKey)

		ft.mu.Lock()
		defer ft.mu.Unlock()

		if ft.counters[key] == nil {
			ft.counters[key] = make(map[string]int)
		}

		ft.counters[key][errorGroup]++
		count := ft.counters[key][errorGroup]

		if count >= threshold {
			delete(ft.counters[key], errorGroup)
			return true, isQuotaRelated
		}
		return false, isQuotaRelated
	}

	return false, isQuotaRelated
}

func (ft *FailoverTracker) ResetOnSuccess(channelIdx int, apiKey string) {
	key := makeKey(channelIdx, apiKey)

	ft.mu.Lock()
	defer ft.mu.Unlock()

	delete(ft.counters, key)
}

func (ft *FailoverTracker) ResetChannel(channelIdx int) {
	prefix := strconv.Itoa(channelIdx) + ":"

	ft.mu.Lock()
	defer ft.mu.Unlock()

	for key := range ft.counters {
		if strings.HasPrefix(key, prefix) {
			delete(ft.counters, key)
		}
	}
}

func (ft *FailoverTracker) GetErrorCount(channelIdx int, apiKey string, errorGroup string) int {
	key := makeKey(channelIdx, apiKey)

	ft.mu.RLock()
	defer ft.mu.RUnlock()

	if counts, ok := ft.counters[key]; ok {
		return counts[errorGroup]
	}
	return 0
}

// Decide429Action determines the action for a 429 error based on response body analysis.
//
// Deprecated: Use DecideAction() instead. This function is kept for backward compatibility.
func (ft *FailoverTracker) Decide429Action(channelIdx int, apiKey string, respBody []byte, failoverConfig *FailoverConfig) FailoverDecision {
	return ft.DecideAction(channelIdx, apiKey, 429, respBody, failoverConfig)
}

// LegacyFailover returns the original circuit breaker failover decision for non-quota channels.
// For 429/401/403: immediate failover to next key
// For other errors: no failover, return error to client
//
// Deprecated: Use DecideAction() instead. This function is kept for rollback only.
// All handlers now use DecideAction() for unified failover logic.
func (ft *FailoverTracker) LegacyFailover(statusCode int) FailoverDecision {
	if statusCode == 429 || statusCode == 401 || statusCode == 403 {
		return FailoverDecision{
			Action:        ActionFailoverKey,
			MarkKeyFailed: true,
			Reason:        "legacy_circuit_breaker",
		}
	}
	return FailoverDecision{
		Action: ActionNone,
		Reason: "legacy_no_failover",
	}
}
