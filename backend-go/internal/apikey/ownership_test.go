package apikey

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/JillVernus/cc-bridge/internal/database"
	_ "modernc.org/sqlite"
)

func newOwnershipTestManager(t *testing.T) *Manager {
	t.Helper()

	dsn := fmt.Sprintf("file:%s?mode=memory&cache=shared", t.Name())
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	db.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = db.Close() })

	manager, err := NewManager(db)
	if err != nil {
		t.Fatalf("new api key manager: %v", err)
	}
	return manager
}

func TestAPIKeyOwnershipCreateStoresOwnerUserID(t *testing.T) {
	manager := newOwnershipTestManager(t)

	created, err := manager.Create(&CreateAPIKeyRequest{Name: "owned", OwnerUserID: "user-1"})
	if err != nil {
		t.Fatalf("create key: %v", err)
	}

	got, err := manager.GetByID(created.ID)
	if err != nil {
		t.Fatalf("get key: %v", err)
	}
	if got.OwnerUserID != "user-1" {
		t.Fatalf("expected owner user id to be stored, got %q", got.OwnerUserID)
	}
}

func TestAPIKeyOwnershipListCanFilterByOwner(t *testing.T) {
	manager := newOwnershipTestManager(t)
	if _, err := manager.Create(&CreateAPIKeyRequest{Name: "one", OwnerUserID: "user-1"}); err != nil {
		t.Fatalf("create user-1 key: %v", err)
	}
	if _, err := manager.Create(&CreateAPIKeyRequest{Name: "two", OwnerUserID: "user-2"}); err != nil {
		t.Fatalf("create user-2 key: %v", err)
	}

	result, err := manager.List(&APIKeyFilter{OwnerUserID: "user-1"})
	if err != nil {
		t.Fatalf("list keys: %v", err)
	}
	if result.Total != 1 || len(result.Keys) != 1 {
		t.Fatalf("expected one key for owner, total=%d len=%d", result.Total, len(result.Keys))
	}
	if result.Keys[0].OwnerUserID != "user-1" {
		t.Fatalf("expected only user-1 keys, got %#v", result.Keys)
	}
}

func TestAPIKeyOwnershipGetByIDForOwnerDeniesOtherOwner(t *testing.T) {
	manager := newOwnershipTestManager(t)
	created, err := manager.Create(&CreateAPIKeyRequest{Name: "owned", OwnerUserID: "user-1"})
	if err != nil {
		t.Fatalf("create key: %v", err)
	}

	got, err := manager.GetByIDForOwner(created.ID, "user-2")
	if err != nil {
		t.Fatalf("get by owner: %v", err)
	}
	if got != nil {
		t.Fatalf("expected other owner to be denied, got %#v", got)
	}
}

func TestAPIKeyOwnershipDeleteSoftRevokesAndKeepsRow(t *testing.T) {
	manager := newOwnershipTestManager(t)
	created, err := manager.Create(&CreateAPIKeyRequest{Name: "owned", OwnerUserID: "user-1"})
	if err != nil {
		t.Fatalf("create key: %v", err)
	}

	if err := manager.Delete(created.ID); err != nil {
		t.Fatalf("delete key: %v", err)
	}

	got, err := manager.GetByID(created.ID)
	if err != nil {
		t.Fatalf("get deleted key: %v", err)
	}
	if got == nil {
		t.Fatal("expected revoked key row to remain")
	}
	if got.Status != StatusRevoked {
		t.Fatalf("expected status revoked, got %q", got.Status)
	}
	if manager.Validate(created.Key) != nil {
		t.Fatal("expected revoked key to fail validation")
	}
}

func TestAPIKeyOwnershipMaxKeysPerUserCountsActiveAndDisabledNotRevoked(t *testing.T) {
	manager := newOwnershipTestManager(t)
	active, err := manager.Create(&CreateAPIKeyRequest{Name: "active", OwnerUserID: "user-1"})
	if err != nil {
		t.Fatalf("create active: %v", err)
	}
	disabled, err := manager.Create(&CreateAPIKeyRequest{Name: "disabled", OwnerUserID: "user-1"})
	if err != nil {
		t.Fatalf("create disabled: %v", err)
	}
	revoked, err := manager.Create(&CreateAPIKeyRequest{Name: "revoked", OwnerUserID: "user-1"})
	if err != nil {
		t.Fatalf("create revoked: %v", err)
	}
	if err := manager.Disable(disabled.ID); err != nil {
		t.Fatalf("disable key: %v", err)
	}
	if err := manager.Revoke(revoked.ID); err != nil {
		t.Fatalf("revoke key: %v", err)
	}

	count, err := manager.CountActiveOrDisabledByOwner("user-1")
	if err != nil {
		t.Fatalf("count keys: %v", err)
	}
	if count != 2 {
		t.Fatalf("expected active+disabled count 2, got %d; active=%d", count, active.ID)
	}
}

