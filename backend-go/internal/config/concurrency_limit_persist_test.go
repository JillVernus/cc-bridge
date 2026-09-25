package config

import "testing"

// The concurrency fields survive both the insert and the update statement, in every pool
func TestDBConfigStorage_ConcurrencyLimitRoundTrip(t *testing.T) {
	dbStorage, db := newConfigTestDBStorage(t)
	defer db.Close()

	channel := func(id string) UpstreamConfig {
		return UpstreamConfig{ID: id, Name: id, ServiceType: "openai", BaseURL: "https://example.com", APIKeys: []string{"k"}, Status: "active",
			MaxConcurrent: 2, ConcurrencyQueueEnabled: true, ConcurrencyQueueTimeout: 90}
	}
	cfg := Config{
		Upstream:          []UpstreamConfig{channel("msg")},
		ResponsesUpstream: []UpstreamConfig{channel("resp")},
		GeminiUpstream:    []UpstreamConfig{channel("gem")},
		ChatUpstream:      []UpstreamConfig{channel("chat")},
	}

	pools := func(c *Config) map[string][]UpstreamConfig {
		return map[string][]UpstreamConfig{"messages": c.Upstream, "responses": c.ResponsesUpstream, "gemini": c.GeminiUpstream, "chat": c.ChatUpstream}
	}

	tests := []struct {
		name   string
		mutate func(u *UpstreamConfig)
	}{
		{name: "insert", mutate: func(u *UpstreamConfig) {}},
		{name: "update", mutate: func(u *UpstreamConfig) {
			u.MaxConcurrent, u.ConcurrencyQueueEnabled, u.ConcurrencyQueueTimeout = 5, false, 0
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			for _, channels := range pools(&cfg) {
				tt.mutate(&channels[0])
			}
			if err := dbStorage.SaveConfigToDB(&cfg); err != nil {
				t.Fatalf("SaveConfigToDB() failed: %v", err)
			}
			loaded, err := dbStorage.LoadConfigFromDB()
			if err != nil {
				t.Fatalf("LoadConfigFromDB() failed: %v", err)
			}
			for pool, channels := range pools(loaded) {
				want := pools(&cfg)[pool][0]
				if len(channels) != 1 {
					t.Fatalf("%s: loaded %d channels, want 1", pool, len(channels))
				}
				got := channels[0]
				if got.MaxConcurrent != want.MaxConcurrent || got.ConcurrencyQueueEnabled != want.ConcurrencyQueueEnabled || got.ConcurrencyQueueTimeout != want.ConcurrencyQueueTimeout {
					t.Fatalf("%s: got (%d, %v, %d), want (%d, %v, %d)", pool,
						got.MaxConcurrent, got.ConcurrencyQueueEnabled, got.ConcurrencyQueueTimeout,
						want.MaxConcurrent, want.ConcurrencyQueueEnabled, want.ConcurrencyQueueTimeout)
				}
			}
		})
	}
}

func TestConfigManager_ConcurrencyLimit(t *testing.T) {
	cm := &ConfigManager{config: Config{
		Upstream:          []UpstreamConfig{{ID: "shared", MaxConcurrent: 1}},
		ResponsesUpstream: []UpstreamConfig{{ID: "shared", MaxConcurrent: 2}},
		GeminiUpstream:    []UpstreamConfig{{ID: "gem"}},
		ChatUpstream:      []UpstreamConfig{{ID: "chat", MaxConcurrent: 4}},
	}}

	tests := []struct {
		pool, id   string
		wantLimit  int
		wantExists bool
	}{
		{"messages", "shared", 1, true},
		{"responses", "shared", 2, true}, // IDs are only unique within a pool
		{"gemini", "gem", 0, true},
		{"chat", "chat", 4, true},
		{"chat", "gone", 0, false},
		{"unknown", "chat", 0, false},
	}
	for _, tt := range tests {
		t.Run(tt.pool+"/"+tt.id, func(t *testing.T) {
			limit, exists := cm.ConcurrencyLimit(tt.pool, tt.id)
			if limit != tt.wantLimit || exists != tt.wantExists {
				t.Fatalf("ConcurrencyLimit(%q, %q) = (%d, %v), want (%d, %v)", tt.pool, tt.id, limit, exists, tt.wantLimit, tt.wantExists)
			}
		})
	}
}
