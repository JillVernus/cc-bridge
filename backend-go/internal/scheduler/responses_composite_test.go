package scheduler

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/JillVernus/cc-bridge/internal/config"
	"github.com/JillVernus/cc-bridge/internal/metrics"
	"github.com/JillVernus/cc-bridge/internal/session"
)

func newResponsesCompositeScheduler(t *testing.T, cfg config.Config) *ChannelScheduler {
	t.Helper()

	cfgPath := filepath.Join(t.TempDir(), "config.json")
	b, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		t.Fatalf("marshal config: %v", err)
	}
	if err := os.WriteFile(cfgPath, b, 0644); err != nil {
		t.Fatalf("write config: %v", err)
	}

	cfgManager, err := config.NewConfigManager(cfgPath)
	if err != nil {
		t.Fatalf("NewConfigManager: %v", err)
	}
	t.Cleanup(func() { _ = cfgManager.Close() })

	traceAffinity := session.NewTraceAffinityManager()
	t.Cleanup(traceAffinity.Stop)

	return NewChannelScheduler(cfgManager, metrics.NewMetricsManager(), metrics.NewMetricsManager(), traceAffinity)
}

func responsesCompositeRule(matchType, pattern, targetModel, primary string, backups ...string) config.CompositeMapping {
	mapping := config.CompositeMapping{
		MatchType:       matchType,
		Pattern:         pattern,
		TargetModel:     targetModel,
		TargetPool:      config.CompositeTargetPoolResponses,
		TargetChannelID: primary,
	}
	for _, backup := range backups {
		mapping.FailoverTargets = append(mapping.FailoverTargets, config.CompositeTargetRef{
			Pool:      config.CompositeTargetPoolResponses,
			ChannelID: backup,
		})
	}
	return mapping
}

func responsesCompositeConfig(mappings ...config.CompositeMapping) config.Config {
	return config.Config{
		LoadBalance:          "failover",
		ResponsesLoadBalance: "failover",
		ResponsesUpstream: []config.UpstreamConfig{
			{
				ID:                "composite-1",
				Name:              "Codex Router",
				ServiceType:       "composite",
				Status:            "active",
				Priority:          1,
				CompositeMappings: mappings,
			},
			{ID: "resp-a", Name: "Codex A", ServiceType: "responses", Status: "active", Priority: 2, APIKeys: []string{"sk-a"}},
			{ID: "resp-b", Name: "Codex B", ServiceType: "responses", Status: "active", Priority: 3, APIKeys: []string{"sk-b"}},
		},
	}
}

func TestSelectChannel_ResponsesCompositeRoutesByExactThenPrefixThenFallback(t *testing.T) {
	s := newResponsesCompositeScheduler(t, responsesCompositeConfig(
		responsesCompositeRule(config.CompositeMatchTypeExact, "gpt-5.1-codex-max", "", "resp-b"),
		responsesCompositeRule(config.CompositeMatchTypePrefix, "gpt-5", "", "resp-a"),
		responsesCompositeRule(config.CompositeMatchTypeFallback, "", "gpt-5.1", "resp-b"),
	))

	tests := []struct {
		name          string
		model         string
		wantChannel   string
		wantResolved  string
		wantComposite string
	}{
		{"exact rule", "gpt-5.1-codex-max", "Codex B", "gpt-5.1-codex-max", "Codex Router"},
		{"prefix rule", "gpt-5.2", "Codex A", "gpt-5.2", "Codex Router"},
		{"fallback rule with target model override", "o3-mini", "Codex B", "gpt-5.1", "Codex Router"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			selection, err := s.SelectChannel(context.Background(), "", map[int]bool{}, true, nil, tt.model)
			if err != nil {
				t.Fatalf("SelectChannel(%q) error = %v", tt.model, err)
			}
			if selection.Upstream.Name != tt.wantChannel {
				t.Fatalf("target = %q, want %q", selection.Upstream.Name, tt.wantChannel)
			}
			if selection.ResolvedModel != tt.wantResolved {
				t.Fatalf("resolved model = %q, want %q", selection.ResolvedModel, tt.wantResolved)
			}
			if selection.CompositeUpstream == nil || selection.CompositeUpstream.Name != tt.wantComposite {
				t.Fatalf("composite attribution = %v, want %q", selection.CompositeUpstream, tt.wantComposite)
			}
			if selection.CompositeChannelIndex != 0 {
				t.Fatalf("composite index = %d, want 0", selection.CompositeChannelIndex)
			}
		})
	}
}

