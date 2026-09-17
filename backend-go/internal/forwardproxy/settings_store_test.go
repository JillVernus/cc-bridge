package forwardproxy

import (
	"strings"
	"testing"

	"github.com/JillVernus/cc-bridge/internal/database"
)

// The tests run on SQLite, so they cannot catch a PostgreSQL syntax error by executing the
// statement — production does, loudly and repeatedly. These assertions stand in for that: the
// deployment runs PostgreSQL, where a `?` placeholder is a syntax error rather than a parameter.
func TestForwardProxySettingQueriesAdaptToTheDialect(t *testing.T) {
	for _, tt := range []struct {
		name            string
		dialect         database.Dialect
		wantPlaceholder []string
	}{
		{"postgresql", database.DialectPostgreSQL, []string{"$1", "$2"}},
		{"sqlite", database.DialectSQLite, []string{"?"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			upsert := forwardProxySettingUpsertQuery(tt.dialect)
			load := loadSettingsRowQuery(tt.dialect)

			for _, placeholder := range tt.wantPlaceholder {
				if !strings.Contains(upsert, placeholder) {
					t.Fatalf("upsert query missing %q: %s", placeholder, upsert)
				}
			}
			if tt.dialect == database.DialectPostgreSQL {
				if strings.Contains(upsert, "?") || strings.Contains(load, "?") {
					t.Fatalf("PostgreSQL queries must not carry ? placeholders:\n%s\n%s", upsert, load)
				}
				if !strings.Contains(load, "$1") {
					t.Fatalf("load query missing $1: %s", load)
				}
			}

			// The key and value are parameters, never interpolated: only the category, a
			// constant, is part of the query text.
			if strings.Contains(upsert, codexQuotaSettingsKey) || strings.Contains(load, codexQuotaSettingsKey) {
				t.Fatalf("settings key must be bound, not interpolated:\n%s\n%s", upsert, load)
			}
			if !strings.Contains(upsert, "'"+forwardProxySettingsCategory+"'") {
				t.Fatalf("upsert query lost its category: %s", upsert)
			}
		})
	}
}

// Both persisted rows share one statement, so a round trip through either key proves the other.
func TestSaveSettingsRowRoundTrip(t *testing.T) {
	s := &Server{requestLogManager: newForwardProxyTestRequestLogManager(t)}
	ensureSettingsTable(t, s)

	for _, key := range []string{codexQuotaSettingsKey, xInitiatorStateSettingsKey} {
		if err := s.saveSettingsRow(key, `{"first":true}`); err != nil {
			t.Fatalf("insert %s: %v", key, err)
		}
		// The second write must update the row rather than fail on the primary key.
		if err := s.saveSettingsRow(key, `{"second":true}`); err != nil {
			t.Fatalf("update %s: %v", key, err)
		}

		var value string
		err := s.requestLogManager.GetDB().QueryRow(
			loadSettingsRowQuery(s.requestLogManager.Dialect()), key,
		).Scan(&value)
		if err != nil {
			t.Fatalf("read back %s: %v", key, err)
		}
		if value != `{"second":true}` {
			t.Fatalf("value for %s = %q, want the second write", key, value)
		}
	}
}
