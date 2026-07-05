package credit

import (
	"context"
	"database/sql"
	"errors"
	"strconv"
	"testing"
	"time"

	"github.com/JillVernus/cc-bridge/internal/webauth"
)

func TestServiceGrantRequiresAdminRemarkAndNormalUser(t *testing.T) {
	svc := newCreditServiceForTest(t)
	ctx := context.Background()

	_, _, err := svc.GrantCredit(ctx, GrantCreditCommand{
		ActorUserID:  "admin-1",
		TargetUserID: "user-1",
		TargetRole:   webauth.RoleUser,
		TargetStatus: webauth.UserStatusActive,
		Amount:       10,
		Remark:       " ",
	})
	if !errors.Is(err, ErrRemarkRequired) {
		t.Fatalf("error = %v, want ErrRemarkRequired", err)
	}
}

func TestServiceGrantRequiresAdminActor(t *testing.T) {
	svc := newCreditServiceForTest(t)
	ctx := context.Background()

	_, _, err := svc.GrantCredit(ctx, GrantCreditCommand{
		ActorUserID:  "user-1",
		TargetUserID: "user-1",
		TargetRole:   webauth.RoleUser,
		TargetStatus: webauth.UserStatusActive,
		Amount:       10,
		Remark:       "seed",
	})
	if !errors.Is(err, ErrAdminRequired) {
		t.Fatalf("error = %v, want ErrAdminRequired", err)
	}
}

func TestServiceGrantRequiresActiveNormalTarget(t *testing.T) {
	svc := newCreditServiceForTest(t)
	ctx := context.Background()
	seedCreditTestUser(t, svc.store.db, "disabled-1", "disabled-user", webauth.RoleUser)
	if _, err := svc.store.db.Exec(`UPDATE users SET status = ? WHERE id = ?`, webauth.UserStatusDisabled, "disabled-1"); err != nil {
		t.Fatalf("disable test user: %v", err)
	}

	tests := []struct {
		name         string
		targetUserID string
		targetRole   string
		targetStatus string
	}{
		{name: "admin target", targetUserID: "admin-1", targetRole: webauth.RoleAdmin, targetStatus: webauth.UserStatusActive},
		{name: "disabled target", targetUserID: "disabled-1", targetRole: webauth.RoleUser, targetStatus: webauth.UserStatusDisabled},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, _, err := svc.GrantCredit(ctx, GrantCreditCommand{
				ActorUserID:  "admin-1",
				TargetUserID: tt.targetUserID,
				TargetRole:   tt.targetRole,
				TargetStatus: tt.targetStatus,
				Amount:       10,
				Remark:       "seed",
			})
			if !errors.Is(err, ErrInvalidCreditTarget) {
				t.Fatalf("error = %v, want ErrInvalidCreditTarget", err)
			}
		})
	}
}

func TestServiceGrantRejectsForgedTargetMetadata(t *testing.T) {
	svc := newCreditServiceForTest(t)
	ctx := context.Background()
	seedCreditTestUser(t, svc.store.db, "disabled-1", "disabled-user", webauth.RoleUser)
	if _, err := svc.store.db.Exec(`UPDATE users SET status = ? WHERE id = ?`, webauth.UserStatusDisabled, "disabled-1"); err != nil {
		t.Fatalf("disable test user: %v", err)
	}

	tests := []struct {
		name         string
		targetUserID string
	}{
		{name: "admin target forged as normal", targetUserID: "admin-1"},
		{name: "disabled target forged as active", targetUserID: "disabled-1"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, _, err := svc.GrantCredit(ctx, GrantCreditCommand{
				ActorUserID:  "admin-1",
				TargetUserID: tt.targetUserID,
				TargetRole:   webauth.RoleUser,
				TargetStatus: webauth.UserStatusActive,
				Amount:       10,
				Remark:       "seed",
			})
			if !errors.Is(err, ErrInvalidCreditTarget) {
				t.Fatalf("error = %v, want ErrInvalidCreditTarget", err)
			}
		})
	}
}

