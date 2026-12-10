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
	switch strings.ToLower(strings.TrimSpace(serviceTier)) {
	case "fast", "priority":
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

// Keep the actual service tier in logs while applying the channel's billing policy.
func billingServiceTier(upstream *config.UpstreamConfig, tier string) string {
	if normalizeResponsesServiceTier(tier) == "priority" && upstream != nil && upstream.CodexPriorityStandardBilling && config.NormalizeCodexServiceTierOverride("responses", upstream.ServiceType, upstream.CodexServiceTierOverride) == config.CodexServiceTierOverrideForceFast {
		return ""
	}
	return tier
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

	mode := config.CodexServiceTierOverrideOff
	if upstream != nil {
		mode = config.NormalizeCodexServiceTierOverride("responses", upstream.ServiceType, upstream.CodexServiceTierOverride)
	}
	switch {
	case mode == config.CodexServiceTierOverrideForceFast && (serviceTier == "" || serviceTier == "default"):
		serviceTier = "priority"
		reqMap["service_tier"] = serviceTier
	case mode == config.CodexServiceTierOverrideForceUltrafast && (serviceTier == "" || serviceTier == "default"):
		serviceTier = "ultrafast"
		reqMap["service_tier"] = serviceTier
	case mode == config.CodexServiceTierOverrideForceDefault && (serviceTier == "priority" || serviceTier == "ultrafast"):
		serviceTier = ""
		delete(reqMap, "service_tier")
	default:
		return bodyBytes, serviceTier, serviceTier == "priority", false, nil
	}
	effectiveBody, err := json.Marshal(reqMap)
	return effectiveBody, serviceTier, serviceTier == "priority", true, err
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
