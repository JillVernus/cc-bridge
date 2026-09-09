package config

import (
	"fmt"
	"strings"
)

// Match types for Responses-pool composite channels. Messages-pool composites keep
// their historical implicit "contains" matching and must not set a match type.
const (
	CompositeMatchTypeExact    = "exact"
	CompositeMatchTypePrefix   = "prefix"
	CompositeMatchTypeFallback = "fallback"
)

// responsesCompositeTargetTypes lists the Responses-pool service types a Responses
// composite channel may route to.
var responsesCompositeTargetTypes = map[string]bool{
	"responses":    true,
	"openai-oauth": true,
}

// NormalizeCompositeMatchType trims and lowercases a configured match type.
func NormalizeCompositeMatchType(matchType string) string {
	return strings.ToLower(strings.TrimSpace(matchType))
}

// IsValidResponsesCompositeMatchType reports whether matchType is one of the
// explicit Responses composite match types.
func IsValidResponsesCompositeMatchType(matchType string) bool {
	switch NormalizeCompositeMatchType(matchType) {
	case CompositeMatchTypeExact, CompositeMatchTypePrefix, CompositeMatchTypeFallback:
		return true
	}
	return false
}

// IsResponsesCompositeTargetServiceType reports whether a Responses-pool channel of
// the given service type can be used as a composite routing target.
func IsResponsesCompositeTargetServiceType(serviceType string) bool {
	return responsesCompositeTargetTypes[strings.ToLower(strings.TrimSpace(serviceType))]
}

// ResponsesCompositeUsesExplicitRules reports whether a Responses composite uses the
// explicit exact/prefix/fallback rules. Records written before explicit match types
// existed declare none and keep their original "contains" matching.
func ResponsesCompositeUsesExplicitRules(upstream *UpstreamConfig) bool {
	if upstream == nil || !IsCompositeChannel(upstream) {
		return false
	}
	for i := range upstream.CompositeMappings {
		if NormalizeCompositeMatchType(upstream.CompositeMappings[i].MatchType) != "" {
			return true
		}
	}
	return false
}