func TestServiceGrantRequiresPositiveAmount(t *testing.T) {
	svc := newCreditServiceForTest(t)
	ctx := context.Background()

	_, _, err := svc.GrantCredit(ctx, GrantCreditCommand{
		ActorUserID:  "admin-1",
		TargetUserID: "user-1",
		TargetRole:   webauth.RoleUser,
		TargetStatus: webauth.UserStatusActive,
		Amount:       0,
		Remark:       "seed",
	})
	if !errors.Is(err, ErrInvalidAmount) {
		t.Fatalf("error = %v, want ErrInvalidAmount", err)
	}
}

func TestServiceGrantTrimsRemarkBeforeStoring(t *testing.T) {
	svc := newCreditServiceForTest(t)
	ctx := context.Background()

	tx, _, err := svc.GrantCredit(ctx, GrantCreditCommand{
		ActorUserID:  "admin-1",
		TargetUserID: "user-1",
		TargetRole:   webauth.RoleUser,
		TargetStatus: webauth.UserStatusActive,
		Amount:       10,
		Remark:       "  monthly seed  ",
	})
	if err != nil {
		t.Fatalf("GrantCredit() error = %v", err)
	}
	if tx.Remark != "monthly seed" {
		t.Fatalf("remark = %q, want trimmed remark", tx.Remark)
	}
}

func TestServiceCheckBalanceBypassesAdminAndRejectsZeroUser(t *testing.T) {
	svc := newCreditServiceForTest(t)
	ctx := context.Background()

	if err := svc.CheckUserCanSpend(ctx, "admin-1", webauth.RoleAdmin); err != nil {
		t.Fatalf("admin CheckUserCanSpend() error = %v", err)
	}
	if err := svc.CheckUserCanSpend(ctx, "user-1", webauth.RoleUser); !errors.Is(err, ErrInsufficientCredit) {
		t.Fatalf("user error = %v, want ErrInsufficientCredit", err)
	}
}

func TestServiceCheckBalanceAllowsPositiveNormalUser(t *testing.T) {
	svc := newCreditServiceForTest(t)
	ctx := context.Background()
	mustGrantCredit(t, svc.store, GrantInput{UserID: "user-1", ActorUserID: "admin-1", Amount: 0.01, Remark: "seed"})

	if err := svc.CheckUserCanSpend(ctx, "user-1", webauth.RoleUser); err != nil {
		t.Fatalf("CheckUserCanSpend() error = %v", err)
	}
}

func TestServiceListTransactionsAppliesDefaultsAndScope(t *testing.T) {
	svc := newCreditServiceForTest(t)
	ctx := context.Background()

	rows, total, err := svc.ListTransactions(ctx, TransactionFilter{UserID: "user-1"})
	if err != nil {
		t.Fatalf("ListTransactions() error = %v", err)
	}
	if rows == nil || total < 0 {
		t.Fatalf("unexpected list response rows=%#v total=%d", rows, total)
	}
}

func TestServiceListTransactionsCapsLimitAndNormalizesOffset(t *testing.T) {
	svc := newCreditServiceForTest(t)
	ctx := context.Background()
	for i := 0; i < 501; i++ {
		mustGrantCredit(t, svc.store, GrantInput{UserID: "user-1", ActorUserID: "admin-1", Amount: 1, Remark: "seed"})
	}

	rows, total, err := svc.ListTransactions(ctx, TransactionFilter{Limit: 600, Offset: -20})
	if err != nil {
		t.Fatalf("ListTransactions() error = %v", err)
	}
	if total != 501 || len(rows) != 500 {
		t.Fatalf("got total=%d len=%d, want total=501 len=500", total, len(rows))
	}

	defaultRows, _, err := svc.ListTransactions(ctx, TransactionFilter{})
	if err != nil {
		t.Fatalf("default ListTransactions() error = %v", err)
	}
	if len(defaultRows) != 50 {
		t.Fatalf("default len = %d, want 50", len(defaultRows))
	}
}

func TestServiceGetSummaryReturnsAccountAndRecentTransactions(t *testing.T) {
	svc := newCreditServiceForTest(t)
	ctx := context.Background()

	summary, err := svc.GetSummary(ctx, "user-1", webauth.RoleUser)
	if err != nil {
		t.Fatalf("GetSummary() error = %v", err)
	}
	if summary.Account.UserID != "user-1" || summary.Account.Unlimited {
		t.Fatalf("unexpected summary account: %+v", summary.Account)
	}
}

