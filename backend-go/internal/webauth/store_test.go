package webauth

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/JillVernus/cc-bridge/internal/database"
)

func newTestStore(t *testing.T) (*Store, database.DB) {
	t.Helper()

	db, err := database.New(database.Config{
		Type: database.DialectSQLite,
		URL:  filepath.Join(t.TempDir(), "webauth-test.db"),
	})
	if err != nil {
		t.Fatalf("create database: %v", err)
	}
	t.Cleanup(func() {
		if err := db.Close(); err != nil {
			t.Fatalf("close database: %v", err)
		}
	})

	if err := database.RunMigrations(db); err != nil {
		t.Fatalf("run migrations: %v", err)
	}

	return NewStore(db), db
}

func TestNormalizeUsername(t *testing.T) {
	if got := NormalizeUsername(" Admin "); got != "admin" {
		t.Fatalf("expected normalized username %q, got %q", "admin", got)
	}
}

func TestCreateUserRejectsNormalizedDuplicate(t *testing.T) {
	ctx := context.Background()
	store, _ := newTestStore(t)

	if _, err := store.CreateUser(ctx, "Admin", "hash-1", RoleAdmin); err != nil {
		t.Fatalf("create first user: %v", err)
	}
	if _, err := store.CreateUser(ctx, "admin", "hash-2", RoleUser); err == nil {
		t.Fatal("expected duplicate normalized username to fail")
	}
}

func TestUserLifecycleAndAdminCount(t *testing.T) {
	ctx := context.Background()
	store, _ := newTestStore(t)

	user, err := store.CreateUser(ctx, "Admin", "hash", RoleAdmin)
	if err != nil {
		t.Fatalf("create user: %v", err)
	}
	if user.ID == "" {
		t.Fatal("expected user ID")
	}
	if user.UsernameNormalized != "admin" {
		t.Fatalf("expected normalized username admin, got %q", user.UsernameNormalized)
	}
	if user.Status != UserStatusActive {
		t.Fatalf("expected active user, got %q", user.Status)
	}

	byID, err := store.GetUserByID(ctx, user.ID)
	if err != nil {
		t.Fatalf("find by id: %v", err)
	}
	if byID.Username != "Admin" {
		t.Fatalf("expected username Admin, got %q", byID.Username)
	}

	byUsername, err := store.GetUserByUsername(ctx, " ADMIN ")
	if err != nil {
		t.Fatalf("find by normalized username: %v", err)
	}
	if byUsername.ID != user.ID {
		t.Fatalf("expected user id %q, got %q", user.ID, byUsername.ID)
	}

	users, err := store.ListUsers(ctx)
	if err != nil {
		t.Fatalf("list users: %v", err)
	}
	if len(users) != 1 {
		t.Fatalf("expected 1 user, got %d", len(users))
	}

	count, err := store.CountActiveAdmins(ctx)
	if err != nil {
		t.Fatalf("count active admins: %v", err)
	}
	if count != 1 {
		t.Fatalf("expected 1 active admin, got %d", count)
	}

	if err := store.SetUserStatus(ctx, user.ID, UserStatusDisabled); err != nil {
		t.Fatalf("disable user: %v", err)
	}
	count, err = store.CountActiveAdmins(ctx)
	if err != nil {
		t.Fatalf("count active admins after disable: %v", err)
	}
	if count != 0 {
		t.Fatalf("expected 0 active admins after disable, got %d", count)
	}

	if err := store.SetUserStatus(ctx, user.ID, UserStatusActive); err != nil {
		t.Fatalf("re-enable user: %v", err)
	}
	if err := store.SetUserRole(ctx, user.ID, RoleUser); err != nil {
		t.Fatalf("set user role: %v", err)
	}
	count, err = store.CountActiveAdmins(ctx)
	if err != nil {
		t.Fatalf("count active admins after demotion: %v", err)
	}
	if count != 0 {
		t.Fatalf("expected 0 active admins after demotion, got %d", count)
	}
}

func TestUserPermissionPolicyPersists(t *testing.T) {
	ctx := context.Background()
	store, _ := newTestStore(t)

	user, err := store.CreateUser(ctx, "User", "hash", RoleUser)
	if err != nil {
		t.Fatalf("create user: %v", err)
	}

	if err := store.SetUserPermissions(ctx, user.ID, []string{"messages", "responses"}, []string{"gpt-*"}); err != nil {
		t.Fatalf("set user permissions: %v", err)
	}

	got, err := store.GetUserByID(ctx, user.ID)
	if err != nil {
		t.Fatalf("get user: %v", err)
	}
	if !sameStringSlice(got.AllowedEndpoints, []string{"messages", "responses"}) {
		t.Fatalf("allowed endpoints = %#v", got.AllowedEndpoints)
	}
	if !sameStringSlice(got.AllowedModels, []string{"gpt-*"}) {
		t.Fatalf("allowed models = %#v", got.AllowedModels)
	}

	if err := store.SetUserPermissions(ctx, user.ID, nil, nil); err != nil {
		t.Fatalf("clear user permissions: %v", err)
	}
	got, err = store.GetUserByID(ctx, user.ID)
	if err != nil {
		t.Fatalf("get cleared user: %v", err)
	}
	if len(got.AllowedEndpoints) != 0 || len(got.AllowedModels) != 0 {
		t.Fatalf("expected cleared permissions, got endpoints=%#v models=%#v", got.AllowedEndpoints, got.AllowedModels)
	}
}

