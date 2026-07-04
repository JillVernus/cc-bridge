# User Credit Balance Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Add user-level credit balances, admin credit grants with remarks, request-cost debits, and a user/admin credit history UI.

**Architecture:** Implement a focused `credit` backend package that owns account and ledger persistence. Gate proxy requests with middleware after API-key auth, and record debits from `request_logs.price` through a request-log debit callback so all proxy paths share one hook. Extend existing portal user APIs/UI for admin balances, then add a credit history page for both roles.

**Tech Stack:** Go 1.22, Gin, SQLite/PostgreSQL migrations, existing `database.DB`, Vue 3 `<script setup>`, Vuetify 3, TypeScript, Bun tests.

---

## File Structure

Create:

- `backend-go/internal/database/migrations/026_user_credit_accounts.sql` - credit account and transaction tables.
- `backend-go/internal/credit/types.go` - domain DTOs, errors, constants.
- `backend-go/internal/credit/store.go` - SQL persistence and transaction helpers.
- `backend-go/internal/credit/service.go` - business rules for grants, checks, and debits.
- `backend-go/internal/credit/store_test.go` - account/ledger persistence tests.
- `backend-go/internal/credit/service_test.go` - business-rule tests.
- `backend-go/internal/handlers/credit_handler.go` - portal credit endpoints.
- `backend-go/internal/handlers/credit_handler_test.go` - endpoint authorization and response tests.
- `frontend/src/components/CreditHistory.vue` - balance and transaction history UI.
- `frontend/src/components/CreditHistory.test.ts` - source/component behavior tests.

Modify:

- `backend-go/internal/requestlog/manager.go` - add debit callback registration and invocation.
- `backend-go/internal/requestlog/manager_filter_test.go` or new `backend-go/internal/requestlog/manager_credit_test.go` - callback coverage.
- `backend-go/internal/middleware/auth.go` - add credit gate middleware.
- `backend-go/internal/middleware/auth_test.go` - insufficient-credit middleware coverage.
- `backend-go/internal/handlers/webauth_handler.go` - include credit fields in user DTOs.
- `backend-go/internal/handlers/webauth_handler_test.go` - users list includes balance/unlimited.
- `backend-go/main.go` - wire credit service, routes, middleware, and request-log debit hook.
- `frontend/src/services/api.ts` - credit DTOs and methods; extend `CurrentUser`.
- `frontend/src/components/UserManagement.vue` - balance column and add-credit dialog.
- `frontend/src/App.vue` - add Credit History navigation/view.
- `frontend/src/utils/authNavigation.ts` - allow both roles to access credit history.
- `frontend/src/locales/en.ts` - UI strings.
- `frontend/src/App.navigation.test.ts` - role navigation coverage.
- `frontend/src/components/APIKeyManagement.source.test.ts` or new user-management source test - admin add-credit UI coverage.
- `CHANGELOG.md` - add feature entry.

Decision locked in for planning: extend existing `GET /api/users` with credit fields instead of adding `GET /api/credits/accounts`, because `UserManagement.vue` already loads `api.listUsers()`.

## Task 1: Database Migration

**Files:**
- Create: `backend-go/internal/database/migrations/026_user_credit_accounts.sql`
- Test: `backend-go/internal/database/database_test.go`

- [ ] **Step 1: Write migration existence test**

Add a test that runs migrations against a temp SQLite database and asserts both tables and the unique debit source index exist.

```go
func TestRunMigrationsCreatesUserCreditTables(t *testing.T) {
	db := newTestDB(t)
	if err := RunMigrations(db); err != nil {
		t.Fatalf("RunMigrations() error = %v", err)
	}

	assertTableExists(t, db, "user_credit_accounts")
	assertTableExists(t, db, "user_credit_transactions")
	assertIndexExists(t, db, "idx_user_credit_transactions_user_created")
	assertIndexExists(t, db, "idx_user_credit_transactions_source_request")
}
```

Use the existing database test helpers if present; otherwise add small local helpers in the test file.

- [ ] **Step 2: Run migration test to verify it fails**

Run:

```bash
cd backend-go && go test ./internal/database -run TestRunMigrationsCreatesUserCreditTables -count=1
```

Expected: FAIL because migration `026` does not exist yet.

- [ ] **Step 3: Add migration**

Create `backend-go/internal/database/migrations/026_user_credit_accounts.sql`:

