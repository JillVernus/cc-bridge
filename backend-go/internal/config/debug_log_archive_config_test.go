package config

import (
	"errors"
	"path/filepath"
	"testing"
)

func TestDebugLogConfig_DeepCloneAndAtomicPatch(t *testing.T) {
	cfgFile := filepath.Join(t.TempDir(), "config.json")
	cm, err := NewConfigManager(cfgFile)
	if err != nil {
		t.Fatalf("NewConfigManager: %v", err)
	}
	t.Cleanup(func() {
		_ = cm.Close()
	})

	_, rev0 := cm.GetDebugLogConfigWithRevision()
	users := []string{"user-a", "user-b", "user-a"}
	keys := []int64{0, 42, 0}
	enabled := true

	updated, rev1, err := cm.UpdateDebugLogConfigPatch(DebugLogConfigPatch{
		Enabled:          &enabled,
		ArchiveUserIDs:   &users,
		ArchiveAPIKeyIDs: &keys,
	}, &rev0)
	if err != nil {
		t.Fatalf("initial UpdateDebugLogConfigPatch: %v", err)
	}
	if rev1 <= rev0 {
		t.Fatalf("expected revision to advance from %d, got %d", rev0, rev1)
	}
	if len(updated.ArchiveUserIDs) != 2 || updated.ArchiveUserIDs[0] != "user-a" || updated.ArchiveUserIDs[1] != "user-b" {
		t.Fatalf("unexpected normalized user IDs: %+v", updated.ArchiveUserIDs)
	}
	if len(updated.ArchiveAPIKeyIDs) != 2 || updated.ArchiveAPIKeyIDs[0] != 0 || updated.ArchiveAPIKeyIDs[1] != 42 {
		t.Fatalf("unexpected normalized key IDs: %+v", updated.ArchiveAPIKeyIDs)
	}

	// Mutating returned slices from all getters must not affect internal config.
	gotDebug := cm.GetDebugLogConfig()
	gotDebug.ArchiveUserIDs[0] = "mutated"
	gotDebug.ArchiveAPIKeyIDs[0] = 999

	gotCfg := cm.GetConfig()
	gotCfg.DebugLog.ArchiveUserIDs[0] = "mutated-cfg"
	gotCfg.DebugLog.ArchiveAPIKeyIDs[0] = 888

	gotCfgRev, _ := cm.GetConfigWithRevision()
	gotCfgRev.DebugLog.ArchiveUserIDs[0] = "mutated-rev"
	gotCfgRev.DebugLog.ArchiveAPIKeyIDs[0] = 777

	clean := cm.GetDebugLogConfig()
	if clean.ArchiveUserIDs[0] != "user-a" || clean.ArchiveAPIKeyIDs[0] != 0 {
		t.Fatalf("getter slices were not deep-cloned: %+v", clean)
	}

	// Omitted fields are preserved when updating another field.
	fullHours := 168
	preserved, rev2, err := cm.UpdateDebugLogConfigPatch(DebugLogConfigPatch{
		FullRetentionHours: &fullHours,
	}, &rev1)
	if err != nil {
		t.Fatalf("patch preserving slices failed: %v", err)
	}
	if len(preserved.ArchiveUserIDs) != 2 || len(preserved.ArchiveAPIKeyIDs) != 2 {
		t.Fatalf("omitted archive selectors were not preserved: %+v", preserved)
	}
	if !preserved.Enabled || preserved.FullRetentionHours != 168 {
		t.Fatalf("unexpected config fields after patch: %+v", preserved)
	}

	// Stale revision must return ErrStaleConfigWrite without mutating config.
	emptyUsers := []string{}
	_, _, err = cm.UpdateDebugLogConfigPatch(DebugLogConfigPatch{
		ArchiveUserIDs: &emptyUsers,
	}, &rev1)
	if !errors.Is(err, ErrStaleConfigWrite) {
		t.Fatalf("expected ErrStaleConfigWrite for stale revision, got %v", err)
	}
	if len(cm.GetDebugLogConfig().ArchiveUserIDs) != 2 {
		t.Fatalf("stale write mutated ArchiveUserIDs")
	}

	// Invalid values rejected.
	badUsers := []string{"  "}
	if _, _, err := cm.UpdateDebugLogConfigPatch(DebugLogConfigPatch{ArchiveUserIDs: &badUsers}, &rev2); !errors.Is(err, ErrInvalidDebugLogConfig) {
		t.Fatalf("expected ErrInvalidDebugLogConfig for empty user ID, got %v", err)
	}
	badKeys := []int64{-1}
	if _, _, err := cm.UpdateDebugLogConfigPatch(DebugLogConfigPatch{ArchiveAPIKeyIDs: &badKeys}, &rev2); !errors.Is(err, ErrInvalidDebugLogConfig) {
		t.Fatalf("expected ErrInvalidDebugLogConfig for negative key ID, got %v", err)
	}

	// Explicit [] clears selectors.
	emptyKeys := []int64{}
	cleared, _, err := cm.UpdateDebugLogConfigPatch(DebugLogConfigPatch{
		ArchiveUserIDs:   &emptyUsers,
		ArchiveAPIKeyIDs: &emptyKeys,
	}, &rev2)
	if err != nil {
		t.Fatalf("explicit clear failed: %v", err)
	}
	if len(cleared.ArchiveUserIDs) != 0 || len(cleared.ArchiveAPIKeyIDs) != 0 {
		t.Fatalf("expected cleared selectors, got %+v", cleared)
	}
}
