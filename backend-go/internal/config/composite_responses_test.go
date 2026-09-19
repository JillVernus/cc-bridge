package config

import (
	"path/filepath"
	"strings"
	"testing"
)

func responsesTargetPool() []UpstreamConfig {
	return []UpstreamConfig{
		{ID: "resp-a", Name: "Codex A", ServiceType: "responses", Status: "active"},
		{ID: "resp-b", Name: "Codex B", ServiceType: "responses", Status: "active"},
		{ID: "oauth-a", Name: "OAuth A", ServiceType: "openai-oauth", Status: "active"},
		{ID: "chat-a", Name: "Chat A", ServiceType: "openai_chat", Status: "active"},
		{ID: "composite-b", Name: "Other Composite", ServiceType: "composite", Status: "active"},
	}
}

func responsesRule(matchType, pattern, primary string, backups ...string) CompositeMapping {
	mapping := CompositeMapping{
		MatchType:       matchType,
		Pattern:         pattern,
		TargetPool:      CompositeTargetPoolResponses,
		TargetChannelID: primary,
	}
	for _, backup := range backups {
		mapping.FailoverTargets = append(mapping.FailoverTargets, CompositeTargetRef{
			Pool:      CompositeTargetPoolResponses,
			ChannelID: backup,
		})
	}
	return mapping
}

func responsesComposite(mappings ...CompositeMapping) *UpstreamConfig {
	return &UpstreamConfig{
		ID:                "composite-a",
		Name:              "Codex Router",
		ServiceType:       "composite",
		Status:            "active",
		CompositeMappings: mappings,
	}
}

func TestMatchResponsesCompositeMappingPrecedence(t *testing.T) {
	upstream := responsesComposite(
		responsesRule(CompositeMatchTypePrefix, "gpt-5", "resp-a"),
		responsesRule(CompositeMatchTypePrefix, "gpt-5.1-codex", "resp-b"),
		responsesRule(CompositeMatchTypeExact, "gpt-5.1-codex-max", "oauth-a"),
		responsesRule(CompositeMatchTypeFallback, "", "resp-a"),
	)

	tests := []struct {
		name          string
		model         string
		wantMatchType string
		wantPattern   string
	}{
		{"exact wins over prefixes", "gpt-5.1-codex-max", CompositeMatchTypeExact, "gpt-5.1-codex-max"},
		{"longest prefix wins", "gpt-5.1-codex-mini", CompositeMatchTypePrefix, "gpt-5.1-codex"},
		{"shorter prefix still matches", "gpt-5.2-turbo", CompositeMatchTypePrefix, "gpt-5"},
		{"fallback for unmatched", "claude-opus-4", CompositeMatchTypeFallback, ""},
		{"exact match is case-insensitive", "GPT-5.1-Codex-Max", CompositeMatchTypeExact, "gpt-5.1-codex-max"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mapping, matched := MatchResponsesCompositeMapping(upstream, tt.model)
			if !matched {
				t.Fatalf("MatchResponsesCompositeMapping(%q) matched = false, want true", tt.model)
			}
			if mapping.MatchType != tt.wantMatchType || mapping.Pattern != tt.wantPattern {
				t.Fatalf("matched rule = (%s, %q), want (%s, %q)", mapping.MatchType, mapping.Pattern, tt.wantMatchType, tt.wantPattern)
			}
		})
	}
}

func TestMatchResponsesCompositeMappingRejectsUnmatchedWithoutFallback(t *testing.T) {
	upstream := responsesComposite(
		responsesRule(CompositeMatchTypeExact, "gpt-5.1", "resp-a"),
		responsesRule(CompositeMatchTypePrefix, "gpt-5.1-codex", "resp-b"),
	)

	for _, model := range []string{"claude-sonnet-4", "gpt-4o", ""} {
		if _, matched := MatchResponsesCompositeMapping(upstream, model); matched {
			t.Fatalf("MatchResponsesCompositeMapping(%q) matched = true, want false", model)
		}
	}
}

func TestMatchResponsesCompositeMappingIgnoresLegacyMessagesRules(t *testing.T) {
	// Messages composites carry no match type; they must never route Responses traffic
	// through the explicit matcher.
	upstream := responsesComposite(CompositeMapping{
		Pattern:         "sonnet",
		TargetChannelID: "resp-a",
	})

	if _, matched := MatchResponsesCompositeMapping(upstream, "claude-sonnet-4"); matched {
		t.Fatal("legacy contains-style mapping matched under Responses semantics, want no match")
	}
}

