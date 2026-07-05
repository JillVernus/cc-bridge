package credit

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/JillVernus/cc-bridge/internal/database"
)

func TestStoreGetAccountCreatesAccountLazily(t *testing.T) {
	store := newCreditStoreForTest(t)
	ctx := context.Background()

	account, err := store.GetAccount(ctx, "user-1")
	if err != nil {
		t.Fatalf("GetAccount() error = %v", err)
	}

	if account.UserID != "user-1" || account.Balance != 0 || account.Unlimited {
		t.Fatalf("unexpected account: %+v", account)
	}
	if account.CreatedAt.IsZero() || account.UpdatedAt.IsZero() {
		t.Fatalf("account timestamps were not populated: %+v", account)
	}
}

func TestStoreGrantCreditUpdatesBalanceAndWritesTransaction(t *testing.T) {
	store := newCreditStoreForTest(t)
	ctx := context.Background()

	tx, account, err := store.Grant(ctx, GrantInput{
		UserID:      "user-1",
		ActorUserID: "admin-1",
		Amount:      25,
		Remark:      "monthly credit",
	})

	if err != nil {
		t.Fatalf("Grant() error = %v", err)
	}
	if account.Balance != 25 {
		t.Fatalf("balance = %v, want 25", account.Balance)
	}
	if tx.Type != TransactionTypeGrant || tx.Remark != "monthly credit" {
		t.Fatalf("unexpected grant transaction: %+v", tx)
	}
	if tx.BalanceBefore != 0 || tx.BalanceAfter != 25 {
		t.Fatalf("unexpected grant balance fields: %+v", tx)
	}
}

func TestStoreGrantRequiresPositiveAmountAndRemark(t *testing.T) {
	store := newCreditStoreForTest(t)
	ctx := context.Background()

	if _, _, err := store.Grant(ctx, GrantInput{UserID: "user-1", ActorUserID: "admin-1", Amount: 0, Remark: "seed"}); err != ErrInvalidAmount {
		t.Fatalf("Grant() amount error = %v, want %v", err, ErrInvalidAmount)
	}
	if _, _, err := store.Grant(ctx, GrantInput{UserID: "user-1", ActorUserID: "admin-1", Amount: 1}); err != ErrRemarkRequired {
		t.Fatalf("Grant() remark error = %v, want %v", err, ErrRemarkRequired)
	}
}

func TestStoreDebitRequestLogIsIdempotent(t *testing.T) {
	store := newCreditStoreForTest(t)
	ctx := context.Background()
	mustGrantCredit(t, store, GrantInput{UserID: "user-1", ActorUserID: "admin-1", Amount: 10, Remark: "seed"})

	first, account, err := store.Debit(ctx, DebitInput{UserID: "user-1", Amount: 1.25, SourceRequestLogID: "req-1"})
	if err != nil {
		t.Fatalf("first Debit() error = %v", err)
	}
	second, account2, err := store.Debit(ctx, DebitInput{UserID: "user-1", Amount: 1.25, SourceRequestLogID: "req-1"})
	if err != nil {
		t.Fatalf("second Debit() error = %v", err)
	}

	if first.ID != second.ID {
		t.Fatalf("duplicate debit created: first=%s second=%s", first.ID, second.ID)
	}
	if account.Balance != 8.75 || account2.Balance != 8.75 {
		t.Fatalf("balance should be debited once, got %v then %v", account.Balance, account2.Balance)
	}
}

func TestStoreDebitRequiresSourceRequestLogID(t *testing.T) {
	store := newCreditStoreForTest(t)
	ctx := context.Background()

	if _, _, err := store.Debit(ctx, DebitInput{UserID: "user-1", Amount: 1.25}); err != ErrSourceRequestLogIDRequired {
		t.Fatalf("Debit() error = %v, want %v", err, ErrSourceRequestLogIDRequired)
	}
}

