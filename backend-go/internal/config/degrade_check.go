package config

import (
	"fmt"
	"slices"
	"strings"

	"github.com/JillVernus/cc-bridge/internal/utils"
)

// DegradeCheck turns on model degrade detection for a Responses channel. See internal/degradecheck.
type DegradeCheck struct {
	Enabled bool               `json:"enabled"`
	Rules   []DegradeCheckRule `json:"rules,omitempty"`
}

// DegradeCheckRule selects requests by the model sent upstream, after model mapping, and by
// reasoning effort. No efforts means every effort.
type DegradeCheckRule struct {
	Model   string   `json:"model"`
	Efforts []string `json:"efforts,omitempty"`
}

// ShouldCheckDegrade reports whether a request to this channel is checked. model is the model sent
// upstream.
func (u *UpstreamConfig) ShouldCheckDegrade(model string, effort string) bool {
	if !u.degradeCheckActive() {
		return false
	}
	model, _, _ = utils.SplitModelSuffix(strings.TrimSpace(model))
	effort = utils.NormalizeReasoningEffort(effort)
	return slices.ContainsFunc(u.DegradeCheck.Rules, func(rule DegradeCheckRule) bool {
		return strings.EqualFold(rule.Model, model) &&
			(len(rule.Efforts) == 0 || slices.Contains(rule.Efforts, effort))
	})
}

func (u *UpstreamConfig) degradeCheckActive() bool {
	return u != nil && u.DegradeCheck != nil && u.DegradeCheck.Enabled
}

// normalizeUpstreamDegradeCheck keeps the setting on API-key Responses channels only. While it is
// on, the transports that bypass the check are off.
func normalizeUpstreamDegradeCheck(channelType string, upstream *UpstreamConfig) {
	if upstream == nil || upstream.DegradeCheck == nil {
		return
	}
	if !isDirectResponsesChannel(channelType, upstream.ServiceType) {
		upstream.DegradeCheck = nil
		return
	}

	check := DegradeCheck{Enabled: upstream.DegradeCheck.Enabled}
	for _, rule := range upstream.DegradeCheck.Rules {
		normalized := DegradeCheckRule{Model: strings.TrimSpace(rule.Model)}
		if normalized.Model == "" {
			continue
		}
		for _, effort := range rule.Efforts {
			effort = utils.NormalizeReasoningEffort(effort)
			if effort != "" && !slices.Contains(normalized.Efforts, effort) {
				normalized.Efforts = append(normalized.Efforts, effort)
			}
		}
		check.Rules = append(check.Rules, normalized)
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