// ValidateResponsesCompositeChannel validates and normalizes a Responses-pool
// composite channel. All targets must be Responses-pool channels that are not
// themselves composites. Rule sets that declare match types must declare one on every
// rule; legacy rule sets that declare none keep their original meaning so unrelated
// channel edits do not force a rewrite. Mappings are normalized in place.
func ValidateResponsesCompositeChannel(upstream *UpstreamConfig, responsesUpstreams []UpstreamConfig) error {
	if upstream == nil || !IsCompositeChannel(upstream) {
		return nil
	}

	if len(upstream.APIKeys) > 0 {
		return fmt.Errorf("composite channel should not have API keys (it routes to other channels)")
	}
	if strings.TrimSpace(upstream.BaseURL) != "" {
		return fmt.Errorf("composite channel should not have baseUrl (it routes to other channels)")
	}
	if len(upstream.CompositeMappings) == 0 {
		return fmt.Errorf("composite channel must have at least 1 routing rule")
	}

	explicit := ResponsesCompositeUsesExplicitRules(upstream)
	if explicit {
		for i := range upstream.CompositeMappings {
			if NormalizeCompositeMatchType(upstream.CompositeMappings[i].MatchType) == "" {
				return fmt.Errorf("rule %d: every rule must declare a matchType once any rule does", i+1)
			}
		}
	}

	selfID := strings.TrimSpace(upstream.ID)

	validateTarget := func(target CompositeTargetRef, context string) error {
		if explicit && NormalizeCompositeTargetPool(target.Pool) != CompositeTargetPoolResponses {
			return fmt.Errorf("%s: targets must be Responses channels", context)
		}
		if NormalizeCompositeTargetPool(target.Pool) != CompositeTargetPoolResponses {
			// Legacy records may bridge into the Messages pool; leave them alone.
			return nil
		}
		channelID := strings.TrimSpace(target.ChannelID)
		if channelID == "" {
			return fmt.Errorf("%s: channel is required", context)
		}
		if selfID != "" && channelID == selfID {
			return fmt.Errorf("%s: a composite channel cannot target itself", context)
		}
		for idx := range responsesUpstreams {
			candidate := &responsesUpstreams[idx]
			if strings.TrimSpace(candidate.ID) != channelID {
				continue
			}
			if IsCompositeChannel(candidate) {
				return fmt.Errorf("%s: channel '%s' cannot be another composite channel", context, candidate.Name)
			}
			if !IsResponsesCompositeTargetServiceType(candidate.ServiceType) {
				return fmt.Errorf("%s: channel '%s' has incompatible type '%s'", context, candidate.Name, candidate.ServiceType)
			}
			return nil
		}
		return fmt.Errorf("%s: channel ID '%s' not found in the Responses pool", context, channelID)
	}

	seenRules := make(map[string]bool, len(upstream.CompositeMappings))
	fallbackCount := 0

	for i := range upstream.CompositeMappings {
		mapping := &upstream.CompositeMappings[i]

		matchType := NormalizeCompositeMatchType(mapping.MatchType)
		mapping.Pattern = strings.TrimSpace(mapping.Pattern)
		mapping.TargetModel = strings.TrimSpace(mapping.TargetModel)

		if explicit {
			if !IsValidResponsesCompositeMatchType(matchType) {
				return fmt.Errorf("rule %d: matchType must be one of exact, prefix, fallback (got %q)", i+1, mapping.MatchType)
			}
			mapping.MatchType = matchType

			if matchType == CompositeMatchTypeFallback {
				mapping.Pattern = ""
				fallbackCount++
				if fallbackCount > 1 {
					return fmt.Errorf("rule %d: only one fallback rule is allowed", i+1)
				}
			} else if mapping.Pattern == "" {
				return fmt.Errorf("rule %d: model pattern cannot be empty", i+1)
			}

			ruleKey := matchType + "\x00" + strings.ToLower(mapping.Pattern)
			if seenRules[ruleKey] {
				return fmt.Errorf("rule %d: duplicate %s rule for pattern '%s'", i+1, matchType, mapping.Pattern)
			}
			seenRules[ruleKey] = true
		} else if mapping.Pattern == "" {
			return fmt.Errorf("rule %d: model pattern cannot be empty", i+1)
		}

		// Explicit Responses composites route inside the Responses pool only. Set the
		// primary pool before normalizing so unset failover pools inherit it; an
		// explicitly cross-pool target still fails validateTarget below.
		if explicit && strings.TrimSpace(mapping.TargetPool) == "" {
			mapping.TargetPool = CompositeTargetPoolResponses
		}
		normalizeCompositeMappingTargets(mapping)

		context := responsesCompositeRuleContext(i, mapping)
		primary := getCompositePrimaryTargetRef(mapping)
		if err := validateTarget(primary, context); err != nil {
			return err
		}

		if explicit {
			// One rule routes to exactly one channel. A payload carrying backups is
			// rejected rather than accepted-and-ignored, so a stale client cannot leave
			// configuration on screen that the router will never honour.
			if len(mapping.FailoverTargets) > 0 || len(mapping.FailoverChain) > 0 {
				return fmt.Errorf("%s: backup channels are not supported; a rule routes to exactly one channel", context)
			}
			continue
		}

		for j, failover := range getCompositeFailoverTargetRefs(mapping) {
			if err := validateTarget(failover, fmt.Sprintf("%s backup %d", context, j+1)); err != nil {
				return err
			}
		}
	}

	return nil
}

func responsesCompositeRuleContext(index int, mapping *CompositeMapping) string {
	switch matchType := NormalizeCompositeMatchType(mapping.MatchType); matchType {
	case CompositeMatchTypeFallback:
		return fmt.Sprintf("rule %d (fallback)", index+1)
	case "":
		return fmt.Sprintf("rule %d ('%s')", index+1, mapping.Pattern)
	default:
		return fmt.Sprintf("rule %d (%s '%s')", index+1, matchType, mapping.Pattern)
	}
}

// MatchResponsesCompositeMapping resolves the routing rule for a model on a
// Responses-pool composite channel. Precedence: exact match, then the longest
// matching prefix, then the explicit fallback rule. Returns false when the model
// matches no rule, which callers must treat as a rejection.
func MatchResponsesCompositeMapping(upstream *UpstreamConfig, model string) (*CompositeMapping, bool) {
	if upstream == nil || !IsCompositeChannel(upstream) {
		return nil, false
	}
	trimmed := strings.ToLower(strings.TrimSpace(model))
	if trimmed == "" {
		return nil, false
	}

	var bestPrefix *CompositeMapping
	bestPrefixLen := -1
	var fallback *CompositeMapping

	for i := range upstream.CompositeMappings {
		mapping := &upstream.CompositeMappings[i]
		pattern := strings.ToLower(strings.TrimSpace(mapping.Pattern))
		switch NormalizeCompositeMatchType(mapping.MatchType) {
		case CompositeMatchTypeExact:
			if pattern != "" && pattern == trimmed {
				return mapping, true
			}
		case CompositeMatchTypePrefix:
			if pattern != "" && strings.HasPrefix(trimmed, pattern) && len(pattern) > bestPrefixLen {
				bestPrefix = mapping
				bestPrefixLen = len(pattern)
			}
		case CompositeMatchTypeFallback:
			if fallback == nil {
				fallback = mapping
			}
		}
	}

	if bestPrefix != nil {
		return bestPrefix, true
	}
	if fallback != nil {
		return fallback, true
	}
	return nil, false
}