func TestStoreDebitAllowsNegativeBalance(t *testing.T) {
	store := newCreditStoreForTest(t)
	ctx := context.Background()

	tx, account, err := store.Debit(ctx, DebitInput{UserID: "user-1", Amount: 1.25, SourceRequestLogID: "req-negative"})
	if err != nil {
		t.Fatalf("Debit() error = %v", err)
	}
	if tx.BalanceBefore != 0 || tx.BalanceAfter != -1.25 || account.Balance != -1.25 {
		t.Fatalf("unexpected debit result: tx=%+v account=%+v", tx, account)
	}
}

func TestStoreListTransactionsFiltersByUserAndType(t *testing.T) {
	store := newCreditStoreForTest(t)
	ctx := context.Background()
	seedCreditTestUser(t, store.db, "user-2", "other-user", "user")
	mustGrantCredit(t, store, GrantInput{UserID: "user-1", ActorUserID: "admin-1", Amount: 10, Remark: "seed"})
	mustDebitCredit(t, store, DebitInput{UserID: "user-1", Amount: 1.25, SourceRequestLogID: "req-1"})
	mustGrantCredit(t, store, GrantInput{UserID: "user-2", ActorUserID: "admin-1", Amount: 20, Remark: "other"})

	rows, total, err := store.ListTransactions(ctx, TransactionFilter{UserID: "user-1", Type: TransactionTypeDebit, Limit: 10})
	if err != nil {
		t.Fatalf("ListTransactions() error = %v", err)
	}

	if total != 1 || len(rows) != 1 {
		t.Fatalf("got total=%d len=%d rows=%+v, want one debit", total, len(rows), rows)
	}
	if rows[0].UserID != "user-1" || rows[0].Type != TransactionTypeDebit {
		t.Fatalf("unexpected filtered row: %+v", rows[0])
	}
}

func TestStoreListTransactionsIncludesUserAndRequestMetadata(t *testing.T) {
	store := newCreditStoreForTest(t)
	ctx := context.Background()
	seedRequestLogForCreditTest(t, store.db, "req-1", 1.25, "gpt-5", "/v1/responses", "Codex")
	mustGrantCredit(t, store, GrantInput{UserID: "user-1", ActorUserID: "admin-1", Amount: 10, Remark: "seed"})
	mustDebitCredit(t, store, DebitInput{UserID: "user-1", Amount: 1.25, SourceRequestLogID: "req-1"})

	rows, _, err := store.ListTransactions(ctx, TransactionFilter{UserID: "user-1", Limit: 10})
	if err != nil {
		t.Fatalf("ListTransactions() error = %v", err)
	}
	debit := findTransactionByType(t, rows, TransactionTypeDebit)
	if debit.Username != "credit-user" || debit.Model != "gpt-5" || debit.Endpoint != "/v1/responses" || debit.ProviderName != "Codex" || debit.RequestTime.IsZero() {
		t.Fatalf("debit metadata not populated: %+v", debit)
	}
	grant := findTransactionByType(t, rows, TransactionTypeGrant)
	if grant.ActorUsername != "credit-admin" {
		t.Fatalf("grant actor username = %q, want credit-admin", grant.ActorUsername)
	}
}

func TestStoreListTransactionsKeepsDebitWhenRequestLogIsMissing(t *testing.T) {
	store := newCreditStoreForTest(t)
	ctx := context.Background()
	mustGrantCredit(t, store, GrantInput{UserID: "user-1", ActorUserID: "admin-1", Amount: 10, Remark: "seed"})
	mustDebitCredit(t, store, DebitInput{UserID: "user-1", Amount: 1.25, SourceRequestLogID: "req-cleaned-up"})

	rows, total, err := store.ListTransactions(ctx, TransactionFilter{UserID: "user-1", Type: TransactionTypeDebit, Limit: 10})
	if err != nil {
		t.Fatalf("ListTransactions() error = %v", err)
	}

	if total != 1 || len(rows) != 1 {
		t.Fatalf("got total=%d len=%d rows=%+v, want debit row", total, len(rows), rows)
	}
	if rows[0].SourceRequestLogID != "req-cleaned-up" || rows[0].Amount != 1.25 {
		t.Fatalf("debit lost stored fields without request log: %+v", rows[0])
	}
	if rows[0].Model != "" || rows[0].Endpoint != "" || rows[0].ProviderName != "" || !rows[0].RequestTime.IsZero() {
		t.Fatalf("missing request log should leave joined metadata empty: %+v", rows[0])
	}
}

