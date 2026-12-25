package webauth

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/JillVernus/cc-bridge/internal/config"
	"github.com/JillVernus/cc-bridge/internal/database"
	"golang.org/x/crypto/bcrypt"
)

func newTestService(t *testing.T) (*Service, *Store, database.DB) {
	t.Helper()

	store, db := newTestStore(t)
	return NewService(store), store, db
}

func TestPasswordLoginSuccessAndFailure(t *testing.T) {
	ctx := context.Background()
	service, _, _ := newTestService(t)

	created, err := service.CreateUser(ctx, "Admin", "correct-password", RoleAdmin)
	if err != nil {
		t.Fatalf("create user: %v", err)
	}

	sessionToken, csrfToken, user, err := service.Login(ctx, " admin ", "correct-password")
	if err != nil {
		t.Fatalf("login: %v", err)
	}
	if sessionToken == "" {
		t.Fatal("expected session token")
	}
	if csrfToken == "" {
		t.Fatal("expected csrf token")
	}
	if user.ID != created.ID {
		t.Fatalf("expected user %q, got %q", created.ID, user.ID)
	}

	authUser, session, err := service.AuthenticateSession(ctx, sessionToken)
	if err != nil {
		t.Fatalf("authenticate session: %v", err)
	}
	if authUser.ID != created.ID {
		t.Fatalf("expected authenticated user %q, got %q", created.ID, authUser.ID)
	}

	newCSRFToken, err := service.IssueCSRFToken(ctx, session.ID)
	if err != nil {
		t.Fatalf("issue csrf token: %v", err)
	}
	if newCSRFToken == "" || newCSRFToken == csrfToken {
		t.Fatal("expected a new csrf token")
	}
	if _, session, err = service.AuthenticateSession(ctx, sessionToken); err != nil {
		t.Fatalf("authenticate session after csrf issue: %v", err)
	}
	if !service.ValidateCSRFToken(session, csrfToken) {
		t.Fatal("expected original csrf token to remain valid")
	}
	if !service.ValidateCSRFToken(session, newCSRFToken) {
		t.Fatal("expected newly issued csrf token to be valid")
	}

	if _, _, _, err := service.Login(ctx, "admin", "wrong-password"); !errors.Is(err, ErrInvalidCredentials) {
		t.Fatalf("expected invalid credentials, got %v", err)
	}
}

func TestLoginCreatesSevenDaySession(t *testing.T) {
	ctx := context.Background()
	service, _, _ := newTestService(t)

	if _, err := service.CreateUser(ctx, "Admin", "correct-password", RoleAdmin); err != nil {
		t.Fatalf("create user: %v", err)
	}

	beforeLogin := time.Now().UTC()
	sessionToken, _, _, err := service.Login(ctx, "admin", "correct-password")
	if err != nil {
		t.Fatalf("login: %v", err)
	}
	_, session, err := service.AuthenticateSession(ctx, sessionToken)
	if err != nil {
		t.Fatalf("authenticate session: %v", err)
	}
	afterLogin := time.Now().UTC()

	minExpiresAt := beforeLogin.Add(7 * 24 * time.Hour).Add(-5 * time.Second)
	maxExpiresAt := afterLogin.Add(7 * 24 * time.Hour).Add(5 * time.Second)
	if session.ExpiresAt.Before(minExpiresAt) || session.ExpiresAt.After(maxExpiresAt) {
		t.Fatalf("expected session expiry around 7 days from login, got %s outside [%s, %s]",
			session.ExpiresAt.Format(time.RFC3339Nano),
			minExpiresAt.Format(time.RFC3339Nano),
			maxExpiresAt.Format(time.RFC3339Nano),
		)
	}
}

func TestDummyPasswordHashIsValidBcryptHash(t *testing.T) {
	if err := bcrypt.CompareHashAndPassword(dummyPasswordHash, []byte(dummyPassword)); err != nil {
		t.Fatalf("dummy password hash must be a valid bcrypt hash: %v", err)
	}
}

