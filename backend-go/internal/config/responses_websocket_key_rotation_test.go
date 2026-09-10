package config

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sync"
	"testing"
)

// newKeyRotationTestManager builds a ConfigManager from an on-disk config so the
// normalization path runs exactly as it does at startup.
func newKeyRotationTestManager(t *testing.T, cfg Config) *ConfigManager {
	t.Helper()

	configPath := filepath.Join(t.TempDir(), "config.json")
	data, err := json.Marshal(cfg)
	if err != nil {
		t.Fatalf("marshal config: %v", err)
	}
	if err := os.WriteFile(configPath, data, 0644); err != nil {
		t.Fatalf("write config: %v", err)
	}

	cm := &ConfigManager{configFile: configPath}
	if err := cm.loadConfig(); err != nil {
		t.Fatalf("loadConfig() failed: %v", err)
	}
	return cm
}

func TestNormalizeResponsesWebSocketKeyRotation(t *testing.T) {
	tests := []struct {
		name        string
		channelType string
		upstream    UpstreamConfig
		wantEnabled bool
		wantRotate  bool
	}{
		{
			name:        "responses pool with websocket on keeps rotation",
			channelType: "responses",
			upstream: UpstreamConfig{
				ResponsesWebSocketEnabled:     true,
				ResponsesWebSocketKeyRotation: true,
			},
			wantEnabled: true,
			wantRotate:  true,
		},
		{
			name:        "rotation cleared when websocket is off",
			channelType: "responses",
			upstream: UpstreamConfig{
				ResponsesWebSocketEnabled:     false,
				ResponsesWebSocketKeyRotation: true,
			},
			wantEnabled: false,
			wantRotate:  false,
		},
		{
			name:        "rotation cleared for messages pool",
			channelType: "messages",
			upstream: UpstreamConfig{
				ResponsesWebSocketEnabled:     true,
				ResponsesWebSocketKeyRotation: true,
			},
			wantEnabled: false,
			wantRotate:  false,
		},
		{
			name:        "rotation cleared for chat pool",
			channelType: "chat",
			upstream: UpstreamConfig{
				ResponsesWebSocketEnabled:     true,
				ResponsesWebSocketKeyRotation: true,
			},
			wantEnabled: false,
			wantRotate:  false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			upstream := tc.upstream
			normalizeUpstreamResponsesWebSocket(tc.channelType, &upstream)

			if upstream.ResponsesWebSocketEnabled != tc.wantEnabled {
				t.Fatalf("ResponsesWebSocketEnabled = %v, want %v", upstream.ResponsesWebSocketEnabled, tc.wantEnabled)
			}
			if upstream.ResponsesWebSocketKeyRotation != tc.wantRotate {
				t.Fatalf("ResponsesWebSocketKeyRotation = %v, want %v", upstream.ResponsesWebSocketKeyRotation, tc.wantRotate)
			}
		})
	}
}

func TestGetNextResponsesWebSocketAPIKey_RotationDisabledMatchesHTTPPath(t *testing.T) {
	upstream := &UpstreamConfig{
		ID:                        "resp-1",
		Name:                      "No Rotation",
		APIKeys:                   []string{"k1", "k2", "k3"},
		ResponsesWebSocketEnabled: true,
	}
	cm := newKeyRotationTestManager(t, Config{
		ResponsesUpstream:    []UpstreamConfig{*upstream},
		ResponsesLoadBalance: "failover",
	})

	// failover always returns the first key; the WebSocket helper must not diverge.
	for i := 0; i < 5; i++ {
		got, err := cm.GetNextResponsesWebSocketAPIKey(upstream, map[string]bool{})
		if err != nil {
			t.Fatalf("GetNextResponsesWebSocketAPIKey() error: %v", err)
		}
		if got != "k1" {
			t.Fatalf("dial %d selected %q, want k1 (failover unchanged)", i, got)
		}
	}
}

func TestGetNextResponsesWebSocketAPIKey_ConcurrentDialsDrawDistinctKeys(t *testing.T) {
	upstream := &UpstreamConfig{
		ID:                            "resp-rotate",
		Name:                          "Rotating",
		APIKeys:                       []string{"k1", "k2", "k3"},
		ResponsesWebSocketEnabled:     true,
		ResponsesWebSocketKeyRotation: true,
	}
	cm := newKeyRotationTestManager(t, Config{
		ResponsesUpstream:    []UpstreamConfig{*upstream},
		ResponsesLoadBalance: "failover",
	})

	// The production failure is a burst of near-simultaneous dials, so exercise them
	// concurrently rather than in a loop.
	const dials = 3
	var (
		wg   sync.WaitGroup
		mu   sync.Mutex
		seen []string
	)
	for i := 0; i < dials; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			key, err := cm.GetNextResponsesWebSocketAPIKey(upstream, map[string]bool{})
			if err != nil {
				t.Errorf("GetNextResponsesWebSocketAPIKey() error: %v", err)
				return
			}
			mu.Lock()
			seen = append(seen, key)
			mu.Unlock()
		}()
	}
	wg.Wait()

	distinct := map[string]bool{}
	for _, key := range seen {
		distinct[key] = true
	}
	if len(distinct) != dials {
		t.Fatalf("3 concurrent dials drew %d distinct keys (%v), want 3", len(distinct), seen)
	}
}