func TestAPIKeyOwnershipCreateWithOwnerLimitRejectsConcurrentOverCap(t *testing.T) {
	manager := newOwnershipTestManager(t)

	for i := 0; i < 19; i++ {
		if _, err := manager.CreateWithOwnerLimit(&CreateAPIKeyRequest{
			Name:        fmt.Sprintf("key-%02d", i),
			OwnerUserID: "user-1",
		}, 20); err != nil {
			t.Fatalf("seed key %d: %v", i, err)
		}
	}

	var wg sync.WaitGroup
	errs := make(chan error, 2)
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			_, err := manager.CreateWithOwnerLimit(&CreateAPIKeyRequest{
				Name:        fmt.Sprintf("concurrent-%d", i),
				OwnerUserID: "user-1",
			}, 20)
			errs <- err
		}(i)
	}
	wg.Wait()
	close(errs)

	successes := 0
	limitErrors := 0
	for err := range errs {
		switch {
		case err == nil:
			successes++
		case errors.Is(err, ErrOwnerKeyLimitExceeded):
			limitErrors++
		default:
			t.Fatalf("unexpected create error: %v", err)
		}
	}
	if successes != 1 || limitErrors != 1 {
		t.Fatalf("expected one success and one limit error, got successes=%d limitErrors=%d", successes, limitErrors)
	}

	count, err := manager.CountActiveOrDisabledByOwner("user-1")
	if err != nil {
		t.Fatalf("count keys: %v", err)
	}
	if count != 20 {
		t.Fatalf("expected capped count 20, got %d", count)
	}
}

func TestAPIKeyOwnershipCreateWithOwnerLimitCoordinatesAcrossManagers(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "owner-limit.db")
	db1, err := database.New(database.Config{Type: database.DialectSQLite, URL: dbPath})
	if err != nil {
		t.Fatalf("open db1: %v", err)
	}
	t.Cleanup(func() { _ = db1.Close() })
	if err := database.RunMigrations(db1); err != nil {
		t.Fatalf("run migrations: %v", err)
	}
	manager1, err := NewManagerWithDB(db1)
	if err != nil {
		t.Fatalf("manager1: %v", err)
	}

	db2, err := database.New(database.Config{Type: database.DialectSQLite, URL: dbPath})
	if err != nil {
		t.Fatalf("open db2: %v", err)
	}
	t.Cleanup(func() { _ = db2.Close() })
	manager2, err := NewManagerWithDB(db2)
	if err != nil {
		t.Fatalf("manager2: %v", err)
	}

	for i := 0; i < 19; i++ {
		if _, err := manager1.CreateWithOwnerLimit(&CreateAPIKeyRequest{
			Name:        fmt.Sprintf("key-%02d", i),
			OwnerUserID: "user-1",
		}, 20); err != nil {
			t.Fatalf("seed key %d: %v", i, err)
		}
	}

	start := make(chan struct{})
	errs := make(chan error, 2)
	var wg sync.WaitGroup
	for i, manager := range []*Manager{manager1, manager2} {
		wg.Add(1)
		go func(i int, manager *Manager) {
			defer wg.Done()
			<-start
			_, err := manager.CreateWithOwnerLimit(&CreateAPIKeyRequest{
				Name:        fmt.Sprintf("multi-manager-%d", i),
				OwnerUserID: "user-1",
			}, 20)
			errs <- err
		}(i, manager)
	}
	close(start)
	wg.Wait()
	close(errs)

	successes := 0
	limitErrors := 0
	for err := range errs {
		switch {
		case err == nil:
			successes++
		case errors.Is(err, ErrOwnerKeyLimitExceeded):
			limitErrors++
		default:
			t.Fatalf("unexpected create error: %v", err)
		}
	}
	if successes != 1 || limitErrors != 1 {
		t.Fatalf("expected one success and one limit error, got successes=%d limitErrors=%d", successes, limitErrors)
	}

	count, err := manager1.CountActiveOrDisabledByOwner("user-1")
	if err != nil {
		t.Fatalf("count keys: %v", err)
	}
	if count != 20 {
		t.Fatalf("expected capped count 20, got %d", count)
	}
}