func TestCreateUserRejectsWeakPassword(t *testing.T) {
	ctx := context.Background()
	service, _, _ := newTestService(t)

	if _, err := service.CreateUser(ctx, "User", "short", RoleUser); !errors.Is(err, ErrPasswordTooWeak) {
		t.Fatalf("expected weak password error, got %v", err)
	}
}

func TestResetPasswordRejectsWeakPassword(t *testing.T) {
	ctx := context.Background()
	service, _, _ := newTestService(t)

	user, err := service.CreateUser(ctx, "User", "strong-password", RoleUser)
	if err != nil {
		t.Fatalf("create user: %v", err)
	}

	if err := service.ResetPassword(ctx, user.ID, "short"); !errors.Is(err, ErrPasswordTooWeak) {
		t.Fatalf("expected weak password error, got %v", err)
	}
}

func TestChangePasswordRejectsWeakPassword(t *testing.T) {
	ctx := context.Background()
	service, _, _ := newTestService(t)

	user, err := service.CreateUser(ctx, "User", "strong-password", RoleUser)
	if err != nil {
		t.Fatalf("create user: %v", err)
	}

	if err := service.ChangePassword(ctx, user.ID, "strong-password", "short"); !errors.Is(err, ErrPasswordTooWeak) {
		t.Fatalf("expected weak password error, got %v", err)
	}
}

func TestDisabledUserCannotLogin(t *testing.T) {
	ctx := context.Background()
	service, store, _ := newTestService(t)

	user, err := service.CreateUser(ctx, "User", "strong-password", RoleUser)
	if err != nil {
		t.Fatalf("create user: %v", err)
	}
	if err := store.SetUserStatus(ctx, user.ID, UserStatusDisabled); err != nil {
		t.Fatalf("disable user: %v", err)
	}

	if _, _, _, err := service.Login(ctx, "user", "strong-password"); !errors.Is(err, ErrInvalidCredentials) {
		t.Fatalf("expected generic invalid credentials error, got %v", err)
	}
}

func TestDisabledExistingSessionIsRejected(t *testing.T) {
	ctx := context.Background()
	service, store, _ := newTestService(t)

	user, err := service.CreateUser(ctx, "User", "strong-password", RoleUser)
	if err != nil {
		t.Fatalf("create user: %v", err)
	}
	sessionToken, _, _, err := service.Login(ctx, "user", "strong-password")
	if err != nil {
		t.Fatalf("login: %v", err)
	}
	if err := store.SetUserStatus(ctx, user.ID, UserStatusDisabled); err != nil {
		t.Fatalf("disable user: %v", err)
	}

	if _, _, err := service.AuthenticateSession(ctx, sessionToken); !errors.Is(err, ErrDisabledUser) {
		t.Fatalf("expected disabled user session rejection, got %v", err)
	}
}

func TestDisabledUserCannotRotateSessionCSRFToken(t *testing.T) {
	ctx := context.Background()
	service, store, _ := newTestService(t)

	user, err := service.CreateUser(ctx, "User", "strong-password", RoleUser)
	if err != nil {
		t.Fatalf("create user: %v", err)
	}
	sessionToken, _, _, err := service.Login(ctx, "user", "strong-password")
	if err != nil {
		t.Fatalf("login: %v", err)
	}
	_, session, err := service.AuthenticateSession(ctx, sessionToken)
	if err != nil {
		t.Fatalf("authenticate session: %v", err)
	}
	if err := store.SetUserStatus(ctx, user.ID, UserStatusDisabled); err != nil {
		t.Fatalf("disable user: %v", err)
	}

	if _, err := service.IssueCSRFToken(ctx, session.ID); !errors.Is(err, ErrDisabledUser) {
		t.Fatalf("expected disabled user csrf rotation rejection, got %v", err)
	}
}