func TestSelectChannel_ResponsesCompositeRejectsUnmatchedModel(t *testing.T) {
	s := newResponsesCompositeScheduler(t, responsesCompositeConfig(
		responsesCompositeRule(config.CompositeMatchTypeExact, "gpt-5.1", "", "resp-a"),
	))

	_, err := s.SelectChannel(context.Background(), "", map[int]bool{}, true, nil, "claude-opus-4")
	if err == nil {
		t.Fatal("SelectChannel() error = nil, want a rejection for the unmatched model")
	}
	if !errors.Is(err, ErrCompositeNoRouteForModel) {
		t.Fatalf("SelectChannel() error = %v, want ErrCompositeNoRouteForModel", err)
	}
}

// An explicit rule assigns one channel. When that channel is unusable, selection returns
// a terminal error rather than substituting another channel or falling through to an
// unrelated top-level one.
func TestSelectChannel_ResponsesCompositeDoesNotSubstituteUnavailableTarget(t *testing.T) {
	s := newResponsesCompositeScheduler(t, responsesCompositeConfig(
		responsesCompositeRule(config.CompositeMatchTypeExact, "gpt-5.1", "", "resp-a"),
	))

	// Index 1 is resp-a; mark it failed for this request. Codex B stays healthy.
	selection, err := s.SelectChannel(context.Background(), "", map[int]bool{1: true}, true, nil, "gpt-5.1")
	if err == nil {
		t.Fatalf("SelectChannel() picked %q, want a terminal error", selection.Upstream.Name)
	}
	if !errors.Is(err, ErrCompositeTargetUnavailable) {
		t.Fatalf("SelectChannel() error = %v, want ErrCompositeTargetUnavailable", err)
	}
}

// An explicit rule routes to its primary channel and, when that one is unusable, to the
// backups the rule declares — in the order it declares them.
func TestSelectChannel_ResponsesCompositeFallsOverToDeclaredBackup(t *testing.T) {
	s := newResponsesCompositeScheduler(t, responsesCompositeConfig(
		responsesCompositeRule(config.CompositeMatchTypeExact, "gpt-5.1", "", "resp-a", "resp-b"),
	))

	// Healthy: the primary is chosen, and the backup is left on the chain for a retry.
	ok, err := s.SelectChannel(context.Background(), "", map[int]bool{}, true, nil, "gpt-5.1")
	if err != nil {
		t.Fatalf("SelectChannel() error = %v", err)
	}
	if ok.Upstream.Name != "Codex A" {
		t.Fatalf("target = %q, want Codex A", ok.Upstream.Name)
	}
	if len(ok.FailoverChain) != 1 || ok.FailoverChain[0].ChannelID != "resp-b" {
		t.Fatalf("FailoverChain = %v, want the declared backup resp-b", ok.FailoverChain)
	}
	if ok.FailoverChainIndex != 0 {
		t.Fatalf("FailoverChainIndex = %d, want 0 for the primary", ok.FailoverChainIndex)
	}

	// Index 1 is resp-a; with the primary unusable the rule's own backup takes over.
	over, err := s.SelectChannel(context.Background(), "", map[int]bool{1: true}, true, nil, "gpt-5.1")
	if err != nil {
		t.Fatalf("SelectChannel() error = %v, want a fall over to the declared backup", err)
	}
	if over.Upstream.Name != "Codex B" {
		t.Fatalf("target = %q, want Codex B", over.Upstream.Name)
	}
	if over.FailoverChainIndex != 1 {
		t.Fatalf("FailoverChainIndex = %d, want 1 for the first backup", over.FailoverChainIndex)
	}
	if len(over.FailoverChain) != 0 {
		t.Fatalf("FailoverChain = %v, want empty once the last backup is in use", over.FailoverChain)
	}
}

// Exhausting every channel a rule names is still terminal: the request fails rather than
// falling through to a channel the rule never assigned.
func TestSelectChannel_ResponsesCompositeExhaustedChainIsTerminal(t *testing.T) {
	s := newResponsesCompositeScheduler(t, responsesCompositeConfig(
		responsesCompositeRule(config.CompositeMatchTypeExact, "gpt-5.1", "", "resp-a", "resp-b"),
	))

	selection, err := s.SelectChannel(context.Background(), "", map[int]bool{1: true, 2: true}, true, nil, "gpt-5.1")
	if err == nil {
		t.Fatalf("SelectChannel() picked %q, want a terminal error", selection.Upstream.Name)
	}
	if !errors.Is(err, ErrCompositeTargetUnavailable) {
		t.Fatalf("SelectChannel() error = %v, want ErrCompositeTargetUnavailable", err)
	}
}