func TestAPIKeyOwnershipTransferIsRejected(t *testing.T) {
	manager := newOwnershipTestManager(t)
	created, err := manager.Create(&CreateAPIKeyRequest{Name: "owned", OwnerUserID: "user-1"})
	if err != nil {
		t.Fatalf("create key: %v", err)
	}

	newOwner := "user-2"
	if _, err := manager.Update(created.ID, &UpdateAPIKeyRequest{OwnerUserID: &newOwner}); err == nil {
		t.Fatal("expected owner transfer to be rejected")
	}
}

func TestAPIKeyOwnershipAdminKeyForNormalOwnerRejected(t *testing.T) {
	manager := newOwnershipTestManager(t)
	manager.SetOwnerStatusResolver(func(ownerUserID string) (bool, string, error) {
		return true, "user", nil
	})

	_, err := manager.Create(&CreateAPIKeyRequest{Name: "admin", OwnerUserID: "user-1", IsAdmin: true})
	if err == nil {
		t.Fatal("expected admin key for normal owner to be rejected")
	}
	if !strings.Contains(err.Error(), "admin") {
		t.Fatalf("expected admin ownership error, got %v", err)
	}
}

func TestAPIKeyOwnershipAdminKeyFailsValidationAfterOwnerDemotion(t *testing.T) {
	manager := newOwnershipTestManager(t)
	ownerRole := "admin"
	manager.SetOwnerStatusResolver(func(ownerUserID string) (bool, string, error) {
		return true, ownerRole, nil
	})

	created, err := manager.Create(&CreateAPIKeyRequest{Name: "admin-key", OwnerUserID: "admin-1", IsAdmin: true})
	if err != nil {
		t.Fatalf("create admin key: %v", err)
	}
	if manager.Validate(created.Key) == nil {
		t.Fatal("expected admin key to validate while owner is admin")
	}

	ownerRole = "user"
	if manager.Validate(created.Key) != nil {
		t.Fatal("expected admin key to fail validation after owner demotion")
	}
}

func TestAPIKeyOwnershipDisabledOwnerValidationRecoversWhenReenabled(t *testing.T) {
	manager := newOwnershipTestManager(t)
	ownerActive := true
	manager.SetOwnerStatusResolver(func(ownerUserID string) (bool, string, error) {
		return ownerActive, "user", nil
	})

	created, err := manager.Create(&CreateAPIKeyRequest{Name: "owned", OwnerUserID: "user-1"})
	if err != nil {
		t.Fatalf("create key: %v", err)
	}
	if manager.Validate(created.Key) == nil {
		t.Fatal("expected active owner key to validate")
	}

	ownerActive = false
	if manager.Validate(created.Key) != nil {
		t.Fatal("expected disabled owner key to fail validation")
	}

	ownerActive = true
	if manager.Validate(created.Key) == nil {
		t.Fatal("expected re-enabled owner key to validate again")
	}
}