func TestExpiredSessionCannotRotateCSRFToken(t *testing.T) {
	ctx := context.Background()
	service, store, _ := newTestService(t)

	user, err := service.CreateUser(ctx, "User", "strong-password", RoleUser)
	if err != nil {
		t.Fatalf("create user: %v", err)
	}
	session, err := store.CreateSession(ctx, user.ID, user.PasswordHash, "expired-token-hash", "csrf-hash", time.Now().Add(-time.Minute))
	if err != nil {
		t.Fatalf("create expired session: %v", err)
	}

	if _, err := service.IssueCSRFToken(ctx, session.ID); !errors.Is(err, ErrInvalidSession) {
		t.Fatalf("expected expired session csrf rotation rejection, got %v", err)
	}
}

func TestMissingSessionCannotRotateCSRFToken(t *testing.T) {
	ctx := context.Background()
	service, _, _ := newTestService(t)

	if _, err := service.IssueCSRFToken(ctx, "missing-session"); !errors.Is(err, ErrInvalidSession) {
		t.Fatalf("expected missing session csrf rotation rejection, got %v", err)
	}
}

func TestLastAdminCannotBeDisabledOrDemoted(t *testing.T) {
	ctx := context.Background()
	service, store, _ := newTestService(t)

	admin, err := service.CreateUser(ctx, "Admin", "strong-password", RoleAdmin)
	if err != nil {
		t.Fatalf("create admin: %v", err)
	}

	if err := service.DisableUser(ctx, admin.ID, admin.ID); !errors.Is(err, ErrLastActiveAdmin) {
		t.Fatalf("expected last-admin disable error, got %v", err)
	}
	if err := service.SetRole(ctx, admin.ID, admin.ID, RoleUser); !errors.Is(err, ErrLastActiveAdmin) {
		t.Fatalf("expected last-admin demotion error, got %v", err)
	}

	got, err := store.GetUserByID(ctx, admin.ID)
	if err != nil {
		t.Fatalf("get admin: %v", err)
	}
	if got.Role != RoleAdmin || got.Status != UserStatusActive {
		t.Fatalf("expected admin to remain active admin, got role=%q status=%q", got.Role, got.Status)
	}
}

func TestConcurrentAdminDisableKeepsOneActiveAdmin(t *testing.T) {
	ctx := context.Background()
	service, store, _ := newTestService(t)

	adminOne, err := service.CreateUser(ctx, "Admin One", "strong-password-one", RoleAdmin)
	if err != nil {
		t.Fatalf("create first admin: %v", err)
	}
	adminTwo, err := service.CreateUser(ctx, "Admin Two", "strong-password-two", RoleAdmin)
	if err != nil {
		t.Fatalf("create second admin: %v", err)
	}

	start := make(chan struct{})
	errs := make(chan error, 2)
	for _, targetID := range []string{adminOne.ID, adminTwo.ID} {
		go func(targetID string) {
			<-start
			errs <- service.DisableUser(ctx, adminOne.ID, targetID)
		}(targetID)
	}
	close(start)

	firstErr := <-errs
	secondErr := <-errs
	if firstErr != nil && secondErr != nil {
		t.Fatalf("expected one disable to succeed, got %v and %v", firstErr, secondErr)
	}

	count, err := store.CountActiveAdmins(ctx)
	if err != nil {
		t.Fatalf("count active admins: %v", err)
	}
	if count != 1 {
		t.Fatalf("expected concurrent disable to leave 1 active admin, got %d; errors: %v / %v", count, firstErr, secondErr)
	}
}

