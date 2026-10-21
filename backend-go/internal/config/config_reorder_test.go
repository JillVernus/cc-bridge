package config

import (
	"path/filepath"
	"sort"
	"testing"
)

func TestReorderGeminiUpstreamsAllowsPartialListAndKeepsArrayOrder(t *testing.T) {
	cm := &ConfigManager{
		configFile: filepath.Join(t.TempDir(), "config.json"),
		config: Config{
			GeminiUpstream: []UpstreamConfig{
				{Index: 0, ID: "gem-a", Name: "gemini-a", Status: "active", Priority: 1},
				{Index: 1, ID: "gem-b", Name: "gemini-b", Status: "disabled"},
				{Index: 2, ID: "gem-c", Name: "gemini-c", Status: "active", Priority: 2},
			},
		},
	}

	// The UI only sends the channels it displays, so the disabled one is absent.
	if err := cm.ReorderGeminiUpstreams([]int{2, 0}); err != nil {
		t.Fatalf("ReorderGeminiUpstreams() failed: %v", err)
	}

	cfg := cm.GetConfig()
	wantNames := []string{"gemini-a", "gemini-b", "gemini-c"}
	for i, want := range wantNames {
		if cfg.GeminiUpstream[i].Name != want {
			t.Fatalf("GeminiUpstream[%d].Name = %q, want %q (the array must not move)", i, cfg.GeminiUpstream[i].Name, want)
		}
		if cfg.GeminiUpstream[i].Index != i {
			t.Fatalf("GeminiUpstream[%d].Index = %d, want %d", i, cfg.GeminiUpstream[i].Index, i)
		}
	}

	// Priority must reflect the requested order, overwriting the old values.
	if got := GetChannelPriority(&cfg.GeminiUpstream[2], 2); got != 1 {
		t.Fatalf("priority of gemini-c = %d, want 1", got)
	}
	if got := GetChannelPriority(&cfg.GeminiUpstream[0], 0); got != 2 {
		t.Fatalf("priority of gemini-a = %d, want 2", got)
	}
	// A channel the caller did not list keeps its priority untouched.
	if got := cfg.GeminiUpstream[1].Priority; got != 0 {
		t.Fatalf("priority of unlisted gemini-b = %d, want 0", got)
	}
}

func TestReorderChatUpstreamsAllowsPartialListAndKeepsArrayOrder(t *testing.T) {
	cm := &ConfigManager{
		configFile: filepath.Join(t.TempDir(), "config.json"),
		config: Config{
			ChatUpstream: []UpstreamConfig{
				{Index: 0, ID: "chat-a", Name: "chat-a", Status: "active", Priority: 3},
				{Index: 1, ID: "chat-b", Name: "chat-b", Status: "disabled"},
				{Index: 2, ID: "chat-c", Name: "chat-c", Status: "active", Priority: 1},
			},
		},
	}

	if err := cm.ReorderChatUpstreams([]int{0, 2}); err != nil {
		t.Fatalf("ReorderChatUpstreams() failed: %v", err)
	}

	cfg := cm.GetConfig()
	wantNames := []string{"chat-a", "chat-b", "chat-c"}
	for i, want := range wantNames {
		if cfg.ChatUpstream[i].Name != want {
			t.Fatalf("ChatUpstream[%d].Name = %q, want %q (the array must not move)", i, cfg.ChatUpstream[i].Name, want)
		}
		if cfg.ChatUpstream[i].Index != i {
			t.Fatalf("ChatUpstream[%d].Index = %d, want %d", i, cfg.ChatUpstream[i].Index, i)
		}
	}

	if got := GetChannelPriority(&cfg.ChatUpstream[0], 0); got != 1 {
		t.Fatalf("priority of chat-a = %d, want 1", got)
	}
	if got := GetChannelPriority(&cfg.ChatUpstream[2], 2); got != 2 {
		t.Fatalf("priority of chat-c = %d, want 2", got)
	}
	if got := cfg.ChatUpstream[1].Priority; got != 0 {
		t.Fatalf("priority of unlisted chat-b = %d, want 0", got)
	}
}