func TestResolveResponsesCompositeModel(t *testing.T) {
	withOverride := responsesRule(CompositeMatchTypeExact, "gpt-5.1", "resp-a")
	withOverride.TargetModel = "gpt-5.1-codex"
	noOverride := responsesRule(CompositeMatchTypeExact, "gpt-5.1", "resp-a")

	if got := ResolveResponsesCompositeModel(&withOverride, "gpt-5.1"); got != "gpt-5.1-codex" {
		t.Fatalf("target model override = %q, want gpt-5.1-codex", got)
	}
	if got := ResolveResponsesCompositeModel(&noOverride, "gpt-5.1"); got != "gpt-5.1" {
		t.Fatalf("model without override = %q, want the incoming model", got)
	}
}

func TestResponsesCompositeTarget(t *testing.T) {
	mapping := responsesRule(CompositeMatchTypeExact, "gpt-5.1", "resp-a")
	target := ResponsesCompositeTarget(&mapping)

	if target.ChannelID != "resp-a" {
		t.Fatalf("target = %q, want resp-a", target.ChannelID)
	}
	if target.Pool != CompositeTargetPoolResponses {
		t.Fatalf("target.pool = %q, want responses", target.Pool)
	}
}

// An explicit rule's chain is its primary channel followed by its declared backups, so
// every caller walking the chain — the WebSocket path included — can reach them.
func TestCompositeMappingChainIncludesExplicitRuleBackups(t *testing.T) {
	upstream := responsesComposite(responsesRule(CompositeMatchTypeExact, "gpt-5.1", "resp-a", "resp-b"))
	chain := CompositeMappingChain(upstream, &upstream.CompositeMappings[0])

	if len(chain) != 2 || chain[0].ChannelID != "resp-a" || chain[1].ChannelID != "resp-b" {
		t.Fatalf("explicit rule chain = %v, want [resp-a resp-b]", chain)
	}
	for i, target := range chain {
		if target.Pool != CompositeTargetPoolResponses {
			t.Fatalf("chain[%d].pool = %q, want responses", i, target.Pool)
		}
	}
}

// Legacy rules keep their ordered chain: historical behaviour is unchanged.
func TestCompositeMappingChainKeepsLegacyChain(t *testing.T) {
	upstream := responsesComposite(responsesRule("", "gpt-5", "resp-a", "resp-b"))
	chain := CompositeMappingChain(upstream, &upstream.CompositeMappings[0])

	if len(chain) != 2 || chain[0].ChannelID != "resp-a" || chain[1].ChannelID != "resp-b" {
		t.Fatalf("legacy rule chain = %v, want [resp-a resp-b]", chain)
	}
}