```sql
CREATE TABLE IF NOT EXISTS user_credit_accounts (
    user_id TEXT PRIMARY KEY,
    balance REAL NOT NULL DEFAULT 0,
    created_at DATETIME DEFAULT CURRENT_TIMESTAMP,
    updated_at DATETIME DEFAULT CURRENT_TIMESTAMP,
    FOREIGN KEY (user_id) REFERENCES users(id)
);

CREATE TABLE IF NOT EXISTS user_credit_transactions (
    id TEXT PRIMARY KEY,
    user_id TEXT NOT NULL,
    type TEXT NOT NULL CHECK (type IN ('grant', 'debit')),
    amount REAL NOT NULL,
    balance_before REAL NOT NULL,
    balance_after REAL NOT NULL,
    actor_user_id TEXT,
    source_request_log_id TEXT,
    remark TEXT,
    created_at DATETIME DEFAULT CURRENT_TIMESTAMP,
    FOREIGN KEY (user_id) REFERENCES users(id),
    FOREIGN KEY (actor_user_id) REFERENCES users(id)
);

CREATE INDEX IF NOT EXISTS idx_user_credit_transactions_user_created
    ON user_credit_transactions(user_id, created_at DESC);

CREATE INDEX IF NOT EXISTS idx_user_credit_transactions_actor_created
    ON user_credit_transactions(actor_user_id, created_at DESC);

CREATE UNIQUE INDEX IF NOT EXISTS idx_user_credit_transactions_source_request
    ON user_credit_transactions(source_request_log_id)
    WHERE source_request_log_id IS NOT NULL;
```

PostgreSQL conversion is handled by `database.convertMigrationSQL`.

Do not add a foreign key from `source_request_log_id` to `request_logs`. Credit transactions must outlive request-log cleanup while retaining the original source request ID for audit display.

- [ ] **Step 4: Run migration test to verify it passes**

Run:

```bash
cd backend-go && go test ./internal/database -run TestRunMigrationsCreatesUserCreditTables -count=1
```

Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add backend-go/internal/database/migrations/026_user_credit_accounts.sql backend-go/internal/database/database_test.go
git commit -m "feat(credit): add credit ledger schema"
```

## Task 2: Credit Store

**Files:**
- Create: `backend-go/internal/credit/types.go`
- Create: `backend-go/internal/credit/store.go`
- Create: `backend-go/internal/credit/store_test.go`

- [ ] **Step 1: Write failing store tests**

Cover account creation, grants, debits, idempotent debit, scoped listing, and enriched transaction metadata for history display.

The test fixture should run migrations and seed `users` rows for `admin-1` and `user-1`. It does not need to seed a `request_logs` row for debit store tests because `source_request_log_id` is intentionally not a foreign key.

```go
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
}

