package forwardproxy

import (
	"fmt"

	"github.com/JillVernus/cc-bridge/internal/database"
)

// Forward-proxy runtime state lives in the shared `settings` table, written through the raw
// *sql.DB the request-log manager exposes rather than through a storage layer that would rewrite
// the SQL for us. That makes the dialect this package's problem: PostgreSQL rejects `?`
// placeholders outright (`pq: syntax error at or near ","`), so a statement written for SQLite
// fails on every save and the row silently never appears.
//
// Both persisted rows go through here so neither can drift back to one-dialect SQL.
const forwardProxySettingsCategory = "forward_proxy"

func forwardProxySettingUpsertQuery(dialect database.Dialect) string {
	return database.ConvertPlaceholders(`
		INSERT INTO settings (key, value, category, updated_at)
		VALUES (?, ?, '`+forwardProxySettingsCategory+`', CURRENT_TIMESTAMP)
		ON CONFLICT(key) DO UPDATE SET
			value = excluded.value,
			-- The read filters on the category, so a row left under a different one by an older
			-- build would be updated forever and never found again.
			category = excluded.category,
			updated_at = CURRENT_TIMESTAMP
	`, dialect)
}

// saveSettingsRow upserts one forward-proxy settings row.
func (s *Server) saveSettingsRow(key string, value string) error {
	if s == nil {
		return nil
	}
	if s.requestLogManager == nil {
		return fmt.Errorf("requestLogManager not initialized")
	}

	query := forwardProxySettingUpsertQuery(s.requestLogManager.Dialect())
	_, err := s.requestLogManager.GetDB().Exec(query, key, value)
	return err
}

// loadSettingsRowQuery reads one forward-proxy settings row. The key is a parameter for the same
// reason it is on the write path: the query text must not depend on the value.
func loadSettingsRowQuery(dialect database.Dialect) string {
	return database.ConvertPlaceholders(
		`SELECT value FROM settings WHERE key = ? AND category = '`+forwardProxySettingsCategory+`'`,
		dialect,
	)
}