func TestValidateResponsesCompositeChannel(t *testing.T) {
	pool := responsesTargetPool()

	tests := []struct {
		name     string
		mappings []CompositeMapping
		mutate   func(*UpstreamConfig)
		wantErr  string
	}{
		{
			name:     "single target rule without backups is valid",
			mappings: []CompositeMapping{responsesRule(CompositeMatchTypeExact, "gpt-5.1", "resp-a")},
		},
		{
			name: "an explicit rule may declare ordered backups",
			mappings: []CompositeMapping{
				responsesRule(CompositeMatchTypePrefix, "gpt-5", "resp-a", "resp-b"),
			},
		},
		{
			name: "a backup on an explicit rule is validated like the primary",
			mappings: []CompositeMapping{
				responsesRule(CompositeMatchTypePrefix, "gpt-5", "resp-a", "composite-b"),
			},
			wantErr: "cannot be another composite channel",
		},
		{
			name: "an unknown backup channel on an explicit rule is rejected",
			mappings: []CompositeMapping{
				responsesRule(CompositeMatchTypePrefix, "gpt-5", "resp-a", "does-not-exist"),
			},
			wantErr: "not found in the Responses pool",
		},
		{
			name: "a legacy rule may still carry backups",
			mappings: []CompositeMapping{
				responsesRule("", "gpt-5", "resp-a", "resp-b", "oauth-a"),
			},
		},
		{
			name:     "fallback rule is valid",
			mappings: []CompositeMapping{responsesRule(CompositeMatchTypeFallback, "", "resp-a")},
		},
		{
			name: "legacy rule set without match types is preserved",
			mappings: []CompositeMapping{
				responsesRule("", "gpt-5.1", "resp-a"),
				responsesRule("", "gpt-4", "resp-b"),
			},
		},
		{
			name: "mixing explicit and legacy rules is rejected",
			mappings: []CompositeMapping{
				responsesRule(CompositeMatchTypeExact, "gpt-5.1", "resp-a"),
				responsesRule("", "gpt-4", "resp-b"),
			},
			wantErr: "must declare a matchType",
		},
		{
			name:     "unknown match type is rejected",
			mappings: []CompositeMapping{responsesRule("contains", "gpt-5.1", "resp-a")},
			wantErr:  "matchType must be one of",
		},
		{
			name:     "empty pattern is rejected",
			mappings: []CompositeMapping{responsesRule(CompositeMatchTypeExact, "   ", "resp-a")},
			wantErr:  "model pattern cannot be empty",
		},
		{
			name: "duplicate rule of the same type is rejected",
			mappings: []CompositeMapping{
				responsesRule(CompositeMatchTypeExact, "gpt-5.1", "resp-a"),
				responsesRule(CompositeMatchTypeExact, " gpt-5.1 ", "resp-b"),
			},
			wantErr: "duplicate exact rule",
		},
		{
			name: "same pattern under different match types is allowed",
			mappings: []CompositeMapping{
				responsesRule(CompositeMatchTypeExact, "gpt-5.1", "resp-a"),
				responsesRule(CompositeMatchTypePrefix, "gpt-5.1", "resp-b"),
			},
		},
		{
			name: "second fallback is rejected",
			mappings: []CompositeMapping{
				responsesRule(CompositeMatchTypeFallback, "", "resp-a"),
				responsesRule(CompositeMatchTypeFallback, "", "resp-b"),
			},
			wantErr: "only one fallback rule",
		},
		{
			name:     "missing target is rejected",
			mappings: []CompositeMapping{responsesRule(CompositeMatchTypeExact, "gpt-5.1", "")},
			wantErr:  "channel is required",
		},
		{
			name:     "unknown target is rejected",
			mappings: []CompositeMapping{responsesRule(CompositeMatchTypeExact, "gpt-5.1", "resp-missing")},
			wantErr:  "not found in the Responses pool",
		},
		{
			name:     "incompatible target type is rejected",
			mappings: []CompositeMapping{responsesRule(CompositeMatchTypeExact, "gpt-5.1", "chat-a")},
			wantErr:  "incompatible type",
		},
		{
			name:     "composite target is rejected (no nesting)",
			mappings: []CompositeMapping{responsesRule(CompositeMatchTypeExact, "gpt-5.1", "composite-b")},
			wantErr:  "cannot be another composite channel",
		},
		{
			name:     "self target is rejected (no cycles)",
			mappings: []CompositeMapping{responsesRule(CompositeMatchTypeExact, "gpt-5.1", "composite-a")},
			wantErr:  "cannot target itself",
		},
		{
			name:     "a legacy backup chain is still validated against the pool",
			mappings: []CompositeMapping{responsesRule("", "gpt-5.1", "resp-a", "resp-missing")},
			wantErr:  "not found in the Responses pool",
		},
		{
			name: "cross-pool target is rejected",
			mappings: []CompositeMapping{{
				MatchType:       CompositeMatchTypeExact,
				Pattern:         "gpt-5.1",
				TargetPool:      CompositeTargetPoolMessages,
				TargetChannelID: "resp-a",
			}},
			wantErr: "targets must be Responses channels",
		},
		{
			name:     "no rules is rejected",
			mappings: nil,
			wantErr:  "at least 1 routing rule",
		},
		{
			name:     "api keys are rejected",
			mappings: []CompositeMapping{responsesRule(CompositeMatchTypeExact, "gpt-5.1", "resp-a")},
			mutate:   func(u *UpstreamConfig) { u.APIKeys = []string{"sk-test"} },
			wantErr:  "should not have API keys",
		},
		{
			name:     "base URL is rejected",
			mappings: []CompositeMapping{responsesRule(CompositeMatchTypeExact, "gpt-5.1", "resp-a")},
			mutate:   func(u *UpstreamConfig) { u.BaseURL = "https://example.com/v1" },
			wantErr:  "should not have baseUrl",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			upstream := responsesComposite(tt.mappings...)
			if tt.mutate != nil {
				tt.mutate(upstream)
			}

			err := ValidateResponsesCompositeChannel(upstream, pool)
			if tt.wantErr == "" {
				if err != nil {
					t.Fatalf("ValidateResponsesCompositeChannel() error = %v, want nil", err)
				}
				return
			}
			if err == nil {
				t.Fatalf("ValidateResponsesCompositeChannel() error = nil, want error containing %q", tt.wantErr)
			}
			if !strings.Contains(err.Error(), tt.wantErr) {
				t.Fatalf("ValidateResponsesCompositeChannel() error = %v, want error containing %q", err, tt.wantErr)
			}
		})
	}
}

