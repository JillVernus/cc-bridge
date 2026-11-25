package handlers

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"strings"

	"github.com/JillVernus/cc-bridge/internal/config"
	"github.com/JillVernus/cc-bridge/internal/requestlog"
)

func isResponsesFastModeUpstream(serviceType string) bool {
	return serviceType == "responses" || serviceType == "openai-oauth"
}

func isFastModeForMessagesBridge(speed, upstreamServiceType string) bool {
	return strings.EqualFold(strings.TrimSpace(speed), "fast") && isResponsesFastModeUpstream(upstreamServiceType)
}

func normalizeResponsesServiceTier(serviceTier string) string {
	if strings.EqualFold(strings.TrimSpace(serviceTier), "priority") {
		return "priority"
	}
	return strings.TrimSpace(serviceTier)
}

func serviceTierForFastMode(isFastMode bool) string {
	if isFastMode {
		return "priority"
	}
	return ""
}

func shouldForceCodexPriorityOverride(upstream *config.UpstreamConfig) bool {
	if upstream == nil {
		return false
	}
	if upstream.ServiceType != "responses" && upstream.ServiceType != "openai-oauth" {
		return false
	}
	mode := strings.ToLower(strings.TrimSpace(upstream.CodexServiceTierOverride))
	return mode == config.CodexServiceTierOverrideForcePriority
}

// Keep the actual service tier in logs while applying the channel's billing policy.
func billPriorityRates(upstream *config.UpstreamConfig, isFastMode bool) bool {
	return isFastMode && !(upstream != nil && upstream.CodexPriorityStandardBilling && isResponsesFastModeUpstream(upstream.ServiceType) && strings.EqualFold(strings.TrimSpace(upstream.CodexServiceTierOverride), config.CodexServiceTierOverrideForcePriority))
}

func shouldForceCodexDefaultOverride(upstream *config.UpstreamConfig) bool {
	if upstream == nil {
		return false
	}
	if upstream.ServiceType != "responses" && upstream.ServiceType != "openai-oauth" {
		return false
	}
	return strings.EqualFold(strings.TrimSpace(upstream.CodexServiceTierOverride), config.CodexServiceTierOverrideForceDefault)
}

func resolveEffectiveResponsesServiceTier(
	bodyBytes []byte,
	upstream *config.UpstreamConfig,
) ([]byte, string, bool, bool, error) {
	var reqMap map[string]interface{}
	if err := json.Unmarshal(bodyBytes, &reqMap); err != nil {
		return nil, "", false, false, err
	}

	serviceTier := ""
	if rawTier, ok := reqMap["service_tier"].(string); ok {
		serviceTier = normalizeResponsesServiceTier(rawTier)
	}

	if shouldForceCodexPriorityOverride(upstream) && (serviceTier == "" || serviceTier == "default") {
		reqMap["service_tier"] = "priority"
		effectiveBody, err := json.Marshal(reqMap)
		if err != nil {
			return nil, "", false, false, err
		}
		return effectiveBody, "priority", true, true, nil
	}

	if shouldForceCodexDefaultOverride(upstream) && serviceTier == "priority" {
		delete(reqMap, "service_tier")
		effectiveBody, err := json.Marshal(reqMap)
		if err != nil {
			return nil, "", false, false, err
		}
		return effectiveBody, "", false, true, nil
	}

	return bodyBytes, serviceTier, serviceTier == "priority", false, nil
}

func resolveResponsesServiceTierLogMetadata(
	bodyBytes []byte,
	upstream *config.UpstreamConfig,
	fallbackIsFastMode bool,
) (string, bool, bool) {
	serviceTier := serviceTierForFastMode(fallbackIsFastMode)
	isFastMode := fallbackIsFastMode
	serviceTierOverridden := false

	_, resolvedServiceTier, resolvedFastMode, overridden, err := resolveEffectiveResponsesServiceTier(bodyBytes, upstream)
	if err == nil {
		serviceTier = resolvedServiceTier
		isFastMode = resolvedFastMode
		serviceTierOverridden = overridden
	}

	return serviceTier, isFastMode, serviceTierOverridden
}

func applyResponsesServiceTierMetadata(record *requestlog.RequestLog, serviceTier string, serviceTierOverridden bool) {
	if record == nil {
		return
	}
	if strings.TrimSpace(serviceTier) != "" {
		record.ServiceTier = serviceTier
	}
	if serviceTierOverridden {
		record.ServiceTierOverridden = true
	}
}

// Messages-to-Responses requests must apply the target channel's tier before sending or billing.
func applyMessagesServiceTierOverride(req *http.Request, upstream *config.UpstreamConfig) (string, bool, error) {
	body, err := req.GetBody()
	if err != nil {
		return "", false, err
	}
	defer body.Close()
	payload, err := io.ReadAll(body)
	if err != nil {
		return "", false, err
	}
	resolved, tier, _, overridden, err := resolveEffectiveResponsesServiceTier(payload, upstream)
	if err != nil {
		return "", false, err
	}
	if overridden {
		if err := req.Body.Close(); err != nil {
			return "", false, err
		}
		req.Body = io.NopCloser(bytes.NewReader(resolved))
		req.ContentLength = int64(len(resolved))
		req.GetBody = func() (io.ReadCloser, error) { return io.NopCloser(bytes.NewReader(resolved)), nil }
	}
	return tier, overridden, nil
}
