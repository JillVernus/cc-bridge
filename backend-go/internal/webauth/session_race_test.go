package webauth

import (
	"context"
	"errors"
	"os"
	"testing"
	"time"

	"github.com/JillVernus/cc-bridge/internal/config"
	"github.com/JillVernus/cc-bridge/internal/database"
)

// A login verifies the password first and stores its session later. Whatever happens to the
// account in between must decide whether that session may exist.
func TestCreateSessionRefusesOutdatedLogin(t *testing.T) {
	tests := []struct {
		name   string
		change func(ctx context.Context, service *Service, userID string) error
	}{
		{"password reset", func(ctx context.Context, service *Service, userID string) error {
			return service.ResetPassword(ctx, userID, "replacement-password")
		}},
		{"password change", func(ctx context.Context, service *Service, userID string) error {
			return service.ChangePassword(ctx, userID, "original-password", "replacement-password")
		}},
		{"user disabled", func(ctx context.Context, service *Service, userID string) error {
			return service.DisableUser(ctx, "", userID)
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx := context.Background()
			service, store, _ := newTestService(t)
			verified, err := service.CreateUser(ctx, "member", "original-password", RoleUser)
			if err != nil {
				t.Fatalf("create user: %v", err)
			}
			if err := tt.change(ctx, service, verified.ID); err != nil {
				t.Fatalf("change account: %v", err)
			}

			_, err = store.CreateSession(ctx, verified.ID, verified.PasswordHash, "token", "csrf", time.Now().Add(time.Hour))
			if !errors.Is(err, ErrInvalidCredentials) {
				t.Fatalf("CreateSession() error = %v, want ErrInvalidCredentials", err)
			}
			if _, _, err := store.GetSessionByTokenHash(ctx, "token"); !errors.Is(err, ErrNotFound) {
				t.Fatalf("session was stored: %v", err)
			}
		})
	}
}

func TestReplacePasswordHashRequiresTheVerifiedHash(t *testing.T) {
	ctx := context.Background()
	service, store, _ := newTestService(t)
	verified, err := service.CreateUser(ctx, "member", "original-password", RoleUser)
	if err != nil {
		t.Fatalf("create user: %v", err)
	}
	if err := service.ResetPassword(ctx, verified.ID, "replacement-password"); err != nil {
		t.Fatalf("reset password: %v", err)
	}
	if err := store.ReplacePasswordHash(ctx, verified.ID, verified.PasswordHash, "stale-writer"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("ReplacePasswordHash() error = %v, want ErrNotFound", err)
	}
	if _, _, _, err := service.Login(ctx, "member", "replacement-password"); err != nil {
		t.Fatalf("the reset password no longer works: %v", err)
	}
}

func TestBootstrapRefusesPublishedSamplePassword(t *testing.T) {
	for _, reset := range []bool{false, true} {
		service, _, db := newTestService(t)
		err := service.BootstrapAdmin(context.Background(), &config.EnvConfig{
			AdminUsername: "admin",
			AdminPassword: "change-this-before-first-start",
			AdminReset:    reset,
		}, db)
		if !errors.Is(err, ErrSampleAdminPassword) {
			t.Fatalf("reset=%v: BootstrapAdmin() error = %v, want ErrSampleAdminPassword", reset, err)
		}
	}
}

// Only PostgreSQL has writers that truly overlap: the insert must wait for an uncommitted password
// update and then see its result.
func TestPostgresCreateSessionWaitsForPasswordUpdate(t *testing.T) {
	dsn := os.Getenv("CC_BRIDGE_TEST_POSTGRES_DSN")
	if dsn == "" {
		t.Skip("CC_BRIDGE_TEST_POSTGRES_DSN is not set")
	}
	ctx := context.Background()
	db, err := database.New(database.Config{Type: database.DialectPostgreSQL, URL: dsn})
	if err != nil {
		t.Fatalf("connect postgres: %v", err)
	}
	defer db.Close()
	resetPostgresAuthTestSchema(t, db)
	createPostgresPreAuthSchema(t, db)
	if err := database.RunMigrations(db); err != nil {
		t.Fatalf("run migrations: %v", err)
	}
	store := NewStore(db)
	user, err := NewService(store).CreateUser(ctx, "member", "original-password", RoleUser)
	if err != nil {
		t.Fatalf("create user: %v", err)
	}
	if _, err := store.CreateSession(ctx, user.ID, user.PasswordHash, "first", "csrf", time.Now().Add(time.Hour)); err != nil {
		t.Fatalf("create session with the current hash: %v", err)
	}

	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatalf("begin: %v", err)
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.ExecContext(ctx, `UPDATE users SET password_hash = 'replaced' WHERE id = $1`, user.ID); err != nil {
		t.Fatalf("update password: %v", err)
	}
	result := make(chan error, 1)
	go func() {
		_, err := store.CreateSession(ctx, user.ID, user.PasswordHash, "second", "csrf", time.Now().Add(time.Hour))
		result <- err
	}()
	select {
	case err := <-result:
		t.Fatalf("CreateSession() did not wait for the update: %v", err)
	case <-time.After(300 * time.Millisecond):
	}
	if err := tx.Commit(); err != nil {
		t.Fatalf("commit: %v", err)
	}
	if err := <-result; !errors.Is(err, ErrInvalidCredentials) {
		t.Fatalf("CreateSession() error = %v, want ErrInvalidCredentials", err)
	}
}