func TestGetNextResponsesWebSocketAPIKey_CountersArePerChannel(t *testing.T) {
	// The regression this guards: a counter shared across channels makes an
	// A -> B -> A dial sequence hand channel A the same key twice, because the
	// intervening dial to B advances the shared sequence.
	channelA := &UpstreamConfig{
		ID:                            "resp-a",
		Name:                          "A",
		APIKeys:                       []string{"a1", "a2"},
		ResponsesWebSocketEnabled:     true,
		ResponsesWebSocketKeyRotation: true,
	}
	channelB := &UpstreamConfig{
		ID:                            "resp-b",
		Name:                          "B",
		APIKeys:                       []string{"b1", "b2"},
		ResponsesWebSocketEnabled:     true,
		ResponsesWebSocketKeyRotation: true,
	}
	cm := newKeyRotationTestManager(t, Config{
		ResponsesUpstream:    []UpstreamConfig{*channelA, *channelB},
		ResponsesLoadBalance: "failover",
	})

	next := func(upstream *UpstreamConfig) string {
		t.Helper()
		key, err := cm.GetNextResponsesWebSocketAPIKey(upstream, map[string]bool{})
		if err != nil {
			t.Fatalf("GetNextResponsesWebSocketAPIKey() error: %v", err)
		}
		return key
	}

	first := next(channelA)
	next(channelB)
	second := next(channelA)

	if first == second {
		t.Fatalf("interleaved dial to another channel collapsed rotation: channel A got %q twice", first)
	}
}

func TestGetNextResponsesWebSocketAPIKey_SingleKeyStillResolves(t *testing.T) {
	upstream := &UpstreamConfig{
		ID:                            "resp-single",
		Name:                          "Single Key",
		APIKeys:                       []string{"only"},
		ResponsesWebSocketEnabled:     true,
		ResponsesWebSocketKeyRotation: true,
	}
	cm := newKeyRotationTestManager(t, Config{
		ResponsesUpstream:    []UpstreamConfig{*upstream},
		ResponsesLoadBalance: "failover",
	})

	for i := 0; i < 3; i++ {
		got, err := cm.GetNextResponsesWebSocketAPIKey(upstream, map[string]bool{})
		if err != nil {
			t.Fatalf("GetNextResponsesWebSocketAPIKey() error: %v", err)
		}
		if got != "only" {
			t.Fatalf("dial %d selected %q, want only", i, got)
		}
	}
}

func TestGetNextResponsesWebSocketAPIKey_DoesNotDisturbHTTPPath(t *testing.T) {
	// Rotation is scoped to the WebSocket dial site: the HTTP Responses path must
	// keep honouring keyLoadBalance so prompt-cache locality is preserved there.
	upstream := &UpstreamConfig{
		ID:                            "resp-scoped",
		Name:                          "Scoped",
		APIKeys:                       []string{"k1", "k2", "k3"},
		ResponsesWebSocketEnabled:     true,
		ResponsesWebSocketKeyRotation: true,
		KeyLoadBalance:                "failover",
	}
	cm := newKeyRotationTestManager(t, Config{
		ResponsesUpstream:    []UpstreamConfig{*upstream},
		ResponsesLoadBalance: "failover",
	})

	for i := 0; i < 4; i++ {
		if _, err := cm.GetNextResponsesWebSocketAPIKey(upstream, map[string]bool{}); err != nil {
			t.Fatalf("GetNextResponsesWebSocketAPIKey() error: %v", err)
		}
		got, err := cm.GetNextResponsesAPIKey(upstream, map[string]bool{})
		if err != nil {
			t.Fatalf("GetNextResponsesAPIKey() error: %v", err)
		}
		if got != "k1" {
			t.Fatalf("HTTP path selected %q after %d WebSocket dials, want k1", got, i+1)
		}
	}
}