func TestStoreDebitRequestLogIsIdempotent(t *testing.T) {
	store := newCreditStoreForTest(t)
	ctx := context.Background()
	_, _, _ = store.Grant(ctx, GrantInput{UserID: "user-1", ActorUserID: "admin-1", Amount: 10, Remark: "seed"})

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

func TestStoreListTransactionsIncludesUserAndRequestMetadata(t *testing.T) {
	store := newCreditStoreForTest(t)
	ctx := context.Background()
	seedRequestLogForCreditTest(t, store.db, "req-1", 1.25, "gpt-5", "/v1/responses", "Codex")
	_, _, _ = store.Grant(ctx, GrantInput{UserID: "user-1", ActorUserID: "admin-1", Amount: 10, Remark: "seed"})
	_, _, _ = store.Debit(ctx, DebitInput{UserID: "user-1", Amount: 1.25, SourceRequestLogID: "req-1"})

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
```

- [ ] **Step 2: Run store tests to verify they fail**

Run:

```bash
cd backend-go && go test ./internal/credit -run Store -count=1
```

Expected: FAIL because the package does not exist.

- [ ] **Step 3: Add credit types**

Create `backend-go/internal/credit/types.go`:

```go
package credit

import (
	"errors"
	"time"
)

const (
	TransactionTypeGrant = "grant"
	TransactionTypeDebit = "debit"
)

var (
	ErrInsufficientCredit = errors.New("insufficient credit")
	ErrInvalidAmount      = errors.New("credit amount must be positive")
	ErrRemarkRequired     = errors.New("credit remark is required")
	ErrDuplicateDebit     = errors.New("credit debit already recorded")
)

type Account struct {
	UserID    string    `json:"userId"`
	Balance   float64   `json:"balance"`
	Unlimited bool      `json:"unlimited,omitempty"`
	CreatedAt time.Time `json:"createdAt"`
	UpdatedAt time.Time `json:"updatedAt"`
}

type Transaction struct {
	ID                 string    `json:"id"`
	UserID             string    `json:"userId"`
	Username           string    `json:"username,omitempty"`
	Type               string    `json:"type"`
	Amount             float64   `json:"amount"`
	BalanceBefore      float64   `json:"balanceBefore"`
	BalanceAfter       float64   `json:"balanceAfter"`
	ActorUserID        string    `json:"actorUserId,omitempty"`
	ActorUsername      string    `json:"actorUsername,omitempty"`
	SourceRequestLogID string    `json:"sourceRequestLogId,omitempty"`
	Remark             string    `json:"remark,omitempty"`
	Model              string    `json:"model,omitempty"`
	Endpoint           string    `json:"endpoint,omitempty"`
	ProviderName       string    `json:"providerName,omitempty"`
	RequestTime        time.Time `json:"requestTime,omitempty"`
	CreatedAt          time.Time `json:"createdAt"`
}

type GrantInput struct {
	UserID      string
	ActorUserID string
	Amount      float64
	Remark      string
}

type DebitInput struct {
	UserID             string
	Amount             float64
	SourceRequestLogID string
}

type TransactionFilter struct {
	UserID string
	Type   string
	Limit  int
	Offset int
}

type Summary struct {
	Account      Account       `json:"account"`
	Transactions []Transaction `json:"transactions"`
	Total        int64         `json:"total"`
	HasMore      bool          `json:"hasMore"`
}
```

- [ ] **Step 4: Add store implementation**

Create `backend-go/internal/credit/store.go`.

Key implementation requirements:

- use `database.DB` so SQLite and PostgreSQL both work
- use `database.ConvertPlaceholders` for PostgreSQL
- wrap grant/debit in `database.TransactionContext`
- create account rows lazily with `INSERT ... ON CONFLICT DO NOTHING` for PostgreSQL and `INSERT OR IGNORE` for SQLite
- for debit duplicate detection, query the existing transaction by `source_request_log_id` and return it without changing balance
- `ListTransactions` must left join `users` for target username, left join `users` again for actor username, and left join `request_logs` for debit display metadata
- `ListTransactions` must populate `Transaction.Username`, `Transaction.ActorUsername`, `Transaction.Model`, `Transaction.Endpoint`, `Transaction.ProviderName`, and `Transaction.RequestTime` when the joined rows exist
- if the linked request log was cleaned up, `ListTransactions` must still return the debit row with stored amount and `SourceRequestLogID`

Minimal structure:

```go
type Store struct {
	db      database.DB
	dialect database.Dialect
}

func NewStore(db database.DB) *Store {
	return &Store{db: db, dialect: db.Dialect()}
}

func (s *Store) convert(query string) string {
	if s.dialect == database.DialectPostgreSQL {
		return database.ConvertPlaceholders(query, s.dialect)
	}
	return query
}
```

Implement:

- `GetAccount(ctx, userID string) (*Account, error)`
- `Grant(ctx context.Context, input GrantInput) (*Transaction, *Account, error)`
- `Debit(ctx context.Context, input DebitInput) (*Transaction, *Account, error)`
- `ListTransactions(ctx context.Context, filter TransactionFilter) ([]Transaction, int64, error)`

- [ ] **Step 5: Run store tests to verify they pass**

Run:

```bash
cd backend-go && go test ./internal/credit -run Store -count=1
```

Expected: PASS.

- [ ] **Step 6: Commit**

```bash
git add backend-go/internal/credit
git commit -m "feat(credit): add credit ledger store"
```

## Task 3: Credit Service

**Files:**
- Modify: `backend-go/internal/credit/service.go`
- Test: `backend-go/internal/credit/service_test.go`

- [ ] **Step 1: Write failing service tests**

Cover validation, user/admin rules, summary reads, and transaction listing defaults.

```go
func TestServiceGrantRequiresAdminRemarkAndNormalUser(t *testing.T) {
	svc := newCreditServiceForTest(t)
	ctx := context.Background()

	_, _, err := svc.GrantCredit(ctx, GrantCreditCommand{
		ActorUserID: "admin-1",
		TargetUserID: "user-1",
		TargetRole: webauth.RoleUser,
		TargetStatus: webauth.UserStatusActive,
		Amount: 10,
		Remark: " ",
	})
	if !errors.Is(err, ErrRemarkRequired) {
		t.Fatalf("error = %v, want ErrRemarkRequired", err)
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
```

- [ ] **Step 2: Run service tests to verify they fail**

Run:

```bash
cd backend-go && go test ./internal/credit -run Service -count=1
```

Expected: FAIL because service code is not implemented.

- [ ] **Step 3: Implement service**

Create `backend-go/internal/credit/service.go` with:

```go
type UserResolver func(ctx context.Context, userID string) (*webauth.User, error)

type Service struct {
	store *Store
	resolveUser UserResolver
}

type GrantCreditCommand struct {
	ActorUserID  string
	TargetUserID string
	TargetRole   string
	TargetStatus string
	Amount       float64
	Remark       string
}
```

Implement:

- `NewService(store *Store, resolver UserResolver) *Service`
- `ResolveUser(ctx context.Context, userID string) (*webauth.User, error)`
- `GetAccount(ctx, userID string, role string) (*Account, error)`
- `GetSummary(ctx, userID string, role string) (*Summary, error)`
- `ListTransactions(ctx context.Context, filter TransactionFilter) ([]Transaction, int64, error)`
- `GrantCredit(ctx, cmd GrantCreditCommand) (*Transaction, *Account, error)`
- `CheckUserCanSpend(ctx, userID, role string) error`
- `DebitRequestLog(ctx, requestLogID string) error`

`ListTransactions` must enforce default `Limit = 50`, max `Limit = 500`, and non-negative `Offset`, then delegate to the store. Role scoping stays in the handler because it has the current portal user role and query params.

`GetSummary` must call `GetAccount`, then call `ListTransactions` with `UserID`, `Limit: 50`, and newest-first store ordering. For admin role, return an unlimited account and an empty transaction list unless a concrete admin-owned history is later needed; admin can use `ListTransactions` for all-user history.

`DebitRequestLog` must:

- query `request_logs.id`, `request_logs.price`, `request_logs.api_key_id`
- ignore missing logs
- ignore price `<= 0`
- ignore `api_key_id IS NULL` or `api_key_id = 0`
- join/read `api_keys.owner_user_id`
- resolve owner user
- bypass admins
- call `store.Debit` with amount from `request_logs.price`
- treat duplicate debit as no-op

`ResolveUser` should call the configured `UserResolver` and return an error if the service has no resolver. This is required because `middleware.CreditBalanceMiddleware` is wired directly with `*credit.Service`.

- [ ] **Step 4: Run service tests to verify they pass**

Run:

```bash
cd backend-go && go test ./internal/credit -run Service -count=1
```

Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add backend-go/internal/credit
git commit -m "feat(credit): add credit service rules"
```

## Task 4: Request-Log Debit Hook

**Files:**
- Modify: `backend-go/internal/requestlog/manager.go`
- Create: `backend-go/internal/requestlog/manager_credit_test.go`

- [ ] **Step 1: Write failing request-log callback tests**

Create `backend-go/internal/requestlog/manager_credit_test.go`:

```go
func TestManagerUpdateInvokesCreditDebitRecorderForPricedLog(t *testing.T) {
	m := newTestManager(t)
	var called []string
	m.SetCreditDebitRecorder(func(requestLogID string) {
		called = append(called, requestLogID)
	})

	record := pendingRequestLogForTest("req-credit")
	if err := m.Add(record); err != nil {
		t.Fatalf("Add() error = %v", err)
	}
	record.Status = StatusCompleted
	record.Price = 1.25
	if err := m.Update(record.ID, record); err != nil {
		t.Fatalf("Update() error = %v", err)
	}

	if len(called) != 1 || called[0] != "req-credit" {
		t.Fatalf("called = %#v, want req-credit once", called)
	}
}
```

Also test that price `0` does not call the recorder.

- [ ] **Step 2: Run callback tests to verify they fail**

Run:

```bash
cd backend-go && go test ./internal/requestlog -run CreditDebitRecorder -count=1
```

Expected: FAIL because `SetCreditDebitRecorder` does not exist.

- [ ] **Step 3: Add recorder callback**

In `backend-go/internal/requestlog/manager.go`:

- add field:

```go
creditDebitRecorder func(requestLogID string)
```

- add method:

```go
func (m *Manager) SetCreditDebitRecorder(recorder func(requestLogID string)) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.creditDebitRecorder = recorder
}
```

- add helper:

```go
func (m *Manager) maybeRecordCreditDebit(id string, record *RequestLog) {
	if record == nil || record.Price <= 0 || record.Status == StatusPending || record.Status == StatusFailover || record.Status == StatusRetryWait {
		return
	}
	m.mu.RLock()
	recorder := m.creditDebitRecorder
	m.mu.RUnlock()
	if recorder != nil {
		recorder(id)
	}
}
```

Call `maybeRecordCreditDebit` after successful `Update`. Do not let callback errors affect request-log updates; the callback signature intentionally returns no error.

Avoid calling the recorder while holding the request-log mutex. If needed, replace the current `defer m.mu.Unlock()` in `Update` with explicit unlock before broadcasting and debit callback.

- [ ] **Step 4: Run callback tests to verify they pass**

Run:

```bash
cd backend-go && go test ./internal/requestlog -run CreditDebitRecorder -count=1
```

Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add backend-go/internal/requestlog/manager.go backend-go/internal/requestlog/manager_credit_test.go
git commit -m "feat(credit): expose request log debit hook"
```

## Task 5: Credit Gate Middleware

**Files:**
- Modify: `backend-go/internal/middleware/auth.go`
- Modify: `backend-go/internal/middleware/auth_test.go`

- [ ] **Step 1: Write failing middleware tests**

Add tests for normal-user insufficient credit and admin bypass.

```go
func TestCreditBalanceMiddlewareRejectsNormalUserAtZero(t *testing.T) {
	r := gin.New()
	r.Use(func(c *gin.Context) {
		c.Set(ContextKeyValidatedKey, &apikey.ValidatedKey{ID: 7, OwnerUserID: "user-1"})
		c.Next()
	})
	r.Use(CreditBalanceMiddleware(fakeCreditChecker{err: credit.ErrInsufficientCredit}))
	r.GET("/v1/messages", func(c *gin.Context) { c.Status(http.StatusOK) })

	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/v1/messages", nil)
	r.ServeHTTP(w, req)

	if w.Code != http.StatusPaymentRequired {
		t.Fatalf("status = %d, want 402", w.Code)
	}
	if !strings.Contains(w.Body.String(), "INSUFFICIENT_CREDIT") {
		t.Fatalf("body = %s", w.Body.String())
	}
}
```

- [ ] **Step 2: Run middleware tests to verify they fail**

Run:

```bash
cd backend-go && go test ./internal/middleware -run CreditBalance -count=1
```

Expected: FAIL because middleware does not exist.

- [ ] **Step 3: Implement middleware**

In `backend-go/internal/middleware/auth.go`, add a narrow interface to avoid tight coupling:

```go
type CreditChecker interface {
	CheckUserCanSpend(ctx context.Context, userID, role string) error
	ResolveUser(ctx context.Context, userID string) (*webauth.User, error)
}
```

If the concrete credit service exposes differently named methods, adapt the interface name/methods in the smallest way.

Implement:

```go
func CreditBalanceMiddleware(checker CreditChecker) gin.HandlerFunc {
	return func(c *gin.Context) {
		if checker == nil {
			c.Next()
			return
		}
		value, exists := c.Get(ContextKeyValidatedKey)
		if !exists || value == nil {
			c.Next()
			return
		}
		vk, ok := value.(*apikey.ValidatedKey)
		if !ok || vk == nil || strings.TrimSpace(vk.OwnerUserID) == "" {
			c.Next()
			return
		}
		user, err := checker.ResolveUser(c.Request.Context(), vk.OwnerUserID)
		if err != nil || user == nil {
			c.JSON(http.StatusUnauthorized, gin.H{"error": "Invalid proxy access key"})
			c.Abort()
			return
		}
		if err := checker.CheckUserCanSpend(c.Request.Context(), user.ID, user.Role); err != nil {
			if errors.Is(err, credit.ErrInsufficientCredit) {
				c.JSON(http.StatusPaymentRequired, gin.H{
					"error": "insufficient credit",
					"code":  "INSUFFICIENT_CREDIT",
				})
				c.Abort()
				return
			}
			c.JSON(http.StatusInternalServerError, gin.H{"error": "credit check failed"})
			c.Abort()
			return
		}
		c.Next()
	}
}
```

If importing `credit` from `middleware` creates an undesired dependency, define a local sentinel comparison helper on the service instead. Prefer the simple import unless it causes a cycle.

- [ ] **Step 4: Run middleware tests to verify they pass**

Run:

```bash
cd backend-go && go test ./internal/middleware -run CreditBalance -count=1
```

Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add backend-go/internal/middleware/auth.go backend-go/internal/middleware/auth_test.go
git commit -m "feat(credit): gate proxy requests by user balance"
```

## Task 6: Credit HTTP Handler and User DTOs

**Files:**
- Create: `backend-go/internal/handlers/credit_handler.go`
- Create: `backend-go/internal/handlers/credit_handler_test.go`
- Modify: `backend-go/internal/handlers/webauth_handler.go`
- Modify: `backend-go/internal/handlers/webauth_handler_test.go`

- [ ] **Step 1: Write failing handler tests**

Cover:

- admin can grant credit with required remark
- normal user cannot grant
- admin cannot grant credit to disabled users
- admin cannot grant credit to admin users
- user lists only own transactions
- admin lists all transactions
- transaction list responses include target username, actor username, and debit request metadata when available
- `GET /api/users` includes `creditBalance` for users and `creditUnlimited` for admins

Example:

```go
func TestCreditHandlerGrantRequiresAdminAndRemark(t *testing.T) {
	fixture := newWebAuthHandlerFixture(t)
	adminCookie, csrf := fixture.loginAdmin(t)

	w := performWebAuthJSONRequest(t, fixture.router, http.MethodPost, "/api/users/"+fixture.userID+"/credits", gin.H{
		"amount": 10,
		"remark": "monthly credit",
	}, adminCookie, csrf)

	if w.Code != http.StatusCreated {
		t.Fatalf("grant status = %d body=%s", w.Code, w.Body.String())
	}
}
```

- [ ] **Step 2: Run handler tests to verify they fail**

Run:

```bash
cd backend-go && go test ./internal/handlers -run 'Credit|UserManagement' -count=1
```

Expected: FAIL because routes/handler/DTO fields do not exist.

- [ ] **Step 3: Extend current user response**

In `backend-go/internal/webauth/types.go`, extend `CurrentUser`:

```go
CreditBalance   *float64 `json:"creditBalance,omitempty"`
CreditUnlimited bool     `json:"creditUnlimited,omitempty"`
```

In `backend-go/internal/handlers/webauth_handler.go`, let `UserHandler` optionally receive a credit service/account reader:

```go
type CreditAccountReader interface {
	GetAccount(ctx context.Context, userID string, role string) (*credit.Account, error)
}
```

Update `ListUsers` response so:

- admin users get `CreditUnlimited: true`
- normal users get `CreditBalance: &account.Balance`

Keep login/me response compact unless the implementation naturally shares the same helper.

- [ ] **Step 4: Add credit handler**

Create `backend-go/internal/handlers/credit_handler.go`:

```go
type CreditHandler struct {
	service *credit.Service
	authService *webauth.Service
}

func NewCreditHandler(service *credit.Service, authService *webauth.Service) *CreditHandler
func (h *CreditHandler) Me(c *gin.Context)
func (h *CreditHandler) ListTransactions(c *gin.Context)
func (h *CreditHandler) GrantUserCredit(c *gin.Context)
```

Grant request:

```go
var req struct {
	Amount float64 `json:"amount"`
	Remark string  `json:"remark"`
}
```

List behavior:

- if current role is user, force `filter.UserID = current.ID`
- if current role is admin, allow `userId` filter
- parse `limit` and `offset`
- default limit and max are enforced by `credit.Service.ListTransactions`
- return enriched transactions from the store/service without dropping `username`, `actorUsername`, `model`, `endpoint`, `providerName`, or `requestTime`

`Me` behavior:

- read current portal user from Gin context
- call `service.GetSummary(ctx, current.ID, current.Role)`
- return `{ "account": ..., "transactions": ..., "total": ..., "hasMore": ... }`

- [ ] **Step 5: Run handler tests to verify they pass**

Run:

```bash
cd backend-go && go test ./internal/handlers -run 'Credit|UserManagement' -count=1
```

Expected: PASS.

- [ ] **Step 6: Commit**

```bash
git add backend-go/internal/handlers/credit_handler.go backend-go/internal/handlers/credit_handler_test.go backend-go/internal/handlers/webauth_handler.go backend-go/internal/handlers/webauth_handler_test.go backend-go/internal/webauth/types.go
git commit -m "feat(credit): add portal credit endpoints"
```

## Task 7: Main Wiring

**Files:**
- Modify: `backend-go/main.go`
- Test: `backend-go/internal/handlers/webauth_handler_test.go` or `backend-go/internal/middleware/auth_test.go`

- [ ] **Step 1: Write failing route/wiring coverage**

Add or extend a router fixture test that asserts:

- `GET /api/credits/me` requires a web session
- `POST /api/users/:id/credits` requires admin web auth and CSRF
- proxy route group uses credit middleware when credit service exists

If full `main.go` route testing is awkward, test a small route-registration helper introduced in this task.

- [ ] **Step 2: Run wiring test to verify it fails**

Run:

```bash
cd backend-go && go test ./internal/handlers ./internal/middleware -run 'Credit|WebAuth' -count=1
```

Expected: FAIL until routes are wired.

- [ ] **Step 3: Wire credit service**

In `backend-go/main.go`:

- import `github.com/JillVernus/cc-bridge/internal/credit`
- after `webAuthService` is initialized, create:

```go
var creditService *credit.Service
if envCfg.EnableWebUI && webAuthService != nil && webAuthDB != nil {
	creditStore := credit.NewStore(webAuthDB)
	creditService = credit.NewService(creditStore, webAuthService.GetUserByID)
}
```

- when creating `UserHandler`, pass the credit service/account reader
- create `CreditHandler`
- under authenticated web group:

```go
webGroup.GET("/credits/me", creditHandler.Me)
webGroup.GET("/credits/transactions", creditHandler.ListTransactions)
```

- under admin group:

```go
apiGroup.POST("/users/:id/credits", creditHandler.GrantUserCredit)
```

- after request log manager exists:

```go
if reqLogManager != nil && creditService != nil {
	reqLogManager.SetCreditDebitRecorder(func(requestLogID string) {
		if err := creditService.DebitRequestLog(context.Background(), requestLogID); err != nil {
			log.Printf("⚠️ credit debit failed for request_log_id=%s: %v", requestLogID, err)
		}
	})
}
```

- apply middleware to `/v1`, `/v1beta`, and `/v1alpha` groups after `ProxyAuthMiddlewareWithAPIKey`:

```go
v1Group.Use(middleware.CreditBalanceMiddleware(creditService))
```

The middleware must be a no-op when `creditService == nil`.

- [ ] **Step 4: Run focused backend tests**

Run:

```bash
cd backend-go && go test ./internal/credit ./internal/requestlog ./internal/middleware ./internal/handlers -run 'Credit|WebAuth|APIKey' -count=1
```

Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add backend-go/main.go backend-go/internal/handlers backend-go/internal/middleware backend-go/internal/requestlog
git commit -m "feat(credit): wire credit enforcement and debit recording"
```

## Task 8: Frontend API Service

**Files:**
- Modify: `frontend/src/services/api.ts`
- Modify: `frontend/src/services/api.auth.test.ts`

- [ ] **Step 1: Write failing API service tests**

Add source-level or unit tests that assert the service exposes:

- `getCreditSummary()`
- `listCreditTransactions(filter?)`
- `grantUserCredit(userId, { amount, remark })`
- `CurrentUser.creditBalance`
- `CurrentUser.creditUnlimited`

- [ ] **Step 2: Run API service tests to verify they fail**

Run:

```bash
cd frontend && bun test api.auth
```

Expected: FAIL until methods/types exist.

- [ ] **Step 3: Add API types and methods**

In `frontend/src/services/api.ts`:

```ts
export interface CreditTransaction {
  id: string
  userId: string
  username?: string
  type: 'grant' | 'debit'
  amount: number
  balanceBefore: number
  balanceAfter: number
  actorUserId?: string
  actorUsername?: string
  sourceRequestLogId?: string
  remark?: string
  model?: string
  endpoint?: string
  providerName?: string
  requestTime?: string
  createdAt: string
}

export interface CreditSummary {
  account: {
    userId: string
    balance?: number
    unlimited?: boolean
  }
  transactions: CreditTransaction[]
}

export interface GrantCreditRequest {
  amount: number
  remark: string
}
```

Extend `CurrentUser`:

```ts
creditBalance?: number
creditUnlimited?: boolean
```

Add methods:

```ts
async getCreditSummary(): Promise<CreditSummary>
async listCreditTransactions(filter?: { userId?: string; type?: 'grant' | 'debit'; limit?: number; offset?: number })
async grantUserCredit(userId: string, req: GrantCreditRequest)
```

- [ ] **Step 4: Run API service tests to verify they pass**

Run:

```bash
cd frontend && bun test api.auth
```

Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add frontend/src/services/api.ts frontend/src/services/api.auth.test.ts
git commit -m "feat(credit): add frontend credit API client"
```

## Task 9: User Management Credit UI

**Files:**
- Modify: `frontend/src/components/UserManagement.vue`
- Create or modify: `frontend/src/components/UserManagement.source.test.ts`
- Modify: `frontend/src/locales/en.ts`

- [ ] **Step 1: Write failing source tests**

Assert `UserManagement.vue` contains:

- balance column
- add-credit action
- amount field
- required remark field
- `api.grantUserCredit`

Example:

```ts
test('user management exposes admin credit grant UI', async () => {
  const source = await readFile(new URL('./UserManagement.vue', import.meta.url), 'utf8')
  expect(source).toContain("key: 'creditBalance'")
  expect(source).toContain('grantUserCredit')
  expect(source).toContain("v-model=\"creditForm.remark\"")
})
```

- [ ] **Step 2: Run test to verify it fails**

Run:

```bash
cd frontend && bun test UserManagement
```

Expected: FAIL until UI exists.

- [ ] **Step 3: Add user table balance and grant dialog**

In `UserManagement.vue`:

- add balance header:

```ts
{ title: t('credits.balance'), key: 'creditBalance', sortable: true }
```

- render:

```vue
<template v-slot:item.creditBalance="{ item }">
  <span v-if="item.creditUnlimited">{{ t('credits.unlimited') }}</span>
  <span v-else>{{ formatCredit(item.creditBalance ?? 0) }}</span>
</template>
```

- add action button with icon `mdi-cash-plus`
- add dialog fields:

```vue
<v-text-field v-model.number="creditForm.amount" type="number" min="0" :label="t('credits.amount')" />
<v-textarea v-model="creditForm.remark" :label="t('credits.remark')" :rules="[requiredRule]" />
```

- submit:

```ts
await api.grantUserCredit(selectedUser.value.id, creditForm.value)
```

Only allow selecting active normal users. Hide or disable action for admins and disabled users.

- [ ] **Step 4: Add locale strings**

In `frontend/src/locales/en.ts`, add:

```ts
credits: {
  title: 'Credit History',
  balance: 'Balance',
  unlimited: 'Unlimited',
  addCredit: 'Add Credit',
  amount: 'Amount',
  remark: 'Remark',
  grantSuccess: 'Credit added',
  loadError: 'Unable to load credit history',
  grantError: 'Unable to add credit'
}
```

Merge into existing locale shape without duplicating top-level keys.

- [ ] **Step 5: Run UI test to verify it passes**

Run:

```bash
cd frontend && bun test UserManagement
```

Expected: PASS.

- [ ] **Step 6: Commit**

```bash
git add frontend/src/components/UserManagement.vue frontend/src/components/UserManagement.source.test.ts frontend/src/locales/en.ts
git commit -m "feat(credit): add admin credit grant UI"
```

## Task 10: Credit History Page and Navigation

**Files:**
- Create: `frontend/src/components/CreditHistory.vue`
- Create: `frontend/src/components/CreditHistory.test.ts`
- Modify: `frontend/src/App.vue`
- Modify: `frontend/src/utils/authNavigation.ts`
- Modify: `frontend/src/App.navigation.test.ts`

- [ ] **Step 1: Write failing navigation/component tests**

Add tests that:

- users can access credit history
- admins can access credit history
- component renders grants and debits
- component calls `api.getCreditSummary` or `api.listCreditTransactions`

- [ ] **Step 2: Run tests to verify they fail**

Run:

```bash
cd frontend && bun test CreditHistory App.navigation
```

Expected: FAIL until component/navigation exists.

- [ ] **Step 3: Add `CreditHistory.vue`**

Build with Vuetify and existing app patterns:

- top summary row with current balance or `Unlimited`
- transaction type filter for admins/users
- user filter for admins if user list is available
- compact `v-data-table`
- debit rows show model, endpoint, provider, request ID
- grant rows show actor admin and remark

Use icons:

- grant: `mdi-cash-plus`
- debit: `mdi-cash-minus`
- refresh: `mdi-refresh`

Do not add explanatory marketing text.

- [ ] **Step 4: Wire navigation**

In `frontend/src/utils/authNavigation.ts`, add a `credits` tab available to both `admin` and `user`.

In `frontend/src/App.vue`:

- extend tab type union with `'credits'`
- add nav button with `mdi-wallet-outline`
- render:

```vue
<CreditHistory v-if="activeTab === 'credits'" :current-user="currentUser" />
```

Keep normal users' allowed tabs as Logs, API Keys, Report, and Credit History.

- [ ] **Step 5: Run navigation/component tests**

Run:

```bash
cd frontend && bun test CreditHistory App.navigation
```

Expected: PASS.

- [ ] **Step 6: Commit**

```bash
git add frontend/src/components/CreditHistory.vue frontend/src/components/CreditHistory.test.ts frontend/src/App.vue frontend/src/utils/authNavigation.ts frontend/src/App.navigation.test.ts
git commit -m "feat(credit): add credit history page"
```

## Task 11: End-to-End Backend Coverage

**Files:**
- Modify: `backend-go/internal/handlers/proxy_request_meta_test.go` or create `backend-go/internal/handlers/credit_proxy_test.go`
- Modify: `backend-go/internal/requestlog/manager_credit_test.go`

- [ ] **Step 1: Write failing integrated backend tests**

Add coverage for:

- normal user with zero credit cannot call a proxy route with an owned key
- after admin grants credit, the same key can call
- after request log finalization with `Price: 1.50`, balance is debited
- a second finalization for the same request ID does not debit again
- admin-owned key is unlimited

If full upstream proxy setup is too heavy, test route middleware plus request-log debit hook with real managers and DB.

- [ ] **Step 2: Run integrated tests to verify current behavior**

Run:

```bash
cd backend-go && go test ./internal/handlers ./internal/requestlog ./internal/middleware ./internal/credit -run 'Credit|Proxy' -count=1
```

Expected: FAIL until any missing integration gaps are fixed.

- [ ] **Step 3: Fix integration gaps**

Common gaps to check:

- request-log debit callback is registered after `reqLogManager` creation
- middleware is added to `/v1`, `/v1beta`, and `/v1alpha`
- debit path can resolve API-key owner from `request_logs.api_key_id`
- admin role bypass uses portal user role, not only API key `is_admin`
- duplicate debit returns the existing transaction without changing balance

- [ ] **Step 4: Run integrated tests to verify pass**

Run:

```bash
cd backend-go && go test ./internal/handlers ./internal/requestlog ./internal/middleware ./internal/credit -run 'Credit|Proxy' -count=1
```

Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add backend-go/internal/handlers backend-go/internal/requestlog backend-go/internal/middleware backend-go/internal/credit
git commit -m "test(credit): cover credit enforcement and debits"
```

## Task 12: Final Verification and Release Notes

**Files:**
- Modify: `CHANGELOG.md`
- Optional modify: `VERSION` only if this project expects a version bump for this feature branch.

- [ ] **Step 1: Update changelog**

Add an Unreleased entry:

```md
- feat: add user credit balances with admin grants and request-cost debit history
```

- [ ] **Step 2: Run backend tests**

Run:

```bash
cd backend-go && go test ./internal/credit ./internal/requestlog ./internal/middleware ./internal/handlers -count=1
```

Expected: PASS.

- [ ] **Step 3: Run frontend tests**

Run:

```bash
cd frontend && bun test
```

Expected: PASS.

- [ ] **Step 4: Run frontend type check**

Run:

```bash
cd frontend && bun run type-check
```

Expected: PASS.

- [ ] **Step 5: Run full backend test if time allows**

Run:

```bash
cd backend-go && go test ./... -count=1
```

Expected: PASS.

- [ ] **Step 6: Commit final docs/release notes**

```bash
git add CHANGELOG.md VERSION
git commit -m "docs: update changelog for credit balances"
```

Skip `VERSION` in the commit if it was not changed.

## Manual Acceptance Checklist

- [ ] Admin logs in and sees user balances in Users.
- [ ] Admin adds credit to an active normal user with a remark.
- [ ] Admin cannot add credit without a remark.
- [ ] Admin cannot add credit to another admin.
- [ ] Normal user sees balance and full credit history.
- [ ] Normal user sees grant remarks.
- [ ] Normal user sees debits linked to request spend.
- [ ] Normal user with `0` or negative balance receives `insufficient credit` from all owned API keys.
- [ ] Admin-owned keys continue to work with no credit account.
- [ ] Request-log cleanup does not remove historical credit debit rows.