func TestConcurrentAdminDemotionKeepsOneActiveAdmin(t *testing.T) {
	ctx := context.Background()
	service, store, _ := newTestService(t)

	adminOne, err := service.CreateUser(ctx, "Admin One", "strong-password-one", RoleAdmin)
	if err != nil {
		t.Fatalf("create first admin: %v", err)
	}
	adminTwo, err := service.CreateUser(ctx, "Admin Two", "strong-password-two", RoleAdmin)
	if err != nil {
		t.Fatalf("create second admin: %v", err)
	}

	start := make(chan struct{})
	errs := make(chan error, 2)
	for _, targetID := range []string{adminOne.ID, adminTwo.ID} {
		go func(targetID string) {
			<-start
			errs <- service.SetRole(ctx, adminOne.ID, targetID, RoleUser)
		}(targetID)
	}
	close(start)

	firstErr := <-errs
	secondErr := <-errs
	if firstErr != nil && secondErr != nil {
		t.Fatalf("expected one demotion to succeed, got %v and %v", firstErr, secondErr)
	}

	count, err := store.CountActiveAdmins(ctx)
	if err != nil {
		t.Fatalf("count active admins: %v", err)
	}
	if count != 1 {
		t.Fatalf("expected concurrent demotion to leave 1 active admin, got %d; errors: %v / %v", count, firstErr, secondErr)
	}
}

func TestBootstrapResetCreatesMissingAdmin(t *testing.T) {
	ctx := context.Background()
	service, store, db := newTestService(t)

	cfg := &config.EnvConfig{
		AdminUsername: "portal-admin",
		AdminPassword: "new-password",
		AdminReset:    true,
	}
	if err := service.BootstrapAdmin(ctx, cfg, db); err != nil {
		t.Fatalf("bootstrap admin: %v", err)
	}

	user, err := store.GetUserByUsername(ctx, "portal-admin")
	if err != nil {
		t.Fatalf("get bootstrap admin: %v", err)
	}
	if user.Role != RoleAdmin || user.Status != UserStatusActive {
		t.Fatalf("expected active admin, got role=%q status=%q", user.Role, user.Status)
	}
	if _, _, _, err := service.Login(ctx, "portal-admin", "new-password"); err != nil {
		t.Fatalf("login with bootstrap password: %v", err)
	}
}

func TestBootstrapResetReEnablesDisabledAdmin(t *testing.T) {
	ctx := context.Background()
	service, store, db := newTestService(t)

	admin, err := service.CreateUser(ctx, "Admin", "old-password", RoleAdmin)
	if err != nil {
		t.Fatalf("create admin: %v", err)
	}
	if err := store.SetUserStatus(ctx, admin.ID, UserStatusDisabled); err != nil {
		t.Fatalf("disable admin: %v", err)
	}

	cfg := &config.EnvConfig{
		AdminUsername: "admin",
		AdminPassword: "new-password",
		AdminReset:    true,
	}
	if err := service.BootstrapAdmin(ctx, cfg, db); err != nil {
		t.Fatalf("bootstrap reset: %v", err)
	}

	got, err := store.GetUserByID(ctx, admin.ID)
	if err != nil {
		t.Fatalf("get admin: %v", err)
	}
	if got.Status != UserStatusActive || got.Role != RoleAdmin {
		t.Fatalf("expected active admin, got role=%q status=%q", got.Role, got.Status)
	}
	if _, _, _, err := service.Login(ctx, "admin", "new-password"); err != nil {
		t.Fatalf("login after reset: %v", err)
	}
}

func TestBootstrapResetPromotesExistingNonAdmin(t *testing.T) {
	ctx := context.Background()
	service, store, db := newTestService(t)

	user, err := service.CreateUser(ctx, "Portal", "old-password", RoleUser)
	if err != nil {
		t.Fatalf("create user: %v", err)
	}

	cfg := &config.EnvConfig{
		AdminUsername: "portal",
		AdminPassword: "new-password",
		AdminReset:    true,
	}
	if err := service.BootstrapAdmin(ctx, cfg, db); err != nil {
		t.Fatalf("bootstrap reset: %v", err)
	}

	got, err := store.GetUserByID(ctx, user.ID)
	if err != nil {
		t.Fatalf("get promoted user: %v", err)
	}
	if got.Role != RoleAdmin || got.Status != UserStatusActive {
		t.Fatalf("expected promoted active admin, got role=%q status=%q", got.Role, got.Status)
	}
	if _, _, _, err := service.Login(ctx, "portal", "new-password"); err != nil {
		t.Fatalf("login after promotion: %v", err)
	}
}

