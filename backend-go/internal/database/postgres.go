package database

import (
	"database/sql"
	"fmt"
	"log"
	"net/url"
	"strings"
	"time"
	"unicode"

	_ "github.com/lib/pq"
)

// PostgreSQLDB is the PostgreSQL implementation of DB
type PostgreSQLDB struct {
	*BaseDB
}

// NewPostgreSQL creates a new PostgreSQL database connection
func NewPostgreSQL(cfg Config) (*PostgreSQLDB, error) {
	connStr := cfg.URL
	if connStr == "" {
		connStr = buildPostgresConnString(cfg)
	}

	db, err := sql.Open("postgres", connStr)
	if err != nil {
		return nil, fmt.Errorf("failed to open PostgreSQL database: %w", err)
	}

	// Configure connection pool
	db.SetMaxOpenConns(25)
	db.SetMaxIdleConns(5)
	db.SetConnMaxLifetime(5 * time.Minute)
	db.SetConnMaxIdleTime(1 * time.Minute)

	// Test connection
	if err := db.Ping(); err != nil {
		db.Close()
		return nil, fmt.Errorf("failed to connect to PostgreSQL: %w", err)
	}

	pgDB := &PostgreSQLDB{
		BaseDB: &BaseDB{
			DB:      db,
			dialect: DialectPostgreSQL,
			helper:  NewDialectHelper(DialectPostgreSQL),
		},
	}

	log.Printf("📦 PostgreSQL database connected: %s", MaskConnString(connStr))
	return pgDB, nil
}

// buildPostgresConnString builds a connection string from individual config fields
func buildPostgresConnString(cfg Config) string {
	connStr := fmt.Sprintf(
		"host=%s port=%d dbname=%s user=%s sslmode=%s",
		cfg.Host, cfg.Port, cfg.Name, cfg.User, cfg.SSLMode,
	)
	if cfg.Password != "" {
		connStr += fmt.Sprintf(" password=%s", cfg.Password)
	}
	return connStr
}

// unparseableConnString is logged instead of a connection string that cannot be
// parsed, so a malformed string can never leak its credential section.
const unparseableConnString = "<unparseable connection string>"

// MaskConnString masks sensitive parts of a connection string for logging.
//
// It must never return the password: the credential section of a URL sits near
// the front of the string, so neither the previous full-string return (for
// strings of 50 characters or fewer) nor the previous connStr[:30] truncation
// hid it.
func MaskConnString(connStr string) string {
	if connStr == "" {
		return ""
	}

	if isPostgresURL(connStr) {
		return maskPostgresURL(connStr)
	}

	return maskKeyValueConnString(connStr)
}

func maskConnString(connStr string) string {
	return MaskConnString(connStr)
}

