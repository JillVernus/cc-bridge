package requestlog

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/JillVernus/cc-bridge/internal/database"
)

func TestSubscriptionQuotaNotificationHydratesPersistedSnapshot(t *testing.T) {
	manager, db := newMigratedRequestLogManager(t)
	id, events := manager.GetBroadcaster().Subscribe()
	defer manager.GetBroadcaster().Unsubscribe(id)
	for _, provider := range []string{"codex", "claude"} {
		t.Run(provider, func(t *testing.T) {
			// Larger than PostgreSQL's NOTIFY payload limit; notifications carry only the key.
			raw := `{"account":{"updatedAt":"2026-10-22T00:00:00Z","quota":{"detail":"` + strings.Repeat("x", 9000) + `"}}}`
			key := "forward_proxy_" + provider + "_quota"
			if _, err := db.Exec(`INSERT INTO settings (key, value, category) VALUES (?, ?, 'forward_proxy')`, key, raw); err != nil {
				t.Fatal(err)
			}
			manager.handleNotification(&NotificationPayload{EventType: EventSubscriptionQuota, LogID: key, Provider: provider})
			select {
			case event := <-events:
				payload := event.Data.(SubscriptionQuotaPayload)
				if event.Type != EventSubscriptionQuota || payload.Provider != provider || len(payload.Accounts) < 9000 {
					t.Fatalf("missing hydrated snapshot: %+v", event)
				}
			default:
				t.Fatal("persisted snapshot was not broadcast")
			}
		})
	}
	for _, invalid := range []*NotificationPayload{
		{Provider: "codex", LogID: "some_other_setting"},
		{Provider: "other", LogID: "forward_proxy_other_quota"},
	} {
		if err := manager.broadcastPersistedSubscriptionQuota(invalid); err == nil {
			t.Fatal("unrelated settings row accepted")
		}
	}
	// The raw query used by hydration must keep PostgreSQL placeholders.
	postgresManager := &Manager{dialect: database.DialectPostgreSQL}
	if query := postgresManager.convertQuery(subscriptionQuotaSnapshotQuery); !strings.Contains(query, "$1") || strings.Contains(query, "?") {
		t.Fatalf("invalid PostgreSQL query: %s", query)
	}
}

func TestBroadcastSubscriptionQuotaFreezesPayload(t *testing.T) {
	manager := newTestManager(t)
	id, events := manager.GetBroadcaster().Subscribe()
	defer manager.GetBroadcaster().Unsubscribe(id)
	accounts := []map[string]int{{"used": 10}}
	if err := manager.BroadcastSubscriptionQuota("codex", accounts); err != nil {
		t.Fatal(err)
	}
	accounts[0]["used"] = 90
	event := <-events
	data, err := event.ToSSE()
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(data, `"used":10`) || strings.Contains(data, `"used":90`) {
		t.Fatalf("snapshot was mutated: %s", data)
	}
	if err := manager.BroadcastSubscriptionQuota("codex", json.RawMessage(`invalid`)); err == nil {
		t.Fatal("invalid payload should fail")
	}
}

func TestHiddenSubscriptionAccountsPersistAndBroadcast(t *testing.T) {
	manager, db := newMigratedRequestLogManager(t)
	id, events := manager.GetBroadcaster().Subscribe()
	defer manager.GetBroadcaster().Unsubscribe(id)
	for _, provider := range []string{"claude", "codex"} {
		t.Run(provider, func(t *testing.T) {
			hiddenAt, err := manager.HideSubscriptionQuotaAccount(provider, "account")
			if err != nil {
				t.Fatal(err)
			}
			key := provider + ":account"
			select {
			case event := <-events:
				payload := event.Data.(SubscriptionQuotaPayload)
				if payload.Provider != provider || payload.HiddenAccounts[key] != hiddenAt || string(payload.Accounts) != "[]" {
					t.Fatalf("missing hide event: %+v", payload)
				}
			default:
				t.Fatal("hide did not broadcast")
			}

			// A fresh manager reads the cutoff without any in-memory state or quota snapshot.
			restored := &Manager{db: manager.db, dialect: manager.dialect}
			hidden, err := restored.SubscriptionQuotaHiddenAccounts()
			if err != nil || hidden[key] != hiddenAt {
				t.Fatalf("hide did not persist: %v, %v", hidden, err)
			}
			// An older concurrent hide must not move the cutoff backwards.
			if _, err := db.Exec(subscriptionQuotaHideQuery, subscriptionQuotaHiddenPrefix+key, "2000-01-01T00:00:00.000000000Z"); err != nil {
				t.Fatal(err)
			}
			// Hiding must propagate even when no persisted quota snapshot exists yet.
			snapshotKey := "forward_proxy_" + provider + "_quota"
			if err := manager.broadcastPersistedSubscriptionQuota(&NotificationPayload{LogID: snapshotKey, Provider: provider}); err != nil {
				t.Fatal(err)
			}
			select {
			case event := <-events:
				if event.Data.(SubscriptionQuotaPayload).HiddenAccounts[key] != hiddenAt {
					t.Fatal("snapshot-free notification lost hide cutoff")
				}
			default:
				t.Fatal("snapshot-free notification did not broadcast")
			}
			// A quota row saved by another instance cannot remove the independent hide cutoff.
			if _, err := db.Exec(`INSERT INTO settings (key, value, category) VALUES (?, ?, 'forward_proxy')`, snapshotKey, `{"account":{"updatedAt":"2000-01-01T00:00:00Z"}}`); err != nil {
				t.Fatal(err)
			}
			manager.handleNotification(&NotificationPayload{EventType: EventSubscriptionQuota, LogID: snapshotKey, Provider: provider})
			select {
			case event := <-events:
				payload := event.Data.(SubscriptionQuotaPayload)
				if payload.HiddenAccounts[key] != hiddenAt || !strings.Contains(string(payload.Accounts), "updatedAt") {
					t.Fatalf("cross-instance event lost hide cutoff or snapshot: %+v", payload)
				}
			default:
				t.Fatal("missing cross-instance hide event")
			}
		})
	}
}

func TestHideSubscriptionAccountRejectsInvalidInputAndWriteFailure(t *testing.T) {
	manager := newTestManager(t)
	for _, input := range [][2]string{{"other", "account"}, {"claude", " "}, {"codex", strings.Repeat("a", 257)}} {
		if _, err := manager.HideSubscriptionQuotaAccount(input[0], input[1]); err == nil {
			t.Fatalf("accepted invalid input: %v", input)
		}
	}
	id, events := manager.GetBroadcaster().Subscribe()
	defer manager.GetBroadcaster().Unsubscribe(id)
	// This manager has no settings table; a failed write must not hide the account locally.
	if _, err := manager.HideSubscriptionQuotaAccount("claude", "account"); err == nil {
		t.Fatal("failed persistence reported success")
	}
	select {
	case event := <-events:
		t.Fatalf("failed hide broadcast an event: %+v", event)
	default:
	}
}

func TestSubscriptionQuotaHideQueryUsesDialectPlaceholders(t *testing.T) {
	for _, dialect := range []database.Dialect{database.DialectSQLite, database.DialectPostgreSQL} {
		manager := &Manager{dialect: dialect}
		query := manager.convertQuery(subscriptionQuotaHideQuery)
		if dialect == database.DialectPostgreSQL {
			if strings.Contains(query, "?") || !strings.Contains(query, "$1") || !strings.Contains(query, "$2") {
				t.Fatalf("invalid PostgreSQL hide query: %s", query)
			}
		} else if strings.Count(query, "?") != 2 {
			t.Fatalf("invalid SQLite hide query: %s", query)
		}
	}
}