// MatchCompositeMappingForModel picks the routing rule for a model using the semantics
// the channel's own rule set implies. Composites whose rules declare explicit match
// types use exact > longest-prefix > fallback; everything else (Messages composites and
// Responses records written before match types existed) keeps the historical
// case-insensitive "contains" matching.
//
// The third return value reports whether an unmatched model is terminal: explicit rule
// sets reject, legacy ones fall through to other channels as they always have. Every
// caller that routes, guards, or previews composite traffic must go through this so the
// transports cannot disagree about what a stored record means.
func MatchCompositeMappingForModel(upstream *UpstreamConfig, model string) (mapping *CompositeMapping, matched bool, explicit bool) {
	if upstream == nil || !IsCompositeChannel(upstream) {
		return nil, false, false
	}
	if ResponsesCompositeUsesExplicitRules(upstream) {
		mapping, matched = MatchResponsesCompositeMapping(upstream, model)
		return mapping, matched, true
	}
	lowered := strings.ToLower(model)
	for i := range upstream.CompositeMappings {
		candidate := &upstream.CompositeMappings[i]
		if strings.Contains(lowered, strings.ToLower(candidate.Pattern)) {
			return candidate, true, false
		}
	}
	return nil, false, false
}

// CompositeMappingChain returns the ordered target chain for a rule using the semantics
// its channel implies. An explicit Responses rule routes to exactly one channel, so its
// "chain" is that single target; legacy rules keep the ordered chain and the pools they
// were stored with.
func CompositeMappingChain(upstream *UpstreamConfig, mapping *CompositeMapping) []CompositeTargetRef {
	if mapping == nil {
		return nil
	}
	if ResponsesCompositeUsesExplicitRules(upstream) {
		target := ResponsesCompositeTarget(mapping)
		if target.ChannelID == "" {
			return nil
		}
		return []CompositeTargetRef{target}
	}
	mappingCopy := *mapping
	normalizeCompositeMappingTargets(&mappingCopy)
	primary := getCompositePrimaryTargetRef(&mappingCopy)
	chain := make([]CompositeTargetRef, 0, 1+len(mappingCopy.FailoverTargets))
	if primary.ChannelID != "" {
		chain = append(chain, primary)
	}
	return append(chain, getCompositeFailoverTargetRefs(&mappingCopy)...)
}

// EffectiveCompositeMatchType reports the match type a stored rule actually behaves as.
// Legacy rules report an empty string, which callers render as "contains".
func EffectiveCompositeMatchType(upstream *UpstreamConfig, mapping *CompositeMapping) string {
	if mapping == nil || !ResponsesCompositeUsesExplicitRules(upstream) {
		return ""
	}
	return NormalizeCompositeMatchType(mapping.MatchType)
}

// ResponsesCompositeTarget returns the single Responses-pool channel an explicit rule
// routes to. Explicit rules have exactly one target; validation rejects backups.
func ResponsesCompositeTarget(mapping *CompositeMapping) CompositeTargetRef {
	if mapping == nil {
		return CompositeTargetRef{}
	}
	mappingCopy := *mapping
	if strings.TrimSpace(mappingCopy.TargetPool) == "" {
		mappingCopy.TargetPool = CompositeTargetPoolResponses
	}
	return getCompositePrimaryTargetRef(&mappingCopy)
}

// ResolveResponsesCompositeModel returns the model to send upstream for a rule,
// preserving the incoming model when the rule has no override.
func ResolveResponsesCompositeModel(mapping *CompositeMapping, model string) string {
	if mapping != nil {
		if override := strings.TrimSpace(mapping.TargetModel); override != "" {
			return override
		}
	}
	return model
}
