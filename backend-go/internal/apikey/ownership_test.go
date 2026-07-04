package apikey

import (
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"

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