func TestStorePostgresAccountReadUsesRowLock(t *testing.T) {
	store := &Store{dialect: database.DialectPostgreSQL}

	query := store.accountSelectQuery(true)
	converted := store.convert(query)

	if !strings.Contains(query, "FOR UPDATE") {
		t.Fatalf("postgres account read query should lock row: %s", query)
	}
	if strings.Contains(store.accountSelectQuery(false), "FOR UPDATE") {
		t.Fatalf("unlocked account read query should not lock row")
	}
	if !strings.Contains(converted, "$1") || strings.Contains(converted, "?") {
		t.Fatalf("postgres account read query placeholders not converted: %s", converted)
	}
}

func TestStoreDebitInsertIgnoresUniqueConflictForIdempotency(t *testing.T) {
	store := &Store{dialect: database.DialectPostgreSQL}
	query := store.insertDebitTransactionQuery()

	if !strings.Contains(query, "ON CONFLICT DO NOTHING") {
		t.Fatalf("debit insert query should ignore source_request_log_id conflicts: %s", query)
	}
}

func newCreditStoreForTest(t *testing.T) *Store {
	t.Helper()

	db, err := database.New(database.Config{
		Type: database.DialectSQLite,
		URL:  filepath.Join(t.TempDir(), "credit-store-test.db"),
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
	seedCreditTestUser(t, db, "admin-1", "credit-admin", "admin")
	seedCreditTestUser(t, db, "user-1", "credit-user", "user")

	return NewStore(db)
}

func mustGrantCredit(t *testing.T, store *Store, input GrantInput) (*Transaction, *Account) {
	t.Helper()

	tx, account, err := store.Grant(context.Background(), input)
	if err != nil {
		t.Fatalf("Grant(%+v) error = %v", input, err)
	}
	return tx, account
}

func mustDebitCredit(t *testing.T, store *Store, input DebitInput) (*Transaction, *Account) {
	t.Helper()

	tx, account, err := store.Debit(context.Background(), input)
	if err != nil {
		t.Fatalf("Debit(%+v) error = %v", input, err)
	}
	return tx, account
}

func seedCreditTestUser(t *testing.T, db database.DB, id, username, role string) {
	t.Helper()

	_, err := db.Exec(`
		INSERT INTO users (id, username, username_normalized, password_hash, role, status, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, 'active', ?, ?)`,
		id, username, username, "test-password-hash", role, time.Now().UTC(), time.Now().UTC(),
	)
	if err != nil {
		t.Fatalf("seed user %s: %v", id, err)
	}
}

func seedRequestLogForCreditTest(t *testing.T, db database.DB, id string, price float64, model, endpoint, providerName string) {
	t.Helper()

	_, err := db.Exec(`
		INSERT INTO request_logs (
			id, status, initial_time, complete_time, provider, provider_name, model, price, stream, endpoint
		) VALUES (?, 'completed', ?, ?, 'openai', ?, ?, ?, 0, ?)`,
		id, time.Now().UTC(), time.Now().UTC(), providerName, model, price, endpoint,
	)
	if err != nil {
		t.Fatalf("seed request log %s: %v", id, err)
	}
}

func findTransactionByType(t *testing.T, rows []Transaction, typ string) Transaction {
	t.Helper()

	for _, row := range rows {
		if row.Type == typ {
			return row
		}
	}
	t.Fatalf("transaction type %s not found in %+v", typ, rows)
	return Transaction{}
}