func TestSelectChannelDeferredComposite_LeavesCompositeUnresolved(t *testing.T) {
	s := newResponsesCompositeScheduler(t, responsesCompositeConfig(
		responsesCompositeRule(config.CompositeMatchTypeExact, "gpt-5.1", "gpt-5.1-codex", "resp-a"),
	))

	deferred, err := s.SelectChannelDeferredComposite(context.Background(), "", map[int]bool{1: true, 2: true}, true, nil)
	if err != nil {
		t.Fatalf("SelectChannelDeferredComposite() error = %v", err)
	}
	if !config.IsCompositeChannel(deferred.Upstream) {
		t.Fatalf("deferred selection = %q, want the composite channel", deferred.Upstream.Name)
	}

	resolved, err := s.ResolveCompositeForModel(deferred, "gpt-5.1", true, map[int]bool{}, nil)
	if err != nil {
		t.Fatalf("ResolveCompositeForModel() error = %v", err)
	}
	if resolved.Upstream.Name != "Codex A" {
		t.Fatalf("resolved target = %q, want Codex A", resolved.Upstream.Name)
	}
	if resolved.ResolvedModel != "gpt-5.1-codex" {
		t.Fatalf("resolved model = %q, want gpt-5.1-codex", resolved.ResolvedModel)
	}

	if _, err := s.ResolveCompositeForModel(deferred, "unknown-model", true, map[int]bool{}, nil); !errors.Is(err, ErrCompositeNoRouteForModel) {
		t.Fatalf("ResolveCompositeForModel(unknown) error = %v, want ErrCompositeNoRouteForModel", err)
	}
}

func TestResolveCompositeForModel_HonorsTargetFilter(t *testing.T) {
	cfg := responsesCompositeConfig(
		responsesCompositeRule(config.CompositeMatchTypeExact, "gpt-5.1", "", "resp-a"),
		responsesCompositeRule(config.CompositeMatchTypeExact, "gpt-5.1-mini", "", "resp-b"),
	)
	cfg.ResponsesUpstream[2].ResponsesWebSocketEnabled = true // only Codex B supports the transport
	s := newResponsesCompositeScheduler(t, cfg)

	deferred, err := s.SelectChannelDeferredComposite(context.Background(), "", map[int]bool{1: true, 2: true}, true, nil)
	if err != nil {
		t.Fatalf("SelectChannelDeferredComposite() error = %v", err)
	}

	filter := func(u *config.UpstreamConfig, _ string) bool { return u != nil && u.ResponsesWebSocketEnabled }

	// The model assigned to the transport-capable channel resolves.
	resolved, err := s.ResolveCompositeForModel(deferred, "gpt-5.1-mini", true, nil, filter)
	if err != nil {
		t.Fatalf("ResolveCompositeForModel() error = %v", err)
	}
	if resolved.Upstream.Name != "Codex B" {
		t.Fatalf("filtered target = %q, want Codex B", resolved.Upstream.Name)
	}

	// A model assigned to a channel the filter rejects is refused, not redirected to the
	// capable one.
	if picked, err := s.ResolveCompositeForModel(deferred, "gpt-5.1", true, nil, filter); err == nil {
		t.Fatalf("filtered-out target was substituted with %q", picked.Upstream.Name)
	} else if !errors.Is(err, ErrCompositeTargetUnavailable) {
		t.Fatalf("error = %v, want ErrCompositeTargetUnavailable", err)
	}
}

// Responses composites written before explicit match types existed declare none and
// must keep contains matching plus the historical fall-through on no match.
func TestSelectChannel_LegacyResponsesCompositeKeepsContainsMatching(t *testing.T) {
	cfg := responsesCompositeConfig(config.CompositeMapping{
		Pattern:         "codex",
		TargetPool:      config.CompositeTargetPoolResponses,
		TargetChannelID: "resp-b",
	})
	s := newResponsesCompositeScheduler(t, cfg)

	selection, err := s.SelectChannel(context.Background(), "", map[int]bool{}, true, nil, "gpt-5.1-codex-max")
	if err != nil {
		t.Fatalf("SelectChannel() error = %v", err)
	}
	if selection.Upstream.Name != "Codex B" {
		t.Fatalf("contains-matched target = %q, want Codex B", selection.Upstream.Name)
	}

	fallThrough, err := s.SelectChannel(context.Background(), "", map[int]bool{}, true, nil, "gpt-4o")
	if err != nil {
		t.Fatalf("SelectChannel(unmatched legacy) error = %v, want the legacy fall-through", err)
	}
	if fallThrough.CompositeUpstream != nil {
		t.Fatal("expected a direct selection after legacy fall-through")
	}
}

