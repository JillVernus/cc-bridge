package config

import (
	"cmp"
	"fmt"
	"slices"
	"strings"

	"github.com/JillVernus/cc-bridge/internal/utils"
)

// The defaults apply to settings without a value. A request may wait while a search runs, and an
// upstream may forget a session after an hour.
const (
	defaultDegradeSearch       = 8
	maxDegradeSearch           = 20
	defaultDegradeCheckMinutes = 1
	maxDegradeCheckMinutes     = 30
)

// DegradeCheck turns on model degrade detection for a Responses channel: requests go to upstream
// sessions whose account passed a check. See internal/degradecheck.
type DegradeCheck struct {
	Enabled bool               `json:"enabled"`
	Rules   []DegradeCheckRule `json:"rules,omitempty"`
	// CheckMinutes is how old the last check of a session may be before a request waits for a new one.
	CheckMinutes int `json:"checkMinutes,omitempty"`
	// SearchLimit is how many new upstream sessions to try when no checked one is known.
	SearchLimit int `json:"searchLimit,omitempty"`
}

// DegradeCheckRule selects requests by the model sent upstream, after model mapping.
type DegradeCheckRule struct {
	Model string `json:"model"`
}

// ShouldCheckDegrade reports whether requests for a model use checked sessions. model is the model
// sent upstream.
func (u *UpstreamConfig) ShouldCheckDegrade(model string) bool {
	if !u.degradeCheckActive() {
		return false
	}
	model, _, _ = utils.SplitModelSuffix(strings.TrimSpace(model))
	return slices.ContainsFunc(u.DegradeCheck.Rules, func(rule DegradeCheckRule) bool {
		return strings.EqualFold(rule.Model, model)
	})
}

func (u *UpstreamConfig) degradeCheckActive() bool {
	return u != nil && u.DegradeCheck != nil && u.DegradeCheck.Enabled
}

// normalizeUpstreamDegradeCheck keeps the setting on API-key Responses channels only. While it is
// on, the transports that cannot change the session are off.
func normalizeUpstreamDegradeCheck(channelType string, upstream *UpstreamConfig) {
	if upstream == nil || upstream.DegradeCheck == nil {
		return
	}
	if !isDirectResponsesChannel(channelType, upstream.ServiceType) {
		upstream.DegradeCheck = nil
		return
	}

	check := DegradeCheck{
		Enabled:      upstream.DegradeCheck.Enabled,
		CheckMinutes: min(cmp.Or(max(upstream.DegradeCheck.CheckMinutes, 0), defaultDegradeCheckMinutes), maxDegradeCheckMinutes),
		SearchLimit:  min(cmp.Or(max(upstream.DegradeCheck.SearchLimit, 0), defaultDegradeSearch), maxDegradeSearch),
	}
	for _, rule := range upstream.DegradeCheck.Rules {
		if model := strings.TrimSpace(rule.Model); model != "" {
			check.Rules = append(check.Rules, DegradeCheckRule{Model: model})
		}
	}
	upstream.DegradeCheck = &check

	if upstream.degradeCheckActive() {
		upstream.ContinueThinkingEnabled = false
		upstream.ResponsesWebSocketEnabled = false
		upstream.ResponsesWebSocketKeyRotation = false
	}
}

// validateDegradeCheck rejects a check that is switched on but would never run.
func validateDegradeCheck(upstream *UpstreamConfig) error {
	if !upstream.degradeCheckActive() {
		return nil
	}
	for _, rule := range upstream.DegradeCheck.Rules {
		if strings.TrimSpace(rule.Model) != "" {
			return nil
		}
	}
	return fmt.Errorf("model degrade detection needs at least one model")
}