func TestBootstrapResetRevokesSessions(t *testing.T) {
	ctx := context.Background()
	service, _, db := newTestService(t)

	if _, err := service.CreateUser(ctx, "Admin", "old-password", RoleAdmin); err != nil {
		t.Fatalf("create admin: %v", err)
	}
	sessionToken, _, _, err := service.Login(ctx, "admin", "old-password")
	if err != nil {
		t.Fatalf("login: %v", err)
	}

	cfg := &config.EnvConfig{
		AdminUsername: "admin",
		AdminPassword: "new-password",
		AdminReset:    true,
	}
	if err := service.BootstrapAdmin(ctx, cfg, db); err != nil {
		t.Fatalf("bootstrap reset: %v", err)
	}

	if _, _, err := service.AuthenticateSession(ctx, sessionToken); !errors.Is(err, ErrInvalidSession) {
		t.Fatalf("expected reset to revoke old session, got %v", err)
	}
	if _, _, _, err := service.Login(ctx, "admin", "new-password"); err != nil {
		t.Fatalf("login with reset password: %v", err)
	}
}

func TestBootstrapRequiresPasswordWhenNoActiveAdminExists(t *testing.T) {
	ctx := context.Background()
	service, _, db := newTestService(t)

	cfg := &config.EnvConfig{
		AdminUsername: "admin",
	}
	err := service.BootstrapAdmin(ctx, cfg, db)
	if !errors.Is(err, ErrBootstrapPassword) {
		t.Fatalf("expected bootstrap password error, got %v", err)
	}
	if !strings.Contains(err.Error(), "CC_BRIDGE_ADMIN_PASSWORD") {
		t.Fatalf("expected clear password error, got %q", err.Error())
	}
}

func TestBootstrapBackfillsAPIKeyOwners(t *testing.T) {
	ctx := context.Background()
	service, _, db := newTestService(t)

	_, err := db.ExecContext(ctx, `
		INSERT INTO api_keys (name, key_hash, key_prefix, status, is_admin, rate_limit_rpm, owner_user_id)
		VALUES (?, ?, ?, ?, ?, ?, ?)`,
		"already-owned", "hash-owned", "owned", "active", true, 0, "existing-owner",
	)
	if err != nil {
		t.Fatalf("insert owned api key: %v", err)
	}
	_, err = db.ExecContext(ctx, `
		INSERT INTO api_keys (name, key_hash, key_prefix, status, is_admin, rate_limit_rpm)
		VALUES (?, ?, ?, ?, ?, ?)`,
		"missing-owner", "hash-missing", "missing", "active", true, 0,
	)
	if err != nil {
		t.Fatalf("insert unowned api key: %v", err)
	}

	cfg := &config.EnvConfig{
		AdminUsername: "admin",
		AdminPassword: "strong-password",
	}
	if err := service.BootstrapAdmin(ctx, cfg, db); err != nil {
		t.Fatalf("bootstrap admin: %v", err)
	}

	admin, err := service.store.GetUserByUsername(ctx, "admin")
	if err != nil {
		t.Fatalf("get admin: %v", err)
	}

	var missingOwner string
	if err := db.QueryRowContext(ctx, `SELECT owner_user_id FROM api_keys WHERE key_hash = ?`, "hash-missing").Scan(&missingOwner); err != nil {
		t.Fatalf("read backfilled owner: %v", err)
	}
	if missingOwner != admin.ID {
		t.Fatalf("expected missing owner to be backfilled to %q, got %q", admin.ID, missingOwner)
	}

	var existingOwner string
	if err := db.QueryRowContext(ctx, `SELECT owner_user_id FROM api_keys WHERE key_hash = ?`, "hash-owned").Scan(&existingOwner); err != nil {
		t.Fatalf("read existing owner: %v", err)
	}
	if existingOwner != "existing-owner" {
		t.Fatalf("expected existing owner to remain unchanged, got %q", existingOwner)
	}
}