func TestSelectChannel_MessagesCompositeKeepsContainsMatching(t *testing.T) {
	cfg := config.Config{
		LoadBalance: "failover",
		Upstream: []config.UpstreamConfig{
			{
				ID:          "composite-msg",
				Name:        "Claude Router",
				ServiceType: "composite",
				Status:      "active",
				Priority:    1,
				CompositeMappings: []config.CompositeMapping{
					{Pattern: "haiku", TargetChannelID: "msg-a", FailoverChain: []string{"msg-b"}},
					{Pattern: "sonnet", TargetChannelID: "msg-b", FailoverChain: []string{"msg-a"}},
					{Pattern: "opus", TargetChannelID: "msg-a", FailoverChain: []string{"msg-b"}},
				},
			},
			{ID: "msg-a", Name: "Claude A", ServiceType: "claude", Status: "active", Priority: 2, APIKeys: []string{"sk-a"}},
			{ID: "msg-b", Name: "Claude B", ServiceType: "claude", Status: "active", Priority: 3, APIKeys: []string{"sk-b"}},
		},
	}
	s := newResponsesCompositeScheduler(t, cfg)

	selection, err := s.SelectChannel(context.Background(), "", map[int]bool{}, false, nil, "claude-sonnet-4-5-20260929")
	if err != nil {
		t.Fatalf("SelectChannel() error = %v", err)
	}
	if selection.Upstream.Name != "Claude B" {
		t.Fatalf("contains-matched target = %q, want Claude B", selection.Upstream.Name)
	}
	if selection.ResolvedModel != "claude-sonnet-4-5-20260929" {
		t.Fatalf("resolved model = %q, want the incoming model", selection.ResolvedModel)
	}
}

func TestSelectChannel_MessagesCompositeUnmatchedStillFallsThrough(t *testing.T) {
	cfg := config.Config{
		LoadBalance: "failover",
		Upstream: []config.UpstreamConfig{
			{
				ID:          "composite-msg",
				Name:        "Claude Router",
				ServiceType: "composite",
				Status:      "active",
				Priority:    1,
				CompositeMappings: []config.CompositeMapping{
					{Pattern: "haiku", TargetChannelID: "msg-a", FailoverChain: []string{"msg-a"}},
				},
			},
			{ID: "msg-a", Name: "Claude A", ServiceType: "claude", Status: "active", Priority: 2, APIKeys: []string{"sk-a"}},
		},
	}
	s := newResponsesCompositeScheduler(t, cfg)

	selection, err := s.SelectChannel(context.Background(), "", map[int]bool{}, false, nil, "gpt-4o")
	if err != nil {
		t.Fatalf("SelectChannel() error = %v, want the legacy fall-through to a direct channel", err)
	}
	if selection.Upstream.Name != "Claude A" {
		t.Fatalf("fall-through target = %q, want Claude A", selection.Upstream.Name)
	}
	if selection.CompositeUpstream != nil {
		t.Fatal("expected a direct (non-composite) selection after fall-through")
	}
}

func TestNeedsFailoverRouting(t *testing.T) {
	keyed := func(id, status string) config.UpstreamConfig {
		return config.UpstreamConfig{ID: id, Name: id, BaseURL: "http://127.0.0.1", ServiceType: "responses", Status: status, APIKeys: []string{"synthetic"}}
	}
	composite := func(status string) config.UpstreamConfig {
		return config.UpstreamConfig{ID: "composite", Name: "composite", ServiceType: "composite", Status: status, CompositeMappings: []config.CompositeMapping{
			responsesCompositeRule(config.CompositeMatchTypeExact, "gpt-5.1", "", "target", "backup"),
		}}
	}
	target, backup := keyed("target", "disabled"), keyed("backup", "disabled")

	tests := []struct {
		name     string
		channels []config.UpstreamConfig
		model    string
		want     bool
	}{
		{"no active channel", []config.UpstreamConfig{target, backup}, "gpt-5.1", false},
		{"one ordinary channel", []config.UpstreamConfig{keyed("only", "active"), target, backup}, "gpt-5.1", false},
		{"two ordinary channels", []config.UpstreamConfig{keyed("a", "active"), keyed("b", "active")}, "gpt-5.1", true},
		{"only a composite, model has a rule", []config.UpstreamConfig{composite("active"), target, backup}, "gpt-5.1", true},
		{"only a composite, model has no rule", []config.UpstreamConfig{composite("active"), target, backup}, "gpt-4o", false},
		{"only a paused composite", []config.UpstreamConfig{composite("suspended"), target, backup}, "gpt-5.1", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := newResponsesCompositeScheduler(t, config.Config{ResponsesUpstream: tt.channels, ResponsesLoadBalance: "failover"})
			if got := s.NeedsFailoverRouting(true, tt.model); got != tt.want {
				t.Fatalf("NeedsFailoverRouting(%q) = %v, want %v", tt.model, got, tt.want)
			}
		})
	}
}