func TestValidateResponsesCompositeChannelNormalizesInput(t *testing.T) {
	mapping := responsesRule(" Exact ", "  gpt-5.1  ", "resp-a")
	mapping.TargetModel = "  gpt-5.1-codex  "
	upstream := responsesComposite(mapping, responsesRule(CompositeMatchTypeFallback, "ignored", "resp-b"))

	if err := ValidateResponsesCompositeChannel(upstream, responsesTargetPool()); err != nil {
		t.Fatalf("ValidateResponsesCompositeChannel() error = %v, want nil", err)
	}

	got := upstream.CompositeMappings[0]
	if got.MatchType != CompositeMatchTypeExact {
		t.Fatalf("matchType = %q, want %q", got.MatchType, CompositeMatchTypeExact)
	}
	if got.Pattern != "gpt-5.1" {
		t.Fatalf("pattern = %q, want gpt-5.1", got.Pattern)
	}
	if got.TargetModel != "gpt-5.1-codex" {
		t.Fatalf("targetModel = %q, want gpt-5.1-codex", got.TargetModel)
	}
	if upstream.CompositeMappings[1].Pattern != "" {
		t.Fatalf("fallback pattern = %q, want empty", upstream.CompositeMappings[1].Pattern)
	}
}

func TestValidateResponsesCompositeChannelNormalizesAcceptedResponseModels(t *testing.T) {
	kept := responsesRule(CompositeMatchTypeExact, "gpt-5.1", "resp-a")
	kept.AcceptedResponseModels = []string{"  gpt-5.1-codex  ", "", "GPT-5.1-CODEX", "gpt-5.1"}

	// A list edited down to nothing must store as no list, not as one that matches nothing.
	emptied := responsesRule(CompositeMatchTypePrefix, "gpt-4", "resp-b")
	emptied.AcceptedResponseModels = []string{"   ", ""}

	upstream := responsesComposite(kept, emptied)
	if err := ValidateResponsesCompositeChannel(upstream, responsesTargetPool()); err != nil {
		t.Fatalf("ValidateResponsesCompositeChannel() error = %v, want nil", err)
	}

	got := upstream.CompositeMappings[0].AcceptedResponseModels
	if len(got) != 2 || got[0] != "gpt-5.1-codex" || got[1] != "gpt-5.1" {
		t.Fatalf("acceptedResponseModels = %v, want [gpt-5.1-codex gpt-5.1]", got)
	}
	if upstream.CompositeMappings[1].AcceptedResponseModels != nil {
		t.Fatalf("emptied list = %v, want nil", upstream.CompositeMappings[1].AcceptedResponseModels)
	}
}

func TestResponseModelAccepted(t *testing.T) {
	tests := []struct {
		name     string
		accepted []string
		sent     string
		response string
		want     bool
	}{
		{"no list leaves the check off", nil, "gpt-5.1-codex", "gpt-4o-mini", true},
		{"a listed model is accepted", []string{"gpt-5.1-codex"}, "gpt-5.1-codex", "gpt-5.1-codex", true},
		{
			"snapshot expansion is not a substitution",
			[]string{"gpt-5.1-codex"},
			"gpt-5.1-codex",
			"gpt-5.1-codex-2026-01-01",
			true,
		},
		{"a different family is a substitution", []string{"gpt-5.1-codex"}, "gpt-5.1-codex", "gpt-4o-mini", false},
		{"matching ignores case", []string{"GPT-5.1-Codex"}, "gpt-5.1-codex", "GPT-5.1-CODEX-2026", true},
		{"any listed prefix may match", []string{"gpt-4o", "gpt-5.1-codex"}, "gpt-5.1-codex", "gpt-4o", true},
		{"blank entries are ignored rather than matching everything", []string{"", "gpt-5.1-codex"}, "gpt-5.1-codex", "o3-mini", false},
		{
			// Nothing was reported, so there is no evidence to fail over on.
			"an unreported model is accepted",
			[]string{"gpt-5.1-codex"},
			"gpt-5.1-codex",
			"",
			true,
		},
		{
			// The upstream answered with exactly what it was asked for, which cannot be a
			// substitution however the list is written.
			"the model the rule sent is accepted regardless of the list",
			[]string{"gpt-4o"},
			"gpt-5.1-codex",
			"gpt-5.1-codex",
			true,
		},
		{
			// Prefix matching cannot separate a cheaper same-family variant from a snapshot.
			// An admin who needs that lists full model names instead.
			"a same-family variant passes a broad prefix",
			[]string{"gpt-5.1"},
			"gpt-5.1-codex",
			"gpt-5.1-mini",
			true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mapping := responsesRule(CompositeMatchTypeExact, "gpt-5.1", "resp-a")
			mapping.AcceptedResponseModels = tt.accepted

			if got := ResponseModelAccepted(&mapping, tt.sent, tt.response); got != tt.want {
				t.Fatalf("ResponseModelAccepted(%q, %q) = %v, want %v", tt.sent, tt.response, got, tt.want)
			}
		})
	}

	if !ResponseModelAccepted(nil, "gpt-5.1-codex", "gpt-4o-mini") {
		t.Fatal("ResponseModelAccepted(nil, ...) = false, want true")
	}
}

