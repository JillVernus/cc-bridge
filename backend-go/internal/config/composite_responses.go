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
		mapping.AcceptedResponseModels = normalizeAcceptedResponseModels(mapping.AcceptedResponseModels)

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

		// A rule routes to its primary channel and then, in order, to the backups it
		// declares. Backups are validated on the same terms as the primary, so a rule
		// cannot fall over to a channel the router would later refuse.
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

// CompositeMappingChain returns the ordered target chain for a rule: its primary channel
// followed by the backups it declares. Explicit Responses rules resolve unset pools to the
// Responses pool; legacy rules keep the ordered chain and the pools they were stored with.
func CompositeMappingChain(upstream *UpstreamConfig, mapping *CompositeMapping) []CompositeTargetRef {
	if mapping == nil {
		return nil
	}
	mappingCopy := *mapping
	if ResponsesCompositeUsesExplicitRules(upstream) && strings.TrimSpace(mappingCopy.TargetPool) == "" {
		// Explicit Responses rules route inside the Responses pool. Set the primary's pool
		// before normalizing so unset backup pools inherit it rather than defaulting to
		// Messages the way getCompositePrimaryTargetRef otherwise would.
		mappingCopy.TargetPool = CompositeTargetPoolResponses
	}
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

// normalizeAcceptedResponseModels trims the stored prefixes and drops blank and duplicate
// entries, so a list the admin edited down to nothing is stored as no list at all rather
// than as an empty rule that would reject every response.
func normalizeAcceptedResponseModels(accepted []string) []string {
	if len(accepted) == 0 {
		return nil
	}

	seen := make(map[string]bool, len(accepted))
	normalized := make([]string, 0, len(accepted))
	for _, entry := range accepted {
		trimmed := strings.TrimSpace(entry)
		if trimmed == "" {
			continue
		}
		key := strings.ToLower(trimmed)
		if seen[key] {
			continue
		}
		seen[key] = true
		normalized = append(normalized, trimmed)
	}

	if len(normalized) == 0 {
		return nil
	}
	return normalized
}

// ResponseModelAccepted reports whether the model an upstream says it served satisfies the
// rule that routed the request. Entries match as prefixes, so snapshot expansion — asking
// for "gpt-5-codex" and being served "gpt-5-codex-2026-01-01" — does not read as a
// substitution.
//
// Three things are always accepted. An empty list disables the check, which is the default
// and keeps every rule behaving as it did before. The model the rule sent upstream is
// accepted whatever the list says, because an upstream answering with exactly what it was
// asked for cannot have substituted anything. And an empty response model is accepted
// because nothing was reported, so there is no evidence to act on — falling over on
// silence would cost a request for no reason.
func ResponseModelAccepted(mapping *CompositeMapping, sentModel, responseModel string) bool {
	if mapping == nil || len(mapping.AcceptedResponseModels) == 0 {
		return true
	}

	served := strings.ToLower(strings.TrimSpace(responseModel))
	if served == "" || served == strings.ToLower(strings.TrimSpace(sentModel)) {
		return true
	}

	for _, accepted := range mapping.AcceptedResponseModels {
		prefix := strings.ToLower(strings.TrimSpace(accepted))
		if prefix != "" && strings.HasPrefix(served, prefix) {
			return true
		}
	}
	return false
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
