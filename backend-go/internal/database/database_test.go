package database

import (
	"database/sql"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSQLiteConnection(t *testing.T) {
	// Create temp directory for test database
	tmpDir, err := os.MkdirTemp("", "ccbridge-db-test")
	if err != nil {
		t.Fatalf("Failed to create temp dir: %v", err)
	}
	defer os.RemoveAll(tmpDir)

	dbPath := filepath.Join(tmpDir, "test.db")

	// Create database connection
	cfg := Config{
		Type: DialectSQLite,
		URL:  dbPath,
	}

	db, err := New(cfg)
	if err != nil {
		t.Fatalf("Failed to create database: %v", err)
	}
	defer db.Close()

	// Verify connection
	if err := db.Ping(); err != nil {
		t.Fatalf("Failed to ping database: %v", err)
	}

	// Verify dialect
	if db.Dialect() != DialectSQLite {
		t.Errorf("Expected dialect SQLite, got %s", db.Dialect())
	}
}

func TestMigrations(t *testing.T) {
	// Create temp directory for test database
	tmpDir, err := os.MkdirTemp("", "ccbridge-db-test")
	if err != nil {
		t.Fatalf("Failed to create temp dir: %v", err)
	}
	defer os.RemoveAll(tmpDir)

	dbPath := filepath.Join(tmpDir, "test.db")

	// Create database connection
	cfg := Config{
		Type: DialectSQLite,
		URL:  dbPath,
	}

	db, err := New(cfg)
	if err != nil {
		t.Fatalf("Failed to create database: %v", err)
	}
	defer db.Close()

	// Run migrations
	if err := RunMigrations(db); err != nil {
		t.Fatalf("Failed to run migrations: %v", err)
	}

	// Verify tables were created
	tables := []string{"settings", "channels", "model_pricing", "model_aliases", "channel_usage", "schema_migrations"}
	for _, table := range tables {
		exists, err := TableExists(db, table)
		if err != nil {
			t.Errorf("Failed to check table %s: %v", table, err)
			continue
		}
		if !exists {
			t.Errorf("Table %s was not created", table)
		}
	}

	// Verify migration was recorded
	var version int
	err = db.QueryRow("SELECT MAX(version) FROM schema_migrations").Scan(&version)
	if err != nil {
		t.Fatalf("Failed to get migration version: %v", err)
	}
	if version < 1 {
		t.Errorf("Expected migration version >= 1, got %d", version)
	}
}

func TestRunMigrationsCreatesUserCreditTables(t *testing.T) {
	db := newTestSQLiteDB(t)
	defer db.Close()

	if err := RunMigrations(db); err != nil {
		t.Fatalf("RunMigrations() error = %v", err)
	}

	assertTableExists(t, db.Raw(), "user_credit_accounts")
	assertTableExists(t, db.Raw(), "user_credit_transactions")
	assertIndexExists(t, db.Raw(), "idx_user_credit_transactions_user_created")
	assertIndexExists(t, db.Raw(), "idx_user_credit_transactions_source_request")
}

func TestSettingsTable(t *testing.T) {
	// Create temp directory for test database
	tmpDir, err := os.MkdirTemp("", "ccbridge-db-test")
	if err != nil {
		t.Fatalf("Failed to create temp dir: %v", err)
	}
	defer os.RemoveAll(tmpDir)

	dbPath := filepath.Join(tmpDir, "test.db")

	cfg := Config{
		Type: DialectSQLite,
		URL:  dbPath,
	}

	db, err := New(cfg)
	if err != nil {
		t.Fatalf("Failed to create database: %v", err)
	}
	defer db.Close()

	if err := RunMigrations(db); err != nil {
		t.Fatalf("Failed to run migrations: %v", err)
	}

	// Insert a setting
	_, err = db.Exec("INSERT INTO settings (key, value, category) VALUES (?, ?, ?)",
		"test_key", "test_value", "test_category")
	if err != nil {
		t.Fatalf("Failed to insert setting: %v", err)
	}

	// Read it back
	var value string
	err = db.QueryRow("SELECT value FROM settings WHERE key = ?", "test_key").Scan(&value)
	if err != nil {
		t.Fatalf("Failed to read setting: %v", err)
	}
	if value != "test_value" {
		t.Errorf("Expected value 'test_value', got '%s'", value)
	}

	// Update it
	_, err = db.Exec("UPDATE settings SET value = ? WHERE key = ?", "updated_value", "test_key")
	if err != nil {
		t.Fatalf("Failed to update setting: %v", err)
	}

	// Verify update
	err = db.QueryRow("SELECT value FROM settings WHERE key = ?", "test_key").Scan(&value)
	if err != nil {
		t.Fatalf("Failed to read updated setting: %v", err)
	}
	if value != "updated_value" {
		t.Errorf("Expected value 'updated_value', got '%s'", value)
	}

	// Delete it
	_, err = db.Exec("DELETE FROM settings WHERE key = ?", "test_key")
	if err != nil {
		t.Fatalf("Failed to delete setting: %v", err)
	}

	// Verify deletion
	var count int
	err = db.QueryRow("SELECT COUNT(*) FROM settings WHERE key = ?", "test_key").Scan(&count)
	if err != nil {
		t.Fatalf("Failed to count settings: %v", err)
	}
	if count != 0 {
		t.Errorf("Expected 0 settings, got %d", count)
	}
}

func TestChannelsTable(t *testing.T) {
	tmpDir, err := os.MkdirTemp("", "ccbridge-db-test")
	if err != nil {
		t.Fatalf("Failed to create temp dir: %v", err)
	}
	defer os.RemoveAll(tmpDir)

	dbPath := filepath.Join(tmpDir, "test.db")

	cfg := Config{
		Type: DialectSQLite,
		URL:  dbPath,
	}

	db, err := New(cfg)
	if err != nil {
		t.Fatalf("Failed to create database: %v", err)
	}
	defer db.Close()

	if err := RunMigrations(db); err != nil {
		t.Fatalf("Failed to run migrations: %v", err)
	}

	// Insert a channel
	_, err = db.Exec(`
		INSERT INTO channels (channel_id, channel_type, name, service_type, base_url, status, api_keys)
		VALUES (?, ?, ?, ?, ?, ?, ?)`,
		"ch001", "messages", "Test Channel", "claude", "https://api.anthropic.com", "active", `["sk-test-key"]`)
	if err != nil {
		t.Fatalf("Failed to insert channel: %v", err)
	}

	// Read it back
	var name, apiKeys string
	err = db.QueryRow("SELECT name, api_keys FROM channels WHERE channel_id = ?", "ch001").Scan(&name, &apiKeys)
	if err != nil {
		t.Fatalf("Failed to read channel: %v", err)
	}
	if name != "Test Channel" {
		t.Errorf("Expected name 'Test Channel', got '%s'", name)
	}
	if apiKeys != `["sk-test-key"]` {
		t.Errorf("Expected api_keys '[\"sk-test-key\"]', got '%s'", apiKeys)
	}
}

func TestTransaction(t *testing.T) {
	tmpDir, err := os.MkdirTemp("", "ccbridge-db-test")
	if err != nil {
		t.Fatalf("Failed to create temp dir: %v", err)
	}
	defer os.RemoveAll(tmpDir)

	dbPath := filepath.Join(tmpDir, "test.db")

	cfg := Config{
		Type: DialectSQLite,
		URL:  dbPath,
	}

	db, err := New(cfg)
	if err != nil {
		t.Fatalf("Failed to create database: %v", err)
	}
	defer db.Close()

	if err := RunMigrations(db); err != nil {
		t.Fatalf("Failed to run migrations: %v", err)
	}

	// Test successful transaction
	err = Transaction(db, func(tx *Tx) error {
		_, err := tx.Exec("INSERT INTO settings (key, value, category) VALUES (?, ?, ?)",
			"tx_key1", "tx_value1", "test")
		if err != nil {
			return err
		}
		_, err = tx.Exec("INSERT INTO settings (key, value, category) VALUES (?, ?, ?)",
			"tx_key2", "tx_value2", "test")
		return err
	})
	if err != nil {
		t.Fatalf("Transaction failed: %v", err)
	}

	// Verify both inserts were committed
	var count int
	err = db.QueryRow("SELECT COUNT(*) FROM settings WHERE category = ?", "test").Scan(&count)
	if err != nil {
		t.Fatalf("Failed to count settings: %v", err)
	}
	if count != 2 {
		t.Errorf("Expected 2 settings, got %d", count)
	}

	// Test failed transaction (rollback)
	err = Transaction(db, func(tx *Tx) error {
		_, err := tx.Exec("INSERT INTO settings (key, value, category) VALUES (?, ?, ?)",
			"tx_key3", "tx_value3", "test")
		if err != nil {
			return err
		}
		// This should fail due to duplicate key
		_, err = tx.Exec("INSERT INTO settings (key, value, category) VALUES (?, ?, ?)",
			"tx_key1", "duplicate", "test")
		return err
	})
	if err == nil {
		t.Error("Expected transaction to fail due to duplicate key")
	}

	// Verify tx_key3 was NOT inserted (rollback worked)
	err = db.QueryRow("SELECT COUNT(*) FROM settings WHERE key = ?", "tx_key3").Scan(&count)
	if err != nil {
		t.Fatalf("Failed to count settings: %v", err)
	}
	if count != 0 {
		t.Errorf("Expected 0 (rollback), got %d", count)
	}
}

func TestDialectHelper(t *testing.T) {
	sqliteHelper := NewDialectHelper(DialectSQLite)
	pgHelper := NewDialectHelper(DialectPostgreSQL)

	// Test placeholder
	if sqliteHelper.Placeholder(1) != "?" {
		t.Errorf("SQLite placeholder should be ?, got %s", sqliteHelper.Placeholder(1))
	}
	if pgHelper.Placeholder(1) != "$1" {
		t.Errorf("PostgreSQL placeholder should be $1, got %s", pgHelper.Placeholder(1))
	}
	if pgHelper.Placeholder(3) != "$3" {
		t.Errorf("PostgreSQL placeholder should be $3, got %s", pgHelper.Placeholder(3))
	}

	// Test auto-increment
	if sqliteHelper.AutoIncrementPK() != "INTEGER PRIMARY KEY AUTOINCREMENT" {
		t.Errorf("SQLite auto-increment mismatch")
	}
	if pgHelper.AutoIncrementPK() != "SERIAL PRIMARY KEY" {
		t.Errorf("PostgreSQL auto-increment mismatch")
	}

	// Test datetime type
	if sqliteHelper.DatetimeType() != "DATETIME" {
		t.Errorf("SQLite datetime mismatch")
	}
	if pgHelper.DatetimeType() != "TIMESTAMP WITH TIME ZONE" {
		t.Errorf("PostgreSQL datetime mismatch")
	}
}

func TestRunMigrations_AddsRequestRemovedHeadersToExistingDebugLogsTable(t *testing.T) {
	tmpDir, err := os.MkdirTemp("", "ccbridge-db-test")
	if err != nil {
		t.Fatalf("Failed to create temp dir: %v", err)
	}
	defer os.RemoveAll(tmpDir)

	dbPath := filepath.Join(tmpDir, "test.db")

	db, err := New(Config{
		Type: DialectSQLite,
		URL:  dbPath,
	})
	if err != nil {
		t.Fatalf("Failed to create database: %v", err)
	}
	defer db.Close()

	_, err = db.Exec(`
		CREATE TABLE schema_migrations (
			version INTEGER PRIMARY KEY,
			name TEXT NOT NULL,
			applied_at DATETIME DEFAULT CURRENT_TIMESTAMP
		);
		INSERT INTO schema_migrations (version, name) VALUES (12, 'request_logs_priced_by_target_model');

		CREATE TABLE request_debug_logs (
			request_id TEXT PRIMARY KEY,
			request_method TEXT NOT NULL,
			request_path TEXT NOT NULL,
			request_headers BLOB,
			request_body BLOB,
			request_body_size INTEGER DEFAULT 0,
			response_status INTEGER DEFAULT 0,
			response_headers BLOB,
			response_body BLOB,
			response_body_size INTEGER DEFAULT 0,
			created_at DATETIME DEFAULT CURRENT_TIMESTAMP
		);

		CREATE TABLE channel_quota (
			channel_id INTEGER PRIMARY KEY,
			channel_name TEXT NOT NULL,
			updated_at DATETIME DEFAULT CURRENT_TIMESTAMP
		);

		CREATE TABLE channels (
			id INTEGER PRIMARY KEY AUTOINCREMENT
		);

		CREATE TABLE request_logs (
			id TEXT PRIMARY KEY,
			initial_time DATETIME NOT NULL,
			provider TEXT NOT NULL,
			model TEXT NOT NULL,
			stream BOOLEAN NOT NULL
		);

		CREATE TABLE api_keys (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			key_hash TEXT NOT NULL UNIQUE,
			name TEXT,
			created_at DATETIME DEFAULT CURRENT_TIMESTAMP
		);
	`)
	if err != nil {
		t.Fatalf("Failed to set up legacy schema: %v", err)
	}

	if err := RunMigrations(db); err != nil {
		t.Fatalf("RunMigrations failed: %v", err)
	}

	var count int
	err = db.QueryRow(`SELECT COUNT(*) FROM pragma_table_info('request_debug_logs') WHERE name = 'request_removed_headers'`).Scan(&count)
	if err != nil {
		t.Fatalf("Failed to inspect request_debug_logs schema: %v", err)
	}
	if count != 1 {
		t.Fatalf("Expected request_removed_headers column to exist after migration, got %d", count)
	}
}

func TestRunMigrations_AddsChannelStableIDToExistingChannelQuotaTable(t *testing.T) {
	tmpDir, err := os.MkdirTemp("", "ccbridge-db-test")
	if err != nil {
		t.Fatalf("Failed to create temp dir: %v", err)
	}
	defer os.RemoveAll(tmpDir)

	dbPath := filepath.Join(tmpDir, "test.db")

	db, err := New(Config{
		Type: DialectSQLite,
		URL:  dbPath,
	})
	if err != nil {
		t.Fatalf("Failed to create database: %v", err)
	}
	defer db.Close()

	_, err = db.Exec(`
		CREATE TABLE schema_migrations (
			version INTEGER PRIMARY KEY,
			name TEXT NOT NULL,
			applied_at DATETIME DEFAULT CURRENT_TIMESTAMP
		);
		INSERT INTO schema_migrations (version, name) VALUES (13, 'request_debug_logs_removed_headers');

		CREATE TABLE channel_quota (
			channel_id INTEGER PRIMARY KEY,
			channel_name TEXT NOT NULL,
			plan_type TEXT,
			primary_used_percent INTEGER DEFAULT 0,
			primary_window_minutes INTEGER DEFAULT 0,
			primary_reset_at DATETIME,
			secondary_used_percent INTEGER DEFAULT 0,
			secondary_window_minutes INTEGER DEFAULT 0,
			secondary_reset_at DATETIME,
			credits_has_credits BOOLEAN DEFAULT 0,
			credits_unlimited BOOLEAN DEFAULT 0,
			credits_balance TEXT,
			is_exceeded BOOLEAN DEFAULT 0,
			exceeded_at DATETIME,
			recover_at DATETIME,
			exceeded_reason TEXT,
			updated_at DATETIME DEFAULT CURRENT_TIMESTAMP
		);

		CREATE TABLE channels (
			id INTEGER PRIMARY KEY AUTOINCREMENT
		);

		CREATE TABLE request_logs (
			id TEXT PRIMARY KEY,
			initial_time DATETIME NOT NULL,
			provider TEXT NOT NULL,
			model TEXT NOT NULL,
			stream BOOLEAN NOT NULL
		);

		CREATE TABLE api_keys (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			key_hash TEXT NOT NULL UNIQUE,
			name TEXT,
			created_at DATETIME DEFAULT CURRENT_TIMESTAMP
		);
	`)
	if err != nil {
		t.Fatalf("Failed to set up legacy schema: %v", err)
	}

	if err := RunMigrations(db); err != nil {
		t.Fatalf("RunMigrations failed: %v", err)
	}

	var count int
	err = db.QueryRow(`SELECT COUNT(*) FROM pragma_table_info('channel_quota') WHERE name = 'channel_stable_id'`).Scan(&count)
	if err != nil {
		t.Fatalf("Failed to inspect channel_quota schema: %v", err)
	}
	if count != 1 {
		t.Fatalf("Expected channel_stable_id column to exist after migration, got %d", count)
	}
}

func TestRunMigrations_AddsRequestLogMetadataColumnsToExistingRequestLogsTable(t *testing.T) {
	tmpDir, err := os.MkdirTemp("", "ccbridge-db-test")
	if err != nil {
		t.Fatalf("Failed to create temp dir: %v", err)
	}
	defer os.RemoveAll(tmpDir)

	dbPath := filepath.Join(tmpDir, "test.db")

	db, err := New(Config{
		Type: DialectSQLite,
		URL:  dbPath,
	})
	if err != nil {
		t.Fatalf("Failed to create database: %v", err)
	}
	defer db.Close()

	_, err = db.Exec(`
		CREATE TABLE schema_migrations (
			version INTEGER PRIMARY KEY,
			name TEXT NOT NULL,
			applied_at DATETIME DEFAULT CURRENT_TIMESTAMP
		);
		INSERT INTO schema_migrations (version, name) VALUES (15, 'config_revision');

		CREATE TABLE channels (
			id INTEGER PRIMARY KEY AUTOINCREMENT
		);

		CREATE TABLE channel_quota (
			channel_id INTEGER PRIMARY KEY
		);

		CREATE TABLE request_logs (
			id TEXT PRIMARY KEY,
			status TEXT DEFAULT 'completed',
			initial_time DATETIME NOT NULL,
			first_token_time DATETIME,
			first_token_duration_ms INTEGER DEFAULT 0,
			complete_time DATETIME,
			duration_ms INTEGER DEFAULT 0,
			provider TEXT NOT NULL,
			provider_name TEXT,
			model TEXT NOT NULL,
			response_model TEXT,
			reasoning_effort TEXT,
			service_tier TEXT,
			service_tier_overridden BOOLEAN DEFAULT 0,
			priced_by_target_model BOOLEAN DEFAULT 0,
			original_x_initiator TEXT,
			effective_x_initiator TEXT,
			input_tokens INTEGER DEFAULT 0,
			output_tokens INTEGER DEFAULT 0,
			cache_creation_input_tokens INTEGER DEFAULT 0,
			cache_read_input_tokens INTEGER DEFAULT 0,
			total_tokens INTEGER DEFAULT 0,
			price REAL DEFAULT 0,
			input_cost REAL DEFAULT 0,
			output_cost REAL DEFAULT 0,
			cache_creation_cost REAL DEFAULT 0,
			cache_read_cost REAL DEFAULT 0,
			http_status INTEGER DEFAULT 0,
			stream BOOLEAN NOT NULL,
			channel_id INTEGER,
			channel_uid TEXT,
			channel_name TEXT,
			endpoint TEXT,
			client_id TEXT,
			session_id TEXT,
			api_key_id INTEGER,
			error TEXT,
			upstream_error TEXT,
			failover_info TEXT,
			created_at DATETIME DEFAULT CURRENT_TIMESTAMP
		);

		CREATE TABLE api_keys (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			key_hash TEXT NOT NULL UNIQUE,
			name TEXT,
			created_at DATETIME DEFAULT CURRENT_TIMESTAMP
		);
	`)
	if err != nil {
		t.Fatalf("Failed to set up legacy request_logs schema: %v", err)
	}

	if err := RunMigrations(db); err != nil {
		t.Fatalf("RunMigrations failed: %v", err)
	}

	var count int
	for _, column := range []string{"transport", "domain"} {
		err = db.QueryRow(`SELECT COUNT(*) FROM pragma_table_info('request_logs') WHERE name = ?`, column).Scan(&count)
		if err != nil {
			t.Fatalf("Failed to inspect request_logs schema for %s: %v", column, err)
		}
		if count != 1 {
			t.Fatalf("Expected %s column to exist after migration, got %d", column, count)
		}
	}
}

func TestRunMigrations_AddsWebPortalAuthSchemaToExistingDatabase(t *testing.T) {
	db := newTestSQLiteDB(t)
	defer db.Close()

	_, err := db.Exec(`
		CREATE TABLE schema_migrations (
			version INTEGER PRIMARY KEY,
			name TEXT NOT NULL,
			applied_at DATETIME DEFAULT CURRENT_TIMESTAMP
		);
		INSERT INTO schema_migrations (version, name) VALUES (22, 'channels_continue_thinking_enabled');

		-- A real database at version 22 already has channels: migration 022 alters it.
		-- Later migrations that add channel columns need it present.
		CREATE TABLE channels (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			channel_id TEXT NOT NULL,
			channel_type TEXT NOT NULL,
			name TEXT NOT NULL
		);

		CREATE TABLE api_keys (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			key_hash TEXT NOT NULL UNIQUE,
			name TEXT,
			created_at DATETIME DEFAULT CURRENT_TIMESTAMP
		);

		CREATE TABLE request_logs (
			id TEXT PRIMARY KEY,
			initial_time DATETIME NOT NULL,
			provider TEXT NOT NULL,
			model TEXT NOT NULL,
			stream BOOLEAN NOT NULL
		);

		-- A real database at version 22 already has request_debug_logs (created in 021).
		CREATE TABLE request_debug_logs (
			request_id TEXT PRIMARY KEY
		);
	`)
	if err != nil {
		t.Fatalf("Failed to set up existing schema: %v", err)
	}

	if err := RunMigrations(db); err != nil {
		t.Fatalf("RunMigrations failed: %v", err)
	}

	assertColumnExists(t, db.Raw(), "users", "username_normalized")
	assertColumnExists(t, db.Raw(), "web_sessions", "token_hash")
	assertColumnExists(t, db.Raw(), "api_keys", "owner_user_id")
}

func TestRunMigrations_RetriesPartiallyAppliedWebPortalAuthSchema(t *testing.T) {
	db := newTestSQLiteDB(t)
	defer db.Close()

	_, err := db.Exec(`
		CREATE TABLE schema_migrations (
			version INTEGER PRIMARY KEY,
			name TEXT NOT NULL,
			applied_at DATETIME DEFAULT CURRENT_TIMESTAMP
		);
		INSERT INTO schema_migrations (version, name) VALUES (22, 'channels_continue_thinking_enabled');

		-- A real database at version 22 already has channels: migration 022 alters it.
		-- Later migrations that add channel columns need it present.
		CREATE TABLE channels (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			channel_id TEXT NOT NULL,
			channel_type TEXT NOT NULL,
			name TEXT NOT NULL
		);

		CREATE TABLE users (
			id TEXT PRIMARY KEY,
			username TEXT NOT NULL UNIQUE,
			username_normalized TEXT NOT NULL UNIQUE,
			password_hash TEXT NOT NULL,
			role TEXT NOT NULL CHECK (role IN ('admin', 'user')),
			status TEXT NOT NULL DEFAULT 'active',
			created_at DATETIME DEFAULT CURRENT_TIMESTAMP,
			updated_at DATETIME DEFAULT CURRENT_TIMESTAMP,
			last_login_at DATETIME
		);

		CREATE TABLE web_sessions (
			id TEXT PRIMARY KEY,
			user_id TEXT NOT NULL,
			token_hash TEXT NOT NULL UNIQUE,
			csrf_token_hash TEXT NOT NULL,
			expires_at DATETIME NOT NULL,
			created_at DATETIME DEFAULT CURRENT_TIMESTAMP,
			last_seen_at DATETIME,
			FOREIGN KEY (user_id) REFERENCES users(id)
		);

		CREATE TABLE api_keys (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			key_hash TEXT NOT NULL UNIQUE,
			owner_user_id TEXT,
			name TEXT,
			created_at DATETIME DEFAULT CURRENT_TIMESTAMP
		);

		CREATE TABLE request_logs (
			id TEXT PRIMARY KEY,
			initial_time DATETIME NOT NULL,
			provider TEXT NOT NULL,
			model TEXT NOT NULL,
			stream BOOLEAN NOT NULL
		);

		-- A real database at version 22 already has request_debug_logs (created in 021).
		CREATE TABLE request_debug_logs (
			request_id TEXT PRIMARY KEY
		);
	`)
	if err != nil {
		t.Fatalf("Failed to set up partially applied schema: %v", err)
	}

	if err := RunMigrations(db); err != nil {
		t.Fatalf("RunMigrations failed: %v", err)
	}

	assertTableExists(t, db.Raw(), "users")
	assertTableExists(t, db.Raw(), "web_sessions")
	assertMigrationRecorded(t, db.Raw(), 23)
	assertMigrationRecorded(t, db.Raw(), 24)
	assertIndexExists(t, db.Raw(), "idx_api_keys_owner_user_id")
	assertMigrationRecorded(t, db.Raw(), 25)
}

func TestConvertMigrationSQL_WebPortalAuthMigrationUsesPostgreSQLTypesAndPlaceholders(t *testing.T) {
	migration := findMigration(t, 23)

	converted := convertMigrationSQL(migration.Up, DialectPostgreSQL)

	if strings.Contains(converted, "DATETIME") {
		t.Fatalf("PostgreSQL migration should not contain SQLite DATETIME type:\n%s", converted)
	}
	if !strings.Contains(converted, "created_at TIMESTAMP WITH TIME ZONE DEFAULT CURRENT_TIMESTAMP") {
		t.Fatalf("PostgreSQL migration should convert created_at to TIMESTAMP WITH TIME ZONE:\n%s", converted)
	}
	if !strings.Contains(converted, "expires_at TIMESTAMP WITH TIME ZONE NOT NULL") {
		t.Fatalf("PostgreSQL migration should convert expires_at to TIMESTAMP WITH TIME ZONE:\n%s", converted)
	}

	recordQuery := "INSERT INTO schema_migrations (version, name) VALUES (?, ?)"
	convertedRecordQuery := ConvertPlaceholders(recordQuery, DialectPostgreSQL)
	expectedRecordQuery := "INSERT INTO schema_migrations (version, name) VALUES ($1, $2)"
	if convertedRecordQuery != expectedRecordQuery {
		t.Fatalf("PostgreSQL migration record query placeholder conversion failed.\nExpected: %s\nGot: %s",
			expectedRecordQuery, convertedRecordQuery)
	}
}

func TestConvertPlaceholders(t *testing.T) {
	query := "SELECT * FROM users WHERE id = ? AND name = ? AND active = ?"

	// SQLite should remain unchanged
	sqliteResult := ConvertPlaceholders(query, DialectSQLite)
	if sqliteResult != query {
		t.Errorf("SQLite query should not change, got: %s", sqliteResult)
	}

	// PostgreSQL should convert to $1, $2, $3
	expected := "SELECT * FROM users WHERE id = $1 AND name = $2 AND active = $3"
	pgResult := ConvertPlaceholders(query, DialectPostgreSQL)
	if pgResult != expected {
		t.Errorf("PostgreSQL conversion failed.\nExpected: %s\nGot: %s", expected, pgResult)
	}
}

func newTestSQLiteDB(t *testing.T) DB {
	t.Helper()

	tmpDir, err := os.MkdirTemp("", "ccbridge-db-test")
	if err != nil {
		t.Fatalf("Failed to create temp dir: %v", err)
	}
	t.Cleanup(func() {
		_ = os.RemoveAll(tmpDir)
	})

	dbPath := filepath.Join(tmpDir, "test.db")
	db, err := New(Config{
		Type: DialectSQLite,
		URL:  dbPath,
	})
	if err != nil {
		t.Fatalf("Failed to create database: %v", err)
	}

	return db
}

func assertTableExists(t *testing.T, db *sql.DB, table string) {
	t.Helper()

	var count int
	err := db.QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE type = 'table' AND name = ?`, table).Scan(&count)
	if err != nil {
		t.Fatalf("Failed to inspect table %s: %v", table, err)
	}
	if count != 1 {
		t.Fatalf("Expected table %s to exist, got %d", table, count)
	}
}

func assertColumnExists(t *testing.T, db *sql.DB, table, column string) {
	t.Helper()

	var count int
	err := db.QueryRow(`SELECT COUNT(*) FROM pragma_table_info(?) WHERE name = ?`, table, column).Scan(&count)
	if err != nil {
		t.Fatalf("Failed to inspect %s.%s: %v", table, column, err)
	}
	if count != 1 {
		t.Fatalf("Expected column %s.%s to exist, got %d", table, column, count)
	}
}

func assertMigrationRecorded(t *testing.T, db *sql.DB, version int) {
	t.Helper()

	var count int
	err := db.QueryRow(`SELECT COUNT(*) FROM schema_migrations WHERE version = ?`, version).Scan(&count)
	if err != nil {
		t.Fatalf("Failed to inspect migration %d: %v", version, err)
	}
	if count != 1 {
		t.Fatalf("Expected migration %d to be recorded, got %d", version, count)
	}
}

func assertIndexExists(t *testing.T, db *sql.DB, index string) {
	t.Helper()

	var count int
	err := db.QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE type = 'index' AND name = ?`, index).Scan(&count)
	if err != nil {
		t.Fatalf("Failed to inspect index %s: %v", index, err)
	}
	if count != 1 {
		t.Fatalf("Expected index %s to exist, got %d", index, count)
	}
}