func TestValidateCompositeChannelRejectsMatchTypeOnMessagesComposite(t *testing.T) {
	messagesPool := []UpstreamConfig{{ID: "msg-a", Name: "Claude A", ServiceType: "claude", Status: "active"}}

	upstream := &UpstreamConfig{
		ID:          "composite-msg",
		Name:        "Claude Router",
		ServiceType: "composite",
		CompositeMappings: []CompositeMapping{
			{Pattern: "haiku", MatchType: CompositeMatchTypeExact, TargetChannelID: "msg-a", FailoverChain: []string{"msg-a"}},
			{Pattern: "sonnet", TargetChannelID: "msg-a", FailoverChain: []string{"msg-a"}},
			{Pattern: "opus", TargetChannelID: "msg-a", FailoverChain: []string{"msg-a"}},
		},
	}

	err := ValidateCompositeChannel(upstream, messagesPool, nil)
	if err == nil || !strings.Contains(err.Error(), "matchType is not supported") {
		t.Fatalf("ValidateCompositeChannel() error = %v, want matchType rejection", err)
	}
}

func TestValidateCompositeChannelStillAcceptsLegacyMessagesMappings(t *testing.T) {
	messagesPool := []UpstreamConfig{
		{ID: "msg-a", Name: "Claude A", ServiceType: "claude", Status: "active"},
		{ID: "msg-b", Name: "Claude B", ServiceType: "claude", Status: "active"},
	}

	upstream := &UpstreamConfig{
		ID:          "composite-msg",
		Name:        "Claude Router",
		ServiceType: "composite",
		CompositeMappings: []CompositeMapping{
			{Pattern: "haiku", TargetChannelID: "msg-a", FailoverChain: []string{"msg-b"}},
			{Pattern: "sonnet", TargetChannelID: "msg-a", FailoverChain: []string{"msg-b"}},
			{Pattern: "opus", TargetChannelID: "msg-b", FailoverChain: []string{"msg-a"}},
		},
	}

	if err := ValidateCompositeChannel(upstream, messagesPool, nil); err != nil {
		t.Fatalf("ValidateCompositeChannel() error = %v, want nil", err)
	}
}