func TestSetBillingProfileLifecycleAndValidation(t *testing.T) {
	ctx := context.Background()
	service, store, _ := newTestService(t)

	admin, err := service.CreateUser(ctx, "AdminUser", "strong-password", RoleAdmin)
	if err != nil {
		t.Fatalf("create admin: %v", err)
	}
	user, err := service.CreateUser(ctx, "ClientUser", "strong-password", RoleUser)
	if err != nil {
		t.Fatalf("create user: %v", err)
	}

	// Missing user -> ErrNotFound
	if err := service.SetBillingProfile(ctx, "missing-id", "Co", "Addr", "Attn"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing user error = %v, want ErrNotFound", err)
	}
	// Admin target -> ErrInvalidBillingProfile
	if err := service.SetBillingProfile(ctx, admin.ID, "Co", "Addr", "Attn"); !errors.Is(err, ErrInvalidBillingProfile) {
		t.Fatalf("admin target error = %v, want ErrInvalidBillingProfile", err)
	}
	// NUL byte -> ErrInvalidBillingProfile
	if err := service.SetBillingProfile(ctx, user.ID, "Bad\x00Co", "Addr", "Attn"); !errors.Is(err, ErrInvalidBillingProfile) {
		t.Fatalf("nul byte error = %v, want ErrInvalidBillingProfile", err)
	}

	// Insert with surrounding whitespace.
	if err := service.SetBillingProfile(ctx, user.ID, "  Alpha Ltd  ", "  Room 1\nHK  ", "  Alice  "); err != nil {
		t.Fatalf("SetBillingProfile insert: %v", err)
	}

	// Verify via GetUserByID, GetUserByUsername, ListUsers, and session lookup.
	got, err := store.GetUserByID(ctx, user.ID)
	if err != nil {
		t.Fatalf("GetUserByID: %v", err)
	}
	if got.BillingCompanyName != "Alpha Ltd" || got.BillingAddress != "Room 1\nHK" || got.BillingAttn != "Alice" {
		t.Fatalf("unexpected billing fields via GetUserByID: %+v", got)
	}
	byName, err := store.GetUserByUsername(ctx, "clientuser")
	if err != nil || byName.BillingCompanyName != "Alpha Ltd" {
		t.Fatalf("GetUserByUsername billing mismatch: user=%+v err=%v", byName, err)
	}
	sessionToken, _, _, err := service.Login(ctx, "clientuser", "strong-password")
	if err != nil {
		t.Fatalf("Login: %v", err)
	}
	authedUser, _, err := service.AuthenticateSession(ctx, sessionToken)
	if err != nil || authedUser.BillingCompanyName != "Alpha Ltd" {
		t.Fatalf("AuthenticateSession billing mismatch: user=%+v err=%v", authedUser, err)
	}

	// ON CONFLICT update & clear back to empty strings.
	if err := service.SetBillingProfile(ctx, user.ID, "Beta Ltd", "Suite 2", "Bob"); err != nil {
		t.Fatalf("SetBillingProfile update: %v", err)
	}
	got, err = store.GetUserByID(ctx, user.ID)
	if err != nil || got.BillingCompanyName != "Beta Ltd" || got.BillingAttn != "Bob" {
		t.Fatalf("after update: user=%+v err=%v", got, err)
	}
	if err := service.SetBillingProfile(ctx, user.ID, "", "", ""); err != nil {
		t.Fatalf("SetBillingProfile clear: %v", err)
	}
	got, err = store.GetUserByID(ctx, user.ID)
	if err != nil || got.BillingCompanyName != "" || got.BillingAddress != "" || got.BillingAttn != "" {
		t.Fatalf("after clear: user=%+v err=%v", got, err)
	}
}