func findMigration(t *testing.T, version int) Migration {
	t.Helper()

	migrations, err := loadMigrations()
	if err != nil {
		t.Fatalf("Failed to load migrations: %v", err)
	}

	for _, migration := range migrations {
		if migration.Version == version {
			return migration
		}
	}

	t.Fatalf("Expected migration %d to exist", version)
	return Migration{}
}

func TestRunMigrations_ArchiveDebugColumnsFreshAndPartial(t *testing.T) {
	t.Run("fresh upgrade from v33", func(t *testing.T) {
		db := newTestSQLiteDB(t)
		defer db.Close()

		_, err := db.Exec(`
			CREATE TABLE schema_migrations (
				version INTEGER PRIMARY KEY,
				name TEXT NOT NULL,
				applied_at DATETIME DEFAULT CURRENT_TIMESTAMP
			);
			INSERT INTO schema_migrations (version, name) VALUES (33, 'api_key_model_assignments');
            CREATE TABLE channels (id INTEGER PRIMARY KEY);
			CREATE TABLE invoices (invoice_number TEXT PRIMARY KEY);
			INSERT INTO invoices (invoice_number) VALUES ('I2026081001');
			CREATE TABLE request_logs (
				id TEXT PRIMARY KEY
			);
			CREATE TABLE request_debug_logs (
				request_id TEXT PRIMARY KEY
			);
		`)
		if err != nil {
			t.Fatalf("setup v33 schema: %v", err)
		}

		if err := RunMigrations(db); err != nil {
			t.Fatalf("RunMigrations failed: %v", err)
		}

		assertColumnExists(t, db.Raw(), "request_logs", "has_archived_debug")
		assertColumnExists(t, db.Raw(), "request_logs", "debug_capture_seq")
		assertColumnExists(t, db.Raw(), "request_debug_logs", "capture_seq")
		assertColumnExists(t, db.Raw(), "request_debug_logs", "local_purge_seq")
		assertColumnExists(t, db.Raw(), "invoices", "currency")
		assertColumnExists(t, db.Raw(), "invoices", "total_amount_cents")
		assertColumnExists(t, db.Raw(), "invoices", "currency_per_credit")
		var backfilledCurrency string
		var backfilledTotal sql.NullInt64
		var backfilledRate string
		if err := db.QueryRow(`SELECT currency, total_amount_cents, currency_per_credit FROM invoices WHERE invoice_number = ?`, "I2026081001").Scan(&backfilledCurrency, &backfilledTotal, &backfilledRate); err != nil {
			t.Fatalf("query backfilled invoice columns: %v", err)
		}
		if backfilledCurrency != "HKD" {
			t.Fatalf("expected backfilled invoice currency HKD, got %q", backfilledCurrency)
		}
		if backfilledTotal.Valid {
			t.Fatalf("expected legacy total_amount_cents to remain NULL, got %d", backfilledTotal.Int64)
		}
		if backfilledRate != "1" {
			t.Fatalf("expected backfilled currency_per_credit '1', got %q", backfilledRate)
		}
		for _, v := range []int{34, 35, 36, 37, 40, 41, 42} {
			assertMigrationRecorded(t, db.Raw(), v)
		}
	})

	t.Run("partial upgrade with duplicate column ignores", func(t *testing.T) {
		db := newTestSQLiteDB(t)
		defer db.Close()

		_, err := db.Exec(`
			CREATE TABLE schema_migrations (
				version INTEGER PRIMARY KEY,
				name TEXT NOT NULL,
				applied_at DATETIME DEFAULT CURRENT_TIMESTAMP
			);
			INSERT INTO schema_migrations (version, name) VALUES (33, 'api_key_model_assignments');
            CREATE TABLE channels (id INTEGER PRIMARY KEY);
			CREATE TABLE invoices (
				invoice_number TEXT PRIMARY KEY,
				currency TEXT NOT NULL DEFAULT 'HKD',
				total_amount_cents BIGINT,
				currency_per_credit TEXT NOT NULL DEFAULT '1'
			);
			CREATE TABLE request_logs (
				id TEXT PRIMARY KEY,
				has_archived_debug BOOLEAN NOT NULL DEFAULT 0
			);
			CREATE TABLE request_debug_logs (
				request_id TEXT PRIMARY KEY,
				capture_seq BIGINT NOT NULL DEFAULT 0
			);
		`)
		if err != nil {
			t.Fatalf("setup partial schema: %v", err)
		}

		if err := RunMigrations(db); err != nil {
			t.Fatalf("RunMigrations partial failed: %v", err)
		}

		assertColumnExists(t, db.Raw(), "request_logs", "has_archived_debug")
		assertColumnExists(t, db.Raw(), "request_logs", "debug_capture_seq")
		assertColumnExists(t, db.Raw(), "request_debug_logs", "capture_seq")
		assertColumnExists(t, db.Raw(), "request_debug_logs", "local_purge_seq")
		assertColumnExists(t, db.Raw(), "invoices", "currency")
		assertColumnExists(t, db.Raw(), "invoices", "total_amount_cents")
		assertColumnExists(t, db.Raw(), "invoices", "currency_per_credit")
		for _, v := range []int{34, 35, 36, 37, 40, 41, 42} {
			assertMigrationRecorded(t, db.Raw(), v)
		}
	})

	t.Run("postgres conversion", func(t *testing.T) {
		m34 := findMigration(t, 34)
		pg34 := convertMigrationSQL(m34.Up, DialectPostgreSQL)
		if !strings.Contains(pg34, "BOOLEAN NOT NULL DEFAULT FALSE") {
			t.Fatalf("expected PostgreSQL boolean default FALSE in 034, got:\n%s", pg34)
		}
		for _, v := range []int{35, 36, 37} {
			m := findMigration(t, v)
			pg := convertMigrationSQL(m.Up, DialectPostgreSQL)
			if !strings.Contains(pg, "BIGINT NOT NULL DEFAULT 0") {
				t.Fatalf("expected BIGINT NOT NULL DEFAULT 0 in %03d, got:\n%s", v, pg)
			}
		}

		m39 := findMigration(t, 39)
		pg39 := convertMigrationSQL(m39.Up, DialectPostgreSQL)
		if !strings.Contains(pg39, "TIMESTAMP WITH TIME ZONE DEFAULT CURRENT_TIMESTAMP") {
			t.Fatalf("expected TIMESTAMP WITH TIME ZONE in 039, got:\n%s", pg39)
		}
		if !strings.Contains(pg39, "ON DELETE CASCADE") {
			t.Fatalf("expected ON DELETE CASCADE in 039, got:\n%s", pg39)
		}

		m40 := findMigration(t, 40)
		pg40 := convertMigrationSQL(m40.Up, DialectPostgreSQL)
		if !strings.Contains(pg40, "ALTER TABLE invoices ADD COLUMN currency TEXT NOT NULL DEFAULT 'HKD'") {
			t.Fatalf("expected currency column migration in 040, got:\n%s", pg40)
		}

		m41 := findMigration(t, 41)
		pg41 := convertMigrationSQL(m41.Up, DialectPostgreSQL)
		if !strings.Contains(pg41, "ALTER TABLE invoices ADD COLUMN total_amount_cents BIGINT") {
			t.Fatalf("expected total_amount_cents column migration in 041, got:\n%s", pg41)
		}

		m42 := findMigration(t, 42)
		pg42 := convertMigrationSQL(m42.Up, DialectPostgreSQL)
		if !strings.Contains(pg42, "ALTER TABLE invoices ADD COLUMN currency_per_credit TEXT NOT NULL DEFAULT '1'") {
			t.Fatalf("expected currency_per_credit column migration in 042, got:\n%s", pg42)
		}
	})
}
