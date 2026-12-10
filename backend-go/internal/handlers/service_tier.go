package handlers

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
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
	var reqMap map[string]json.RawMessage
	if err := json.Unmarshal(bodyBytes, &reqMap); err != nil {
		return nil, "", false, false, err
	}

	var rawTier string
	if raw := reqMap["service_tier"]; len(raw) > 0 && raw[0] == '"' {
		if err := json.Unmarshal(raw, &rawTier); err != nil {
			return nil, "", false, false, err
		}
	}
	mode := config.CodexServiceTierOverrideOff
	if upstream != nil {
		mode = config.NormalizeCodexServiceTierOverride("responses", upstream.ServiceType, upstream.CodexServiceTierOverride)
	}
	var tier string
	switch mode {
	case config.CodexServiceTierOverrideForceFast:
		tier = "priority"
	case config.CodexServiceTierOverrideForceUltrafast:
		tier = "ultrafast"
	case config.CodexServiceTierOverrideForceDefault:
		tier = "default"
	default:
		tier = normalizeResponsesServiceTier(rawTier)
		return bodyBytes, tier, tier == "priority", false, nil
	}
	if rawTier == tier {
		return bodyBytes, tier, tier == "priority", false, nil
	}
	if reqMap == nil {
		return nil, "", false, false, errors.New("expected a Responses request object")
	}
	reqMap["service_tier"] = json.RawMessage(strconv.Quote(tier))
	effectiveBody, err := json.Marshal(reqMap)
	return effectiveBody, tier, tier == "priority", true, err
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