func TestReorderPoolUpstreamsRejectsInvalidOrders(t *testing.T) {
	tests := []struct {
		name  string
		order []int
	}{
		{name: "empty", order: nil},
		{name: "out of range", order: []int{0, 3}},
		{name: "negative", order: []int{-1}},
		{name: "duplicate", order: []int{1, 1}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			geminiCM := &ConfigManager{
				configFile: filepath.Join(t.TempDir(), "config.json"),
				config: Config{GeminiUpstream: []UpstreamConfig{
					{Index: 0, ID: "gem-a", Name: "gemini-a"},
					{Index: 1, ID: "gem-b", Name: "gemini-b"},
					{Index: 2, ID: "gem-c", Name: "gemini-c"},
				}},
			}
			if err := geminiCM.ReorderGeminiUpstreams(tt.order); err == nil {
				t.Fatalf("ReorderGeminiUpstreams(%v) returned no error", tt.order)
			}

			chatCM := &ConfigManager{
				configFile: filepath.Join(t.TempDir(), "config.json"),
				config: Config{ChatUpstream: []UpstreamConfig{
					{Index: 0, ID: "chat-a", Name: "chat-a"},
					{Index: 1, ID: "chat-b", Name: "chat-b"},
					{Index: 2, ID: "chat-c", Name: "chat-c"},
				}},
			}
			if err := chatCM.ReorderChatUpstreams(tt.order); err == nil {
				t.Fatalf("ReorderChatUpstreams(%v) returned no error", tt.order)
			}
		})
	}
}

func TestReorderChatUpstreamsPersistsPriorityToDatabase(t *testing.T) {
	dbStorage, db := newConfigTestDBStorage(t)
	defer db.Close()

	cfg := Config{
		Upstream:             []UpstreamConfig{},
		LoadBalance:          "failover",
		ResponsesUpstream:    []UpstreamConfig{},
		ResponsesLoadBalance: "failover",
		GeminiUpstream:       []UpstreamConfig{},
		GeminiLoadBalance:    "failover",
		ChatLoadBalance:      "failover",
		UserAgent:            GetDefaultUserAgentConfig(),
		ChatUpstream: []UpstreamConfig{
			{ID: "chat-a", Name: "chat-a", BaseURL: "https://a.example.com/v1", ServiceType: "openai", APIKeys: []string{"key-a"}, Status: "active"},
			{ID: "chat-b", Name: "chat-b", BaseURL: "https://b.example.com/v1", ServiceType: "openai", APIKeys: []string{"key-b"}, Status: "active"},
			{ID: "chat-c", Name: "chat-c", BaseURL: "https://c.example.com/v1", ServiceType: "openai", APIKeys: []string{"key-c"}, Status: "active"},
		},
	}

	if err := dbStorage.SaveConfigToDB(&cfg); err != nil {
		t.Fatalf("SaveConfigToDB() failed: %v", err)
	}

	cm := &ConfigManager{
		configFile: filepath.Join(t.TempDir(), "config.json"),
		config:     cfg,
	}
	cm.SetDBStorage(dbStorage)

	if got := len(cm.GetConfig().ChatUpstream); got != 3 {
		t.Fatalf("config loaded from the database has %d Chat channels, want 3", got)
	}

	if err := cm.ReorderChatUpstreams([]int{2, 0, 1}); err != nil {
		t.Fatalf("ReorderChatUpstreams() failed: %v", err)
	}

	// Reload through the storage layer, as a restart would.
	loaded, err := dbStorage.LoadConfigFromDB()
	if err != nil {
		t.Fatalf("LoadConfigFromDB() failed: %v", err)
	}
	if len(loaded.ChatUpstream) != 3 {
		t.Fatalf("reloaded %d Chat channels, want 3", len(loaded.ChatUpstream))
	}

	type orderedChannel struct {
		name     string
		priority int
	}
	ordered := make([]orderedChannel, len(loaded.ChatUpstream))
	for i := range loaded.ChatUpstream {
		ordered[i] = orderedChannel{
			name:     loaded.ChatUpstream[i].Name,
			priority: GetChannelPriority(&loaded.ChatUpstream[i], i),
		}
	}
	sort.Slice(ordered, func(i, j int) bool { return ordered[i].priority < ordered[j].priority })

	wantOrder := []string{"chat-c", "chat-a", "chat-b"}
	for i, want := range wantOrder {
		if ordered[i].name != want {
			t.Fatalf("channel at position %d after reload = %q, want %q", i, ordered[i].name, want)
		}
	}
}