func TestResponsesCompositePersistenceRoundTrip(t *testing.T) {
	cfgPath := filepath.Join(t.TempDir(), "config.json")
	cm, err := NewConfigManager(cfgPath)
	if err != nil {
		t.Fatalf("NewConfigManager() failed: %v", err)
	}
	t.Cleanup(func() { _ = cm.Close() })

	for _, name := range []string{"Codex A", "Codex B"} {
		if err := cm.AddResponsesUpstream(UpstreamConfig{
			Name:        name,
			BaseURL:     "https://api.openai.com/v1",
			ServiceType: "responses",
			APIKeys:     []string{"sk-" + name},
		}); err != nil {
			t.Fatalf("AddResponsesUpstream(%s) failed: %v", name, err)
		}
	}

	cfg := cm.GetConfig()
	primaryID := cfg.ResponsesUpstream[0].ID
	backupID := cfg.ResponsesUpstream[1].ID

	composite := UpstreamConfig{
		Name:        "Codex Router",
		ServiceType: "composite",
		CompositeMappings: []CompositeMapping{
			responsesRule(CompositeMatchTypeExact, "gpt-5.1-codex-max", primaryID),
			responsesRule(CompositeMatchTypeFallback, "", backupID),
		},
	}
	if err := cm.AddResponsesUpstream(composite); err != nil {
		t.Fatalf("AddResponsesUpstream(composite) failed: %v", err)
	}

	reloaded, err := NewConfigManager(cfgPath)
	if err != nil {
		t.Fatalf("reload NewConfigManager() failed: %v", err)
	}
	t.Cleanup(func() { _ = reloaded.Close() })

	stored := reloaded.GetConfig().ResponsesUpstream[2]
	if len(stored.CompositeMappings) != 2 {
		t.Fatalf("stored rules = %d, want 2", len(stored.CompositeMappings))
	}
	if stored.CompositeMappings[0].MatchType != CompositeMatchTypeExact {
		t.Fatalf("stored matchType = %q, want exact", stored.CompositeMappings[0].MatchType)
	}
	if stored.CompositeMappings[1].MatchType != CompositeMatchTypeFallback {
		t.Fatalf("stored fallback matchType = %q, want fallback", stored.CompositeMappings[1].MatchType)
	}

	// Update replaces the rule set and revalidates.
	newRules := []CompositeMapping{responsesRule(CompositeMatchTypePrefix, "gpt-5", primaryID)}
	if _, err := cm.UpdateResponsesUpstream(2, UpstreamUpdate{CompositeMappings: newRules}); err != nil {
		t.Fatalf("UpdateResponsesUpstream() failed: %v", err)
	}
	if got := len(cm.GetConfig().ResponsesUpstream[2].CompositeMappings); got != 1 {
		t.Fatalf("rules after update = %d, want 1", got)
	}

	badRules := []CompositeMapping{responsesRule(CompositeMatchTypeExact, "gpt-5.1", "does-not-exist")}
	if _, err := cm.UpdateResponsesUpstream(2, UpstreamUpdate{CompositeMappings: badRules}); err == nil {
		t.Fatal("UpdateResponsesUpstream() with an unknown target error = nil, want validation error")
	}
	if got := len(cm.GetConfig().ResponsesUpstream[2].CompositeMappings); got != 1 {
		t.Fatalf("rules after rejected update = %d, want the previous 1", got)
	}
}

func TestResponsesCompositeMappingsPrunedOnTargetDeletion(t *testing.T) {
	cfgPath := filepath.Join(t.TempDir(), "config.json")
	cm, err := NewConfigManager(cfgPath)
	if err != nil {
		t.Fatalf("NewConfigManager() failed: %v", err)
	}
	t.Cleanup(func() { _ = cm.Close() })

	for _, name := range []string{"Codex A", "Codex B"} {
		if err := cm.AddResponsesUpstream(UpstreamConfig{
			Name:        name,
			BaseURL:     "https://api.openai.com/v1",
			ServiceType: "responses",
			APIKeys:     []string{"sk-" + name},
		}); err != nil {
			t.Fatalf("AddResponsesUpstream(%s) failed: %v", name, err)
		}
	}

	cfg := cm.GetConfig()
	keptID := cfg.ResponsesUpstream[0].ID
	deletedID := cfg.ResponsesUpstream[1].ID

	if err := cm.AddResponsesUpstream(UpstreamConfig{
		Name:        "Codex Router",
		ServiceType: "composite",
		CompositeMappings: []CompositeMapping{
			responsesRule(CompositeMatchTypeExact, "gpt-5.1", keptID),
			responsesRule(CompositeMatchTypePrefix, "gpt-5", deletedID),
		},
	}); err != nil {
		t.Fatalf("AddResponsesUpstream(composite) failed: %v", err)
	}

	// Deleting a channel removes the rules that assign it, and leaves the others alone.
	if _, err := cm.RemoveResponsesUpstream(1); err != nil {
		t.Fatalf("RemoveResponsesUpstream() failed: %v", err)
	}

	stored := cm.GetConfig().ResponsesUpstream[1]
	if !IsCompositeChannel(&stored) {
		t.Fatalf("expected the composite at index 1, got %q", stored.Name)
	}
	if len(stored.CompositeMappings) != 1 {
		t.Fatalf("rules after deletion = %d, want 1", len(stored.CompositeMappings))
	}
	remaining := stored.CompositeMappings[0]
	if remaining.Pattern != "gpt-5.1" {
		t.Fatalf("remaining rule pattern = %q, want gpt-5.1", remaining.Pattern)
	}
	if remaining.TargetChannelID != keptID {
		t.Fatalf("remaining rule target = %q, want the surviving channel", remaining.TargetChannelID)
	}
}