func TestConfigManagerLoadConfig_ClearsKeyRotationWhenWebSocketOff(t *testing.T) {
	cm := newKeyRotationTestManager(t, Config{
		ResponsesUpstream: []UpstreamConfig{
			{
				ID:                            "resp-on",
				Name:                          "WebSocket On",
				BaseURL:                       "https://example.com/v1/responses",
				ServiceType:                   "responses",
				Status:                        "active",
				ResponsesWebSocketEnabled:     true,
				ResponsesWebSocketKeyRotation: true,
			},
			{
				ID:                            "resp-off",
				Name:                          "WebSocket Off",
				BaseURL:                       "https://example.com/v1/responses",
				ServiceType:                   "responses",
				Status:                        "active",
				ResponsesWebSocketEnabled:     false,
				ResponsesWebSocketKeyRotation: true,
			},
		},
		ResponsesLoadBalance: "failover",
	})

	want := map[string]bool{"resp-on": true, "resp-off": false}
	for _, upstream := range cm.GetConfig().ResponsesUpstream {
		if got := upstream.ResponsesWebSocketKeyRotation; got != want[upstream.ID] {
			t.Fatalf("%s ResponsesWebSocketKeyRotation = %v, want %v", upstream.ID, got, want[upstream.ID])
		}
	}
}

func TestDBRoundTrip_ResponsesWebSocketKeyRotation(t *testing.T) {
	// Guards the persistence path end to end: insert, select, scan, and update all
	// had to shift placeholder positions to make room for the new column, so an
	// in-memory-only test would not catch a misaligned argument list.
	dbStorage, db := newConfigTestDBStorage(t)
	defer db.Close()

	cfg := Config{
		Upstream:          []UpstreamConfig{},
		LoadBalance:       "failover",
		GeminiUpstream:    []UpstreamConfig{},
		GeminiLoadBalance: "failover",
		ChatUpstream:      []UpstreamConfig{},
		ChatLoadBalance:   "failover",
		ResponsesUpstream: []UpstreamConfig{
			{
				ID:                            "resp-rotate",
				Name:                          "Rotating",
				BaseURL:                       "https://example.com/v1/responses",
				ServiceType:                   "responses",
				Status:                        "active",
				APIKeys:                       []string{"k1", "k2"},
				ResponsesWebSocketEnabled:     true,
				ResponsesWebSocketKeyRotation: true,
			},
			{
				ID:                            "resp-plain",
				Name:                          "Plain",
				BaseURL:                       "https://example.com/v1/responses",
				ServiceType:                   "responses",
				Status:                        "active",
				APIKeys:                       []string{"k3"},
				ResponsesWebSocketEnabled:     true,
				ResponsesWebSocketKeyRotation: false,
			},
		},
		ResponsesLoadBalance: "failover",
	}

	if err := dbStorage.SaveConfigToDB(&cfg); err != nil {
		t.Fatalf("SaveConfigToDB() failed: %v", err)
	}
	loaded, err := dbStorage.LoadConfigFromDB()
	if err != nil {
		t.Fatalf("LoadConfigFromDB() failed: %v", err)
	}

	want := map[string]bool{"resp-rotate": true, "resp-plain": false}
	if len(loaded.ResponsesUpstream) != len(want) {
		t.Fatalf("loaded %d responses channels, want %d", len(loaded.ResponsesUpstream), len(want))
	}
	for _, upstream := range loaded.ResponsesUpstream {
		expected, ok := want[upstream.ID]
		if !ok {
			t.Fatalf("unexpected channel %q", upstream.ID)
		}
		if got := upstream.ResponsesWebSocketKeyRotation; got != expected {
			t.Fatalf("%s ResponsesWebSocketKeyRotation = %v, want %v", upstream.ID, got, expected)
		}
		// Neighbouring columns must not have shifted.
		if !upstream.ResponsesWebSocketEnabled {
			t.Fatalf("%s ResponsesWebSocketEnabled = false, want true", upstream.ID)
		}
		if upstream.ServiceType != "responses" {
			t.Fatalf("%s ServiceType = %q, want responses", upstream.ID, upstream.ServiceType)
		}
	}

	// Updating an existing row goes through a different statement than the insert.
	loaded.ResponsesUpstream[0].ResponsesWebSocketKeyRotation = false
	loaded.ResponsesUpstream[1].ResponsesWebSocketKeyRotation = true
	if err := dbStorage.SaveConfigToDB(loaded); err != nil {
		t.Fatalf("SaveConfigToDB() update failed: %v", err)
	}
	reloaded, err := dbStorage.LoadConfigFromDB()
	if err != nil {
		t.Fatalf("LoadConfigFromDB() after update failed: %v", err)
	}
	for _, upstream := range reloaded.ResponsesUpstream {
		expected := upstream.ID == "resp-plain"
		if got := upstream.ResponsesWebSocketKeyRotation; got != expected {
			t.Fatalf("after update %s ResponsesWebSocketKeyRotation = %v, want %v", upstream.ID, got, expected)
		}
	}
}
