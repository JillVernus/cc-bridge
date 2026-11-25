package config

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestFileReloadPreservesReaderSnapshotAndOmittedFields(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	initial := Config{Upstream: []UpstreamConfig{{ID: "primary", Name: "Before", BaseURL: "https://before.example", Status: "active", APIKeys: []string{"synthetic"}}}, LoadBalance: "random"}
	manager := &ConfigManager{configFile: path, config: initial}
	snapshot := manager.GetConfig()
	replacement := map[string]any{"upstream": []UpstreamConfig{{ID: "primary", Name: "After", BaseURL: "https://after.example", Status: "disabled", APIKeys: []string{"different-synthetic"}}}}
	data, err := json.Marshal(replacement)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	if err := manager.loadConfig(); err != nil {
		t.Fatal(err)
	}
	if snapshot.Upstream[0].Name != "Before" || snapshot.Upstream[0].APIKeys[0] != "synthetic" {
		t.Fatal("reload mutated an already-issued reader snapshot")
	}
	current := manager.GetConfig()
	if current.Upstream[0].Name != "After" || current.LoadBalance != "random" {
		t.Fatal("reload did not update channel or preserve omitted fields")
	}
}

func TestKeySelectionDuringFileReload(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	if err := os.WriteFile(path, []byte(`{"upstream":[],"responsesUpstream":[],"loadBalance":"failover"}`), 0600); err != nil {
		t.Fatal(err)
	}
	manager, err := NewConfigManager(path)
	if err != nil {
		t.Fatal(err)
	}
	defer manager.Close()
	upstream := &UpstreamConfig{ID: "primary", APIKeys: []string{"synthetic"}}
	selections := []func(*UpstreamConfig, map[string]bool) (string, error){manager.GetNextAPIKey, manager.GetNextResponsesAPIKey, manager.GetNextGeminiAPIKey, manager.GetNextChatAPIKey}
	failures := make(chan error, 1)
	go func() {
		for i := 0; i < 100; i++ {
			for _, selectKey := range selections {
				if _, err := selectKey(upstream, nil); err != nil {
					failures <- err
					return
				}
			}
		}
		failures <- nil
	}()
	for i := 0; i < 100; i++ {
		if err := manager.loadConfig(); err != nil {
			t.Fatal(err)
		}
	}
	if err := <-failures; err != nil {
		t.Fatal(err)
	}
}