func TestServiceGetSummaryReturnsUnlimitedAdminAccount(t *testing.T) {
	svc := newCreditServiceForTest(t)
	ctx := context.Background()
	mustGrantCredit(t, svc.store, GrantInput{UserID: "user-1", ActorUserID: "admin-1", Amount: 10, Remark: "seed"})

	summary, err := svc.GetSummary(ctx, "admin-1", webauth.RoleAdmin)
	if err != nil {
		t.Fatalf("GetSummary() error = %v", err)
	}
	if summary.Account.UserID != "admin-1" || !summary.Account.Unlimited || len(summary.Transactions) != 0 || summary.Total != 0 || summary.HasMore {
		t.Fatalf("unexpected admin summary: %+v", summary)
	}
}

func TestServiceGetSummarySetsHasMoreForRecentTransactions(t *testing.T) {
	svc := newCreditServiceForTest(t)
	ctx := context.Background()
	for i := 0; i < 51; i++ {
		mustGrantCredit(t, svc.store, GrantInput{UserID: "user-1", ActorUserID: "admin-1", Amount: 1, Remark: "seed"})
	}

	summary, err := svc.GetSummary(ctx, "user-1", webauth.RoleUser)
	if err != nil {
		t.Fatalf("GetSummary() error = %v", err)
	}
	if len(summary.Transactions) != 50 || summary.Total != 51 || !summary.HasMore {
		t.Fatalf("unexpected summary pagination: len=%d total=%d hasMore=%v", len(summary.Transactions), summary.Total, summary.HasMore)
	}
}

func TestServiceResolveUserRequiresResolver(t *testing.T) {
	svc := NewService(newCreditStoreForTest(t), nil)

	_, err := svc.ResolveUser(context.Background(), "user-1")
	if !errors.Is(err, ErrUserResolverRequired) {
		t.Fatalf("error = %v, want ErrUserResolverRequired", err)
	}
}

func TestServiceDebitRequestLogUsesRequestLogPriceAndIsIdempotent(t *testing.T) {
	svc := newCreditServiceForTest(t)
	ctx := context.Background()
	mustGrantCredit(t, svc.store, GrantInput{UserID: "user-1", ActorUserID: "admin-1", Amount: 10, Remark: "seed"})
	seedCreditServiceAPIKey(t, svc.store, 101, "user-1")
	seedRequestLogWithAPIKeyForCreditService(t, svc.store, "req-normal", 1.25, ptrInt64(101))

	if err := svc.DebitRequestLog(ctx, "req-normal"); err != nil {
		t.Fatalf("first DebitRequestLog() error = %v", err)
	}
	if err := svc.DebitRequestLog(ctx, "req-normal"); err != nil {
		t.Fatalf("second DebitRequestLog() error = %v", err)
	}

	rows, total, err := svc.ListTransactions(ctx, TransactionFilter{UserID: "user-1", Type: TransactionTypeDebit})
	if err != nil {
		t.Fatalf("ListTransactions() error = %v", err)
	}
	if total != 1 || len(rows) != 1 {
		t.Fatalf("got total=%d len=%d rows=%+v, want one idempotent debit", total, len(rows), rows)
	}
	if rows[0].Amount != 1.25 || rows[0].SourceRequestLogID != "req-normal" {
		t.Fatalf("debit did not copy request log price/source: %+v", rows[0])
	}

	account, err := svc.GetAccount(ctx, "user-1", webauth.RoleUser)
	if err != nil {
		t.Fatalf("GetAccount() error = %v", err)
	}
	if account.Balance != 8.75 {
		t.Fatalf("balance = %v, want 8.75", account.Balance)
	}
}

func TestServiceDebitRequestLogIgnoresMissingZeroNoAPIKeyAndAdminLogs(t *testing.T) {
	svc := newCreditServiceForTest(t)
	ctx := context.Background()
	seedCreditServiceAPIKey(t, svc.store, 101, "user-1")
	seedCreditServiceAPIKey(t, svc.store, 202, "admin-1")
	seedRequestLogWithAPIKeyForCreditService(t, svc.store, "req-zero", 0, ptrInt64(101))
	seedRequestLogWithAPIKeyForCreditService(t, svc.store, "req-no-key", 1.25, nil)
	seedRequestLogWithAPIKeyForCreditService(t, svc.store, "req-master", 1.25, ptrInt64(0))
	seedRequestLogWithAPIKeyForCreditService(t, svc.store, "req-admin", 1.25, ptrInt64(202))

	for _, id := range []string{"missing-log", "req-zero", "req-no-key", "req-master", "req-admin"} {
		if err := svc.DebitRequestLog(ctx, id); err != nil {
			t.Fatalf("DebitRequestLog(%q) error = %v", id, err)
		}
	}

	rows, total, err := svc.ListTransactions(ctx, TransactionFilter{Type: TransactionTypeDebit})
	if err != nil {
		t.Fatalf("ListTransactions() error = %v", err)
	}
	if total != 0 || len(rows) != 0 {
		t.Fatalf("ignored request logs created debits: total=%d rows=%+v", total, rows)
	}
}

