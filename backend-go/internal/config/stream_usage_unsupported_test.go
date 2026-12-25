package config

import "testing"

func TestStreamUsageUnsupportedSurvivesSaveAndLoad(t *testing.T) {
	storage, db := newConfigTestDBStorage(t)
	defer db.Close()

	channel := func(id string) []UpstreamConfig {
		return []UpstreamConfig{{ID: id, Name: id, BaseURL: "https://example.com", ServiceType: "openai", APIKeys: []string{"k"}, StreamUsageUnsupported: true}}
	}
	want := Config{Upstream: channel("m"), ResponsesUpstream: channel("r"), ChatUpstream: channel("c"), LoadBalance: "failover"}

	// The second save updates the rows that the first one inserted.
	for _, unsupported := range []bool{true, false} {
		for _, pool := range [][]UpstreamConfig{want.Upstream, want.ResponsesUpstream, want.ChatUpstream} {
			pool[0].StreamUsageUnsupported = unsupported
		}
		if err := storage.SaveConfigToDB(&want); err != nil {
			t.Fatalf("save: %v", err)
		}
		got, err := storage.LoadConfigFromDB()
		if err != nil {
			t.Fatalf("load: %v", err)
		}
		for name, pool := range map[string][]UpstreamConfig{"messages": got.Upstream, "responses": got.ResponsesUpstream, "chat": got.ChatUpstream} {
			if len(pool) != 1 || pool[0].StreamUsageUnsupported != unsupported {
				t.Errorf("%s pool: got %+v, want flag %v", name, pool, unsupported)
			}
		}
	}
}