func TestAPIKeyOwnershipPolicyResolverAppliesToCachedKeys(t *testing.T) {
	manager := newOwnershipTestManager(t)
	allowedEndpoints := []string{"messages"}
	allowedModels := []string{"gpt-*"}
	manager.SetOwnerPolicyResolver(func(ownerUserID string) ([]string, []string, error) {
		if ownerUserID != "user-1" {
			t.Fatalf("expected owner user-1, got %q", ownerUserID)
		}
		return allowedEndpoints, allowedModels, nil
	})

	created, err := manager.Create(&CreateAPIKeyRequest{Name: "owned", OwnerUserID: "user-1"})
	if err != nil {
		t.Fatalf("create key: %v", err)
	}

	validated := manager.Validate(created.Key)
	if validated == nil {
		t.Fatal("expected key to validate")
	}
	if !validated.CheckEndpointPermission("messages") || validated.CheckEndpointPermission("responses") {
		t.Fatalf("expected owner endpoint policy to apply, got %#v", validated.OwnerAllowedEndpoints)
	}
	if !validated.CheckModelPermission("gpt-5.2") || validated.CheckModelPermission("claude-sonnet-4-5-20250514") {
		t.Fatalf("expected owner model policy to apply, got %#v", validated.OwnerAllowedModels)
	}

	allowedEndpoints = []string{"responses"}
	allowedModels = []string{"claude-*"}

	validated = manager.Validate(created.Key)
	if validated == nil {
		t.Fatal("expected cached key to validate after owner policy change")
	}
	if validated.CheckEndpointPermission("messages") || !validated.CheckEndpointPermission("responses") {
		t.Fatalf("expected updated owner endpoint policy to apply, got %#v", validated.OwnerAllowedEndpoints)
	}
	if validated.CheckModelPermission("gpt-5.2") || !validated.CheckModelPermission("claude-sonnet-4-5-20250514") {
		t.Fatalf("expected updated owner model policy to apply, got %#v", validated.OwnerAllowedModels)
	}
}

func TestAPIKeyOwnershipSettingOwnerResolverRefreshesBackfilledOwners(t *testing.T) {
	manager := newOwnershipTestManager(t)

	created, err := manager.Create(&CreateAPIKeyRequest{Name: "legacy"})
	if err != nil {
		t.Fatalf("create legacy key: %v", err)
	}
	if manager.Validate(created.Key) == nil {
		t.Fatal("expected legacy ownerless key to validate before backfill")
	}

	if _, err := manager.db.Exec(`UPDATE api_keys SET owner_user_id = ? WHERE id = ?`, "owner-1", created.ID); err != nil {
		t.Fatalf("backfill owner: %v", err)
	}
	manager.SetOwnerStatusResolver(func(ownerUserID string) (bool, string, error) {
		if ownerUserID != "owner-1" {
			t.Fatalf("expected refreshed owner id owner-1, got %q", ownerUserID)
		}
		return false, "admin", nil
	})

	if manager.Validate(created.Key) != nil {
		t.Fatal("expected cached key to use backfilled owner and fail disabled-owner validation")
	}
}

func TestListIDsByOwnerUserIDs_PaginatesBeyond1000AndIncludesRevoked(t *testing.T) {
	manager := newOwnershipTestManager(t)

	// Insert 1,050 keys directly so the test runs in milliseconds, including active, disabled, and revoked.
	tx, err := manager.db.Begin()
	if err != nil {
		t.Fatalf("begin tx: %v", err)
	}
	stmt, err := tx.Prepare(`INSERT INTO api_keys (name, key_hash, key_prefix, status, is_admin, rate_limit_rpm, owner_user_id) VALUES (?, ?, ?, ?, 0, 0, ?)`)
	if err != nil {
		t.Fatalf("prepare insert: %v", err)
	}
	for i := 0; i < 1050; i++ {
		status := "active"
		if i%3 == 0 {
			status = "revoked"
		} else if i%5 == 0 {
			status = "disabled"
		}
		if _, err := stmt.Exec(fmt.Sprintf("k-%d", i), fmt.Sprintf("hash-%d", i), "sk-test", status, "target-user"); err != nil {
			t.Fatalf("insert key %d: %v", i, err)
		}
	}
	// Also insert a key for a different user.
	if _, err := stmt.Exec("other", "hash-other", "sk-oth", "active", "other-user"); err != nil {
		t.Fatalf("insert other key: %v", err)
	}
	if err := stmt.Close(); err != nil {
		t.Fatalf("close stmt: %v", err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatalf("commit tx: %v", err)
	}

	ids, err := manager.ListIDsByOwnerUserIDs(context.Background(), []string{"target-user", " target-user "})
	if err != nil {
		t.Fatalf("ListIDsByOwnerUserIDs: %v", err)
	}
	if len(ids) != 1050 {
		t.Fatalf("expected 1050 keys across >1000 pagination including revoked, got %d", len(ids))
	}
	for i := 1; i < len(ids); i++ {
		if ids[i] <= ids[i-1] {
			t.Fatalf("expected strictly ascending IDs, got %d after %d", ids[i], ids[i-1])
		}
	}
}