func TestServiceDebitRequestLogIgnoresNullPrice(t *testing.T) {
	svc := newCreditServiceForTest(t)
	ctx := context.Background()
	seedCreditServiceAPIKey(t, svc.store, 101, "user-1")
	seedRequestLogWithNullablePriceForCreditService(t, svc.store, "req-null-price", nil, ptrInt64(101))

	if err := svc.DebitRequestLog(ctx, "req-null-price"); err != nil {
		t.Fatalf("DebitRequestLog() error = %v", err)
	}

	rows, total, err := svc.ListTransactions(ctx, TransactionFilter{Type: TransactionTypeDebit})
	if err != nil {
		t.Fatalf("ListTransactions() error = %v", err)
	}
	if total != 0 || len(rows) != 0 {
		t.Fatalf("null price request log created debits: total=%d rows=%+v", total, rows)
	}
}

func newCreditServiceForTest(t *testing.T) *Service {
	t.Helper()

	store := newCreditStoreForTest(t)
	return NewService(store, func(ctx context.Context, userID string) (*webauth.User, error) {
		user := &webauth.User{}
		err := store.db.QueryRowContext(ctx, `
			SELECT id, username, username_normalized, password_hash, role, status, created_at, updated_at
			FROM users
			WHERE id = ?`,
			userID,
		).Scan(
			&user.ID,
			&user.Username,
			&user.UsernameNormalized,
			&user.PasswordHash,
			&user.Role,
			&user.Status,
			&user.CreatedAt,
			&user.UpdatedAt,
		)
		if err == sql.ErrNoRows {
			return nil, webauth.ErrNotFound
		}
		if err != nil {
			return nil, err
		}
		return user, nil
	})
}

func seedCreditServiceAPIKey(t *testing.T, store *Store, id int64, ownerUserID string) {
	t.Helper()

	now := time.Now().UTC()
	_, err := store.db.Exec(`
		INSERT INTO api_keys (
			id, name, key_hash, key_prefix, status, is_admin, rate_limit_rpm, owner_user_id, created_at, updated_at
		) VALUES (?, ?, ?, ?, 'active', 0, 0, ?, ?, ?)`,
		id, "credit-key", "credit-key-hash-"+strconv.FormatInt(id, 10), "sk-test", ownerUserID, now, now,
	)
	if err != nil {
		t.Fatalf("seed api key %d: %v", id, err)
	}
}

func seedRequestLogWithAPIKeyForCreditService(t *testing.T, store *Store, id string, price float64, apiKeyID *int64) {
	t.Helper()

	seedRequestLogWithNullablePriceForCreditService(t, store, id, &price, apiKeyID)
}

func seedRequestLogWithNullablePriceForCreditService(t *testing.T, store *Store, id string, price *float64, apiKeyID *int64) {
	t.Helper()

	var apiKeyIDValue interface{}
	if apiKeyID != nil {
		apiKeyIDValue = *apiKeyID
	}
	var priceValue interface{}
	if price != nil {
		priceValue = *price
	}

	_, err := store.db.Exec(`
		INSERT INTO request_logs (
			id, status, initial_time, complete_time, provider, provider_name, model, price, stream, endpoint, api_key_id
		) VALUES (?, 'completed', ?, ?, 'openai', 'Codex', 'gpt-5', ?, 0, '/v1/responses', ?)`,
		id, time.Now().UTC(), time.Now().UTC(), priceValue, apiKeyIDValue,
	)
	if err != nil {
		t.Fatalf("seed request log %s: %v", id, err)
	}
}

func ptrInt64(v int64) *int64 {
	return &v
}
