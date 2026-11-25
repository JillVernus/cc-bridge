package requestlog

import (
	"errors"
	"fmt"
	"github.com/JillVernus/cc-bridge/internal/database"
	"os"
	"strings"
	"testing"
	"time"
)

func TestSubscriptionIdentityRoundTripGroupingAndRedaction(t *testing.T) {
	manager, _ := newMigratedRequestLogManager(t)
	exerciseSubscriptionIdentity(t, manager)
}

func exerciseSubscriptionIdentity(t *testing.T, manager *Manager) {
	t.Helper()
	now := time.Now().UTC()
	keys := []string{"codex:team-a", "codex:team-b", "claude:org-a", "claude:org-b", "codex:team-a", ""}
	for i, key := range keys {
		name := "ChatGPT (team)"
		if strings.HasPrefix(key, "claude:") {
			name = "Official Claude"
		}
		record := &RequestLog{InitialTime: now, CompleteTime: now, Type: "responses", Model: "test", ChannelUID: ForwardProxyChannelUID, ChannelName: name, SubscriptionAccountKey: key, Price: 1.25, InputTokens: 10, OutputTokens: 2, HTTPStatus: 200}
		if i == 2 {
			record.Status = StatusPending
			record.SubscriptionAccountKey = ""
		}
		if err := manager.Add(record); err != nil {
			t.Fatal(err)
		}
		if i == 2 {
			if err := manager.SetSubscriptionAccountKey(record.ID, key); err != nil {
				t.Fatal(err)
			}
			if err := manager.Update(record.ID, &RequestLog{Status: StatusCompleted, Type: "claude", CompleteTime: now, Price: 1.25, InputTokens: 10, OutputTokens: 2}); err != nil {
				t.Fatal(err)
			}
		}
		got, err := manager.GetByID(record.ID)
		if err != nil {
			t.Fatal(err)
		}
		if got.SubscriptionAccountKey != key {
			t.Fatalf("identity = %q, want %q", got.SubscriptionAccountKey, key)
		}
		eventRecord, err := manager.getCompleteRecordForSSE(record.ID)
		if err != nil {
			t.Fatal(err)
		}
		if eventRecord.SubscriptionAccountKey != key {
			t.Fatal("complete SSE lost identity")
		}
		// pg_notify's partial hydration is used for cross-instance creation events.
		partial, err := manager.getPartialRecordForSSE(record.ID)
		if err != nil {
			t.Fatal(err)
		}
		if partial.SubscriptionAccountKey != key {
			t.Fatal("partial SSE lost identity")
		}
		scoped, err := manager.GetByIDScoped(record.ID, &RequestLogFilter{RedactChannel: true})
		if err != nil {
			t.Fatal(err)
		}
		if scoped.SubscriptionAccountKey != "" {
			t.Fatal("REST leaked subscription identity")
		}
		redacted := RedactEventForScope(NewLogCreatedEvent(got), &RequestLogFilter{RedactChannel: true})
		if redacted.Data.(LogCreatedPayload).SubscriptionAccountKey != "" {
			t.Fatal("created SSE leaked subscription identity")
		}
		updated := RedactEventForScope(NewLogUpdatedEvent(record.ID, got), &RequestLogFilter{RedactChannel: true})
		if updated.Data.(LogUpdatedPayload).SubscriptionAccountKey != "" {
			t.Fatal("updated SSE leaked subscription identity")
		}
	}
	stats, err := manager.GetStats(nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(stats.ByProvider) != 5 || stats.TotalRequests != 6 || stats.TotalCost != 7.5 || stats.TotalTokens.InputTokens != 60 {
		t.Fatalf("incorrect groups or totals: %+v", stats)
	}
	if stats.ByProvider["codex:team-a"].Count != 2 || stats.ByProvider["codex:team-a"].Cost != 2.5 {
		t.Fatal("same account was split")
	}
	rows, err := manager.GetRecent(&RequestLogFilter{Channel: "codex:team-a"})
	if err != nil || rows.Total != 2 {
		t.Fatalf("identity filter: %+v, %v", rows, err)
	}
	rows, err = manager.GetRecent(&RequestLogFilter{Channel: "ChatGPT (team)"})
	if err != nil || rows.Total != 4 {
		t.Fatalf("legacy name filter: %+v, %v", rows, err)
	}
	rows, err = manager.GetRecent(&RequestLogFilter{RedactChannel: true})
	if err != nil {
		t.Fatal(err)
	}
	for _, row := range rows.Requests {
		if row.SubscriptionAccountKey != "" {
			t.Fatal("list leaked identity")
		}
	}
}

func TestSubscriptionAliasesImportRenameClearAndRestart(t *testing.T) {
	manager, db := newMigratedRequestLogManager(t)
	exerciseSubscriptionAliases(t, manager, db)
}

func exerciseSubscriptionAliases(t *testing.T, manager *Manager, db database.DB) {
	t.Helper()
	if err := manager.ImportLegacySubscriptionAliases(map[string]string{"a": "Legacy"}); err != nil {
		t.Fatal(err)
	}
	id, events := manager.GetBroadcaster().Subscribe()
	defer manager.GetBroadcaster().Unsubscribe(id)
	for _, input := range []struct{ provider, id, alias string }{
		{"codex", "a", " Work A "}, {"codex", "b", "Work B"}, {"claude", "org-a", "Engineering"}, {"claude", "org-b", "Personal"},
	} {
		if err := manager.SetSubscriptionAccountAlias(input.provider, input.id, input.alias); err != nil {
			t.Fatal(err)
		}
		event := <-events
		aliases := event.Data.(SubscriptionQuotaPayload).Aliases
		if aliases[input.provider+":"+input.id] != strings.TrimSpace(input.alias) {
			t.Fatal("rename event omitted alias")
		}
	}
	if err := manager.SetSubscriptionAccountAlias("codex", "a", ""); err != nil {
		t.Fatal(err)
	}
	<-events
	if err := manager.ImportLegacySubscriptionAliases(map[string]string{"a": "Resurrected", "c": "Should not import"}); err != nil {
		t.Fatal(err)
	}
	restored, err := NewManagerWithDB(db, "")
	if err != nil {
		t.Fatal(err)
	}
	aliases, err := restored.SubscriptionAccountAliases()
	if err != nil {
		t.Fatal(err)
	}
	if aliases["codex:a"] != "" || aliases["codex:c"] != "" || aliases["codex:b"] != "Work B" || aliases["claude:org-b"] != "Personal" {
		t.Fatalf("invalid persisted labels: %+v", aliases)
	}
	if err := manager.SetSubscriptionAccountAlias("claude", "org-a", strings.Repeat("é", 70)); err != nil {
		t.Fatal(err)
	}
	event := <-events
	if len([]rune(event.Data.(SubscriptionQuotaPayload).Aliases["claude:org-a"])) != 64 {
		t.Fatal("label limit differs from existing Codex limit")
	}
	for _, input := range [][2]string{{"other", "id"}, {"codex", " "}, {"claude", strings.Repeat("a", 257)}} {
		if err := manager.SetSubscriptionAccountAlias(input[0], input[1], "x"); err == nil {
			t.Fatal("accepted invalid account")
		}
	}
}

// This URL must name a disposable database; ordinary runtime database settings are never used.
func TestSubscriptionAccountsPostgreSQL(t *testing.T) {
	url := os.Getenv("CC_BRIDGE_SUBSCRIPTION_TEST_POSTGRES_URL")
	if url == "" {
		t.Skip("set CC_BRIDGE_SUBSCRIPTION_TEST_POSTGRES_URL to a disposable database")
	}
	db, err := database.New(database.Config{Type: database.DialectPostgreSQL, URL: url})
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var name string
	if err := db.QueryRow("SELECT current_database()").Scan(&name); err != nil {
		t.Fatal(err)
	}
	if name != "cc_bridge_subscription_test" {
		t.Fatal("refusing non-test database")
	}
	// A fresh schema makes this repeatable without deleting any previous test data.
	db.Raw().SetMaxOpenConns(1)
	schema := fmt.Sprintf("subscription_accounts_%d", time.Now().UnixNano())
	if _, err := db.Exec("CREATE SCHEMA " + schema); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("SET search_path TO " + schema); err != nil {
		t.Fatal(err)
	}
	if err := database.RunMigrations(db); err != nil {
		t.Fatal(err)
	}
	manager, err := NewManagerWithDB(db, "")
	if err != nil {
		t.Fatal(err)
	}
	exerciseSubscriptionIdentity(t, manager)
	exerciseSubscriptionAliases(t, manager, db)
	exerciseSubscriptionAliasMapRollback(t, manager)
	t.Run("DevinChannelGrouping", func(t *testing.T) { exerciseDevinChannelGrouping(t, manager) })
}

func TestClearingAllSubscriptionAliasesBroadcastsEmptyMap(t *testing.T) {
	manager, _ := newMigratedRequestLogManager(t)
	if err := manager.SetSubscriptionAccountAlias("codex", "a", "Work"); err != nil {
		t.Fatal(err)
	}
	id, events := manager.GetBroadcaster().Subscribe()
	defer manager.GetBroadcaster().Unsubscribe(id)
	if err := manager.ReplaceSubscriptionAccountAliases(map[string]map[string]string{"codex": {}}, nil); err != nil {
		t.Fatal(err)
	}
	event := <-events
	data, err := event.ToSSE()
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(data, `"aliases":{}`) {
		t.Fatalf("remote clients cannot clear stale labels: %s", data)
	}
}

func TestSubscriptionAliasMapSaveFailureRollsBackBothProviders(t *testing.T) {
	manager, _ := newMigratedRequestLogManager(t)
	exerciseSubscriptionAliasMapRollback(t, manager)
}

func exerciseSubscriptionAliasMapRollback(t *testing.T, manager *Manager) {
	t.Helper()
	if err := manager.SetSubscriptionAccountAlias("codex", "a", "Original"); err != nil {
		t.Fatal(err)
	}
	id, events := manager.GetBroadcaster().Subscribe()
	defer manager.GetBroadcaster().Unsubscribe(id)
	injected := errors.New("injected config persistence failure")
	err := manager.ReplaceSubscriptionAccountAliases(map[string]map[string]string{
		"codex": {"a": "Changed"}, "claude": {"org": "New"},
	}, func() error { return injected })
	if !errors.Is(err, injected) {
		t.Fatalf("wrong failure: %v", err)
	}
	aliases, err := manager.SubscriptionAccountAliases()
	if err != nil {
		t.Fatal(err)
	}
	if aliases["codex:a"] != "Original" || aliases["claude:org"] != "" {
		t.Fatalf("failed save changed labels: %+v", aliases)
	}
	select {
	case event := <-events:
		t.Fatalf("failed save broadcast: %+v", event)
	default:
	}
	if err := manager.ReplaceSubscriptionAccountAliases(map[string]map[string]string{
		"codex": {"a": "Changed"}, "claude": {"org": "New"},
	}, nil); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		event := <-events
		aliases := event.Data.(SubscriptionQuotaPayload).Aliases
		if aliases["codex:a"] != "Changed" || aliases["claude:org"] != "New" {
			t.Fatalf("map update did not commit both providers: %+v", aliases)
		}
	}
}