// maskKeyValueConnString masks the password field of a key=value connection
// string.
//
// It walks the string with the same rules lib/pq uses in its own DSN parser
// (connector.go, parseOpts) instead of matching with a regular expression,
// because two of those rules cannot be expressed as a match on the password
// field alone:
//
//   - Fields are separated by any rune for which unicode.IsSpace is true, which
//     is wider than the regexp \s class: a vertical tab, a non-breaking space or
//     an em space all separate fields, so an anchor built on \s skips the field
//     and logs the password.
//   - A key may follow a quoted value with no separator at all
//     (user='u'password=x), so requiring whitespace in front of the field misses
//     it as well.
//
// Text outside the password value is copied through rune for rune, so the log
// still shows the host, user and options. (The walk holds the string as runes,
// so a byte that is not valid UTF-8 is rewritten as the replacement character.
// lib/pq decodes the string the same way, so that is what it would have parsed
// too, and the password is masked either way.) If the string stops parsing
// partway, the remainder is masked rather than printed: lib/pq rejects such a
// string, so there is nothing useful to read in the tail, and a malformed tail
// must not carry a credential into the log.
func maskKeyValueConnString(connStr string) string {
	runes := []rune(connStr)

	var out strings.Builder
	out.Grow(len(connStr))

	// pos is the first rune that has not been written to out yet.
	pos := 0
	i := 0

	copyUpTo := func(end int) {
		out.WriteString(string(runes[pos:end]))
		pos = end
	}

	// maskRemainder writes everything before start verbatim, then hides the rest.
	maskRemainder := func(start int) string {
		copyUpTo(start)
		out.WriteString("***")
		return out.String()
	}

	skipSpaces := func() {
		for i < len(runes) && unicode.IsSpace(runes[i]) {
			i++
		}
	}

	for {
		skipSpaces()
		if i >= len(runes) {
			break
		}

		// Scan the key.
		keyStart := i
		for i < len(runes) && !unicode.IsSpace(runes[i]) && runes[i] != '=' {
			i++
		}
		key := string(runes[keyStart:i])

		skipSpaces()
		if i >= len(runes) || runes[i] != '=' {
			// No "=" follows the key, which lib/pq reports as an error.
			return maskRemainder(keyStart)
		}
		i++ // consume "="

		skipSpaces()
		valueStart := i
		if i >= len(runes) {
			// A trailing "key=" is an empty value, as lib/pq reads it.
			if isPasswordKey(key) {
				return maskRemainder(valueStart)
			}
			break
		}

		if runes[i] == '\'' {
			i++ // consume the opening quote
			terminated := false
			for i < len(runes) {
				switch runes[i] {
				case '\\':
					// lib/pq keeps the escaped rune as part of the value, so the
					// next rune cannot close the quote.
					i += 2
					continue
				case '\'':
					i++
					terminated = true
				}
				if terminated {
					break
				}
				i++
			}
			if !terminated {
				// Unterminated literal, which lib/pq reports as an error.
				return maskRemainder(valueStart)
			}
		} else {
			for i < len(runes) && !unicode.IsSpace(runes[i]) {
				if runes[i] == '\\' {
					i++ // consume the backslash
					if i >= len(runes) {
						// Missing character after a backslash.
						return maskRemainder(valueStart)
					}
				}
				i++
			}
		}

		if isPasswordKey(key) {
			copyUpTo(valueStart)
			out.WriteString("***")
			pos = i
		}
	}

	copyUpTo(len(runes))
	return out.String()
}

// isPasswordKey reports whether key names the password field. The comparison is
// case-insensitive: lib/pq itself only honours the lowercase spelling, but
// masking a field it ignores is harmless, while missing one it honours is not.
func isPasswordKey(key string) bool {
	return strings.EqualFold(key, "password")
}

// isPostgresURL reports whether connStr uses the URL form understood by lib/pq.
func isPostgresURL(connStr string) bool {
	lower := strings.ToLower(connStr)
	return strings.HasPrefix(lower, "postgres://") || strings.HasPrefix(lower, "postgresql://")
}

// maskPostgresURL redacts the userinfo password and any password query
// parameter. A string that cannot be parsed yields a fixed placeholder rather
// than the input.
func maskPostgresURL(connStr string) string {
	u, err := url.Parse(connStr)
	if err != nil {
		return unparseableConnString
	}

	query := u.Query()
	if !query.Has("password") {
		return u.Redacted()
	}

	// Redacted only covers the userinfo section, so rebuild the query too.
	masked := *u
	query.Set("password", "***")
	masked.RawQuery = strings.ReplaceAll(query.Encode(), "%2A%2A%2A", "***")
	return masked.Redacted()
}

// ColumnExists checks if a column exists in a table (PostgreSQL-specific)
func (db *PostgreSQLDB) ColumnExists(table, column string) (bool, error) {
	var count int
	query := `
		SELECT COUNT(*) FROM information_schema.columns
		WHERE table_name = $1 AND column_name = $2
	`
	err := db.QueryRow(query, table, column).Scan(&count)
	if err != nil {
		return false, err
	}
	return count > 0, nil
}

// TableExists checks if a table exists (PostgreSQL-specific)
func (db *PostgreSQLDB) TableExists(table string) (bool, error) {
	var count int
	query := `
		SELECT COUNT(*) FROM information_schema.tables
		WHERE table_name = $1
	`
	err := db.QueryRow(query, table).Scan(&count)
	if err != nil {
		return false, err
	}
	return count > 0, nil
}
