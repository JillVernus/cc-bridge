package quota

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/JillVernus/cc-bridge/internal/config"
	"github.com/JillVernus/cc-bridge/internal/database"
)

// newUsageTestDB builds an in-memory-ish SQLite database the same way
// db_storage_test.go does, with migrations applied.
func newUsageTestDB(t *testing.T) database.DB {
	t.Helper()

	db, err := database.New(database.Config{
		Type: database.DialectSQLite,
		URL:  filepath.Join(t.TempDir(), "cc-bridge.db"),
	})
	if err != nil {
		t.Fatalf("New database failed: %v", err)
	}
	t.Cleanup(func() {
		if err := db.Close(); err != nil {
			t.Fatalf("Close failed: %v", err)
		}
	})

	if err := database.RunMigrations(db); err != nil {
		t.Fatalf("RunMigrations failed: %v", err)
	}
	return db
}

// newUsageTestConfigManager builds a ConfigManager holding one Messages channel
// with a QuotaType, mirroring handlers/current_channel_test.go.
func newUsageTestConfigManager(t *testing.T) *config.ConfigManager {
	t.Helper()

	cfg := config.Config{
		Upstream: []config.UpstreamConfig{
			{
				Index:     0,
				Name:      "channel-0",
				Status:    "active",
				QuotaType: "requests",
			},
		},
	}

	cfgPath := filepath.Join(t.TempDir(), "config.json")
	data, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		t.Fatalf("marshal config: %v", err)
	}
	if err := os.WriteFile(cfgPath, data, 0644); err != nil {
		t.Fatalf("write config: %v", err)
	}

	cfgManager, err := config.NewConfigManager(cfgPath)
	if err != nil {
		t.Fatalf("NewConfigManager: %v", err)
	}
	t.Cleanup(func() { _ = cfgManager.Close() })

	return cfgManager
}

// snapshotUsage reads all three pools. Only safe once no writer is running.
func snapshotUsage(m *UsageManager) UsageFile {
	snapshot := UsageFile{
		Messages:  map[string]ChannelUsage{},
		Responses: map[string]ChannelUsage{},
		Gemini:    map[string]ChannelUsage{},
	}
	if u := m.GetUsage(0); u != nil {
		snapshot.Messages["0"] = *u
	}
	if u := m.GetResponsesUsage(0); u != nil {
		snapshot.Responses["0"] = *u
	}
	if u := m.GetGeminiUsage(0); u != nil {
		snapshot.Gemini["0"] = *u
	}
	return snapshot
}

// usageEqual compares two UsageFile values. LastResetAt is compared at
// one-second granularity because SaveAll persists it as RFC3339.
func usageEqual(a, b UsageFile) bool {
	sameMap := func(x, y map[string]ChannelUsage) bool {
		if len(x) != len(y) {
			return false
		}
		for k, xv := range x {
			yv, ok := y[k]
			if !ok {
				return false
			}
			if xv.Used != yv.Used {
				return false
			}
			if xv.LastResetAt.Unix() != yv.LastResetAt.Unix() {
				return false
			}
		}
		return true
	}
	return sameMap(a.Messages, b.Messages) &&
		sameMap(a.Responses, b.Responses) &&
		sameMap(a.Gemini, b.Gemini)
}

// waitForPersistedUsage polls until the database matches the in-memory state.
// It proves the final state is persisted and was not overwritten by an older
// snapshot, without relying on a fixed sleep.
func waitForPersistedUsage(t *testing.T, db database.DB, m *UsageManager) {
	t.Helper()

	deadline := time.Now().Add(15 * time.Second)
	var lastDB UsageFile
	var lastErr error
	for time.Now().Before(deadline) {
		got, err := NewDBUsageStorage(db).LoadAll()
		lastDB, lastErr = got, err
		if err == nil && usageEqual(got, snapshotUsage(m)) {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}

	if lastErr != nil {
		t.Fatalf("LoadAll kept failing: %v", lastErr)
	}
	t.Fatalf("database never matched in-memory usage\n got: %+v\nwant: %+v", lastDB, snapshotUsage(m))
}

// TestUsageManagerConcurrentIncrementsPersistFinalState is the race test.
//
// On the code before the fix, save() handed the live maps to a goroutine
// (`usageCopy := m.usage` shares all three maps), so SaveAll ranged over them
// while IncrementUsage/ResetUsage wrote them under m.mu. That produces
// `fatal error: concurrent map iteration and map write` or a -race report.
func TestUsageManagerConcurrentIncrementsPersistFinalState(t *testing.T) {
	db := newUsageTestDB(t)
	cfgManager := newUsageTestConfigManager(t)

	m, err := NewUsageManager(t.TempDir(), cfgManager)
	if err != nil {
		t.Fatalf("NewUsageManager: %v", err)
	}
	t.Cleanup(m.Close)

	m.SetDBStorage(NewDBUsageStorage(db))

	const (
		workers    = 8
		iterations = 50
	)

	var wg sync.WaitGroup
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func(worker int) {
			defer wg.Done()
			for i := 0; i < iterations; i++ {
				if err := m.IncrementUsage(0, 1); err != nil {
					t.Errorf("IncrementUsage: %v", err)
					return
				}
				// Occasional resets exercise the other writers of the same maps.
				if worker == 0 && i%10 == 0 {
					if err := m.ResetUsage(0); err != nil {
						t.Errorf("ResetUsage: %v", err)
						return
					}
				}
			}
		}(w)
	}
	wg.Wait()

	waitForPersistedUsage(t, db, m)
}

// TestCopyUsageFileIsDeepCopy guards the property the fix depends on:
// no map is shared between the worker and the live state.
func TestCopyUsageFileIsDeepCopy(t *testing.T) {
	src := UsageFile{
		Messages:  map[string]ChannelUsage{"0": {Used: 1, LastResetAt: time.Now()}},
		Responses: map[string]ChannelUsage{"1": {Used: 2}},
		Gemini:    map[string]ChannelUsage{"2": {Used: 3}},
	}

	dst := copyUsageFile(src)

	dst.Messages["0"] = ChannelUsage{Used: 99}
	dst.Responses["1"] = ChannelUsage{Used: 99}
	dst.Gemini["2"] = ChannelUsage{Used: 99}

	if src.Messages["0"].Used != 1 {
		t.Errorf("Messages map is shared: got %v, want 1", src.Messages["0"].Used)
	}
	if src.Responses["1"].Used != 2 {
		t.Errorf("Responses map is shared: got %v, want 2", src.Responses["1"].Used)
	}
	if src.Gemini["2"].Used != 3 {
		t.Errorf("Gemini map is shared: got %v, want 3", src.Gemini["2"].Used)
	}
}