func TestSessionsByTokenHash(t *testing.T) {
	ctx := context.Background()
	store, _ := newTestStore(t)

	user, err := store.CreateUser(ctx, "Admin", "hash", RoleAdmin)
	if err != nil {
		t.Fatalf("create user: %v", err)
	}
	session, err := store.CreateSession(ctx, user.ID, user.PasswordHash, "token-hash", "csrf-hash", time.Now().Add(time.Hour))
	if err != nil {
		t.Fatalf("create session: %v", err)
	}
	if session.ID == "" {
		t.Fatal("expected session ID")
	}

	gotSession, gotUser, err := store.GetSessionByTokenHash(ctx, "token-hash")
	if err != nil {
		t.Fatalf("get session by token hash: %v", err)
	}
	if gotSession.ID != session.ID {
		t.Fatalf("expected session id %q, got %q", session.ID, gotSession.ID)
	}
	if gotUser.ID != user.ID {
		t.Fatalf("expected user id %q, got %q", user.ID, gotUser.ID)
	}

	if err := store.UpdateSessionCSRFHash(ctx, session.ID, "new-csrf-hash"); err != nil {
		t.Fatalf("update csrf hash: %v", err)
	}
	gotSession, _, err = store.GetSessionByTokenHash(ctx, "token-hash")
	if err != nil {
		t.Fatalf("get updated session: %v", err)
	}
	if gotSession.CSRFTokenHash != "new-csrf-hash" {
		t.Fatalf("expected csrf hash to be updated, got %q", gotSession.CSRFTokenHash)
	}

	if err := store.TouchSession(ctx, session.ID); err != nil {
		t.Fatalf("touch session: %v", err)
	}
	gotSession, _, err = store.GetSessionByTokenHash(ctx, "token-hash")
	if err != nil {
		t.Fatalf("get touched session: %v", err)
	}
	if gotSession.LastSeenAt == nil {
		t.Fatal("expected last_seen_at to be set")
	}

	if err := store.DeleteSession(ctx, session.ID); err != nil {
		t.Fatalf("delete session: %v", err)
	}
	if _, _, err := store.GetSessionByTokenHash(ctx, "token-hash"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("expected ErrNotFound after delete, got %v", err)
	}
}

func sameStringSlice(got, want []string) bool {
	if len(got) != len(want) {
		return false
	}
	for i := range got {
		if got[i] != want[i] {
			return false
		}
	}
	return true
}

func TestAppendCSRFHashKeepsRecentUniqueHashes(t *testing.T) {
	got := appendCSRFHash("one,two,three", "two", 3)
	if got != "one,three,two" {
		t.Fatalf("dedup append = %q", got)
	}

	got = appendCSRFHash("one,two,three", "four", 3)
	if got != "two,three,four" {
		t.Fatalf("trim append = %q", got)
	}
}

func TestDeleteSessionsForUser(t *testing.T) {
	ctx := context.Background()
	store, _ := newTestStore(t)

	user, err := store.CreateUser(ctx, "Admin", "hash", RoleAdmin)
	if err != nil {
		t.Fatalf("create user: %v", err)
	}
	other, err := store.CreateUser(ctx, "Other", "hash", RoleUser)
	if err != nil {
		t.Fatalf("create other user: %v", err)
	}

	if _, err := store.CreateSession(ctx, user.ID, user.PasswordHash, "token-1", "csrf-1", time.Now().Add(time.Hour)); err != nil {
		t.Fatalf("create first session: %v", err)
	}
	if _, err := store.CreateSession(ctx, user.ID, user.PasswordHash, "token-2", "csrf-2", time.Now().Add(time.Hour)); err != nil {
		t.Fatalf("create second session: %v", err)
	}
	if _, err := store.CreateSession(ctx, other.ID, other.PasswordHash, "token-3", "csrf-3", time.Now().Add(time.Hour)); err != nil {
		t.Fatalf("create other session: %v", err)
	}

	if err := store.DeleteSessionsForUser(ctx, user.ID); err != nil {
		t.Fatalf("delete sessions for user: %v", err)
	}
	for _, tokenHash := range []string{"token-1", "token-2"} {
		if _, _, err := store.GetSessionByTokenHash(ctx, tokenHash); !errors.Is(err, ErrNotFound) {
			t.Fatalf("expected %s to be revoked, got %v", tokenHash, err)
		}
	}
	if _, _, err := store.GetSessionByTokenHash(ctx, "token-3"); err != nil {
		t.Fatalf("expected other user's session to remain valid: %v", err)
	}
}
