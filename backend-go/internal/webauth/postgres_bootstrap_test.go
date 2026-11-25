package webauth

import (
	"context"
	"os"
	"testing"

	"github.com/JillVernus/cc-bridge/internal/config"
	"github.com/JillVernus/cc-bridge/internal/database"
)

func TestPostgresWebPortalAuthBootstrap(t *testing.T) {
	dsn := os.Getenv("CC_BRIDGE_TEST_POSTGRES_DSN")
	if dsn == "" {
		t.Skip("CC_BRIDGE_TEST_POSTGRES_DSN is not set")
	}

	ctx := context.Background()
	db, err := database.New(database.Config{
		Type: database.DialectPostgreSQL,
		URL:  dsn,
	})
	if err != nil {
		t.Fatalf("connect postgres: %v", err)
	}
	t.Cleanup(func() {
		if err := db.Close(); err != nil {
			t.Fatalf("close postgres: %v", err)
		}
	})

	resetPostgresAuthTestSchema(t, db)
	createPostgresPreAuthSchema(t, db)

	if err := database.RunMigrations(db); err != nil {
		t.Fatalf("run migrations: %v", err)
	}

	assertPostgresTableExists(t, db, "users")
	assertPostgresTableExists(t, db, "web_sessions")
	assertPostgresColumnExists(t, db, "api_keys", "owner_user_id")

	service := NewService(NewStore(db))
	cfg := &config.EnvConfig{
		AdminUsername: "postgres-admin",
		AdminPassword: "postgres-password",
	}
	if err := service.BootstrapAdmin(ctx, cfg, db); err != nil {
		t.Fatalf("bootstrap admin: %v", err)
	}

	admin, err := service.store.GetUserByUsername(ctx, "postgres-admin")
	if err != nil {
		t.Fatalf("get bootstrap admin: %v", err)
	}

	var ownerID string
	if err := db.QueryRowContext(ctx, `SELECT owner_user_id FROM api_keys WHERE key_hash = ?`, "pg-key-hash").Scan(&ownerID); err != nil {
		t.Fatalf("read api key owner: %v", err)
	}
	if ownerID != admin.ID {
		t.Fatalf("expected api key owner %q, got %q", admin.ID, ownerID)
	}

	var logCount int
	if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM request_logs WHERE id = ?`, "req-existing").Scan(&logCount); err != nil {
		t.Fatalf("count request logs: %v", err)
	}
	if logCount != 1 {
		t.Fatalf("expected existing request log row to remain, got %d", logCount)
	}

	if err := service.BootstrapAdmin(ctx, cfg, db); err != nil {
		t.Fatalf("bootstrap admin second run: %v", err)
	}
	var userCount int
	if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM users WHERE username_normalized = ?`, "postgres-admin").Scan(&userCount); err != nil {
		t.Fatalf("count bootstrap admins: %v", err)
	}
	if userCount != 1 {
		t.Fatalf("expected retry-safe bootstrap to keep one admin, got %d", userCount)
	}
}

func resetPostgresAuthTestSchema(t *testing.T, db database.DB) {
	t.Helper()

	statements := []string{
		`DROP TABLE IF EXISTS user_billing_profiles`,
		`DROP TABLE IF EXISTS web_sessions`,
		`DROP TABLE IF EXISTS users`,
		`DROP TABLE IF EXISTS api_keys`,
		`DROP TABLE IF EXISTS request_logs`,
		`DROP TABLE IF EXISTS schema_migrations`,
	}
	for _, stmt := range statements {
		if _, err := db.Exec(stmt); err != nil {
			t.Fatalf("reset postgres schema with %q: %v", stmt, err)
		}
	}
}

func createPostgresPreAuthSchema(t *testing.T, db database.DB) {
	t.Helper()

	statements := []string{
		`CREATE TABLE schema_migrations (
			version INTEGER PRIMARY KEY,
			name TEXT NOT NULL,
			applied_at TIMESTAMP WITH TIME ZONE DEFAULT NOW()
		)`,
		`INSERT INTO schema_migrations (version, name) VALUES (22, 'channels_continue_thinking_enabled')`,
		`CREATE TABLE api_keys (
			id SERIAL PRIMARY KEY,
			name TEXT NOT NULL,
			key_hash TEXT NOT NULL UNIQUE,
			key_prefix TEXT NOT NULL,
			description TEXT,
			status TEXT NOT NULL DEFAULT 'active',
			is_admin BOOLEAN NOT NULL DEFAULT FALSE,
			rate_limit_rpm INTEGER NOT NULL DEFAULT 0,
			allowed_endpoints TEXT,
			allowed_channels_msg TEXT,
			allowed_channels_resp TEXT,
			allowed_channels_gemini TEXT,
			allowed_channels_chat TEXT,
			allowed_models TEXT,
			created_at TIMESTAMP WITH TIME ZONE DEFAULT NOW(),
			updated_at TIMESTAMP WITH TIME ZONE DEFAULT NOW(),
			last_used_at TIMESTAMP WITH TIME ZONE
		)`,
		`CREATE TABLE request_logs (
			id TEXT PRIMARY KEY,
			status TEXT DEFAULT 'completed',
			initial_time TIMESTAMP WITH TIME ZONE NOT NULL,
			provider TEXT NOT NULL,
			model TEXT NOT NULL,
			stream BOOLEAN NOT NULL,
			api_key_id INTEGER,
			created_at TIMESTAMP WITH TIME ZONE DEFAULT NOW()
		)`,
		`INSERT INTO api_keys (name, key_hash, key_prefix, status, is_admin, rate_limit_rpm)
			VALUES ('existing key', 'pg-key-hash', 'pg-key', 'active', TRUE, 0)`,
		`INSERT INTO request_logs (id, status, initial_time, provider, model, stream, api_key_id)
			VALUES ('req-existing', 'completed', NOW(), 'provider', 'model', FALSE, 1)`,
	}
	for _, stmt := range statements {
		if _, err := db.Exec(stmt); err != nil {
			t.Fatalf("create postgres pre-auth schema with %q: %v", stmt, err)
		}
	}
}

func assertPostgresTableExists(t *testing.T, db database.DB, table string) {
	t.Helper()

	exists, err := database.TableExists(db, table)
	if err != nil {
		t.Fatalf("check table %s: %v", table, err)
	}
	if !exists {
		t.Fatalf("expected table %s to exist", table)
	}
}

func assertPostgresColumnExists(t *testing.T, db database.DB, table, column string) {
	t.Helper()

	exists, err := database.ColumnExists(db, table, column)
	if err != nil {
		t.Fatalf("check column %s.%s: %v", table, column, err)
	}
	if !exists {
		t.Fatalf("expected column %s.%s to exist", table, column)
	}
}
