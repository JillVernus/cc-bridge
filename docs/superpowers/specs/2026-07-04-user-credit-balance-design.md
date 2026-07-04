# User Credit Balance Design

## Summary

Add a user-level credit balance system for the web portal. Normal users must have a positive balance before any API key owned by them can call proxy APIs. Admin users have no credit limit. Admins can add credit to users with a remark. Users and admins can view a full credit ledger that shows grants and debits.

## Goals

- Enforce credit at the portal user level, not the API-key level.
- Return a stable `insufficient credit` error for all API keys under a normal user when their balance is `<= 0`.
- Let admin users bypass credit checks and debit logic.
- Let only admins add credit to user accounts.
- Record admin credit additions with a required admin-entered remark.
- Record request spend as independent debit transactions.
- Use `request_logs.price` as the validated source for debit amount.
- Treat `1 credit = $1.00`.
- Allow slight overspend from concurrent requests.
- Show users where their credit was added and spent.
- Show admins all credit grants and debits.

## Non-Goals

- No prepaid reservation or strict concurrent spend locking.
- No hidden debit history.
- No custom credit-to-dollar conversion rate.
- No balance recalculation from request logs at read time.
- No admin balance management or admin debit.
- No support for user self-purchase or payment processing.

## Data Model

Add migration `026_user_credit_accounts.sql`.

### `user_credit_accounts`

One row per portal user that has credit state.

Fields:

- `user_id TEXT PRIMARY KEY`
- `balance REAL NOT NULL DEFAULT 0`
- `created_at DATETIME DEFAULT CURRENT_TIMESTAMP`
- `updated_at DATETIME DEFAULT CURRENT_TIMESTAMP`

`balance` stores current credits. Because the existing pricing pipeline uses floating cost values, this feature will store credit amounts as `REAL` to match `request_logs.price` directly. Values should be rounded only for display, not during ledger writes.

### `user_credit_transactions`

Immutable ledger of credit changes.

Fields:

- `id TEXT PRIMARY KEY`
- `user_id TEXT NOT NULL`
- `type TEXT NOT NULL CHECK (type IN ('grant', 'debit'))`
- `amount REAL NOT NULL`
- `balance_before REAL NOT NULL`
- `balance_after REAL NOT NULL`
- `actor_user_id TEXT`
- `source_request_log_id TEXT`
- `remark TEXT`
- `created_at DATETIME DEFAULT CURRENT_TIMESTAMP`

Indexes and constraints:

- index on `user_id, created_at DESC`
- index on `actor_user_id, created_at DESC`
- unique index on `source_request_log_id` where it is not null

Rules:

- `grant` transactions require `actor_user_id` and a non-empty `remark`.
- `debit` transactions require `source_request_log_id`.
- `debit.amount` must be copied from the final `request_logs.price`.
- `source_request_log_id` makes debits idempotent across retry, duplicate completion, or repeated finalization paths.

## Backend Components

Create `backend-go/internal/credit`.

### Types

- `Account`
- `Transaction`
- `GrantCreditRequest`
- `TransactionFilter`
- `InsufficientCreditError`

### Store

Responsibilities:

- create account row lazily when needed
- get current balance
- add grant transaction and update balance atomically
- add debit transaction and update balance atomically
- list transactions scoped by role
- ignore duplicate debit for the same `source_request_log_id`

### Service

Responsibilities:

- enforce admin-only grants
- reject grants with non-positive amounts
- trim and store grant remarks
- reject grant requests with an empty remark after trimming
- check whether an API-key owner can start a request
- debit a completed request from `request_logs.price`
- bypass admin users

## Request Flow

### Before Proxy Routing

After API-key authentication and before upstream selection:

1. Read the validated API key from middleware context.
2. If the key is bootstrap/master or has no portal owner, allow it.
3. Resolve the owner user.
4. If owner role is `admin`, allow it.
5. If owner role is `user`, read balance.
6. If balance `<= 0`, return an error:

```json
{
  "error": "insufficient credit",
  "code": "INSUFFICIENT_CREDIT"
}
```

Recommended HTTP status: `402 Payment Required`.

### After Request Finalization

When a final request log has a successful or billable terminal record:

1. Load the request log by ID.
2. Resolve the API key owner from `request_logs.api_key_id`.
3. If owner is missing or admin, do nothing.
4. If `request_logs.price <= 0`, do nothing.
5. Insert a debit transaction using `request_logs.price`.
6. Update account balance. Balance may become negative.
7. If a debit already exists for the request log, do nothing.

Debit should happen after the request log is updated so that the transaction can use the validated final cost. This keeps `request_logs.price` as the source of truth for request cost while keeping the credit ledger durable if logs are later cleaned up.

## API Endpoints

All endpoints require web session auth. Mutating endpoints require CSRF.

### User/Admin

- `GET /api/credits/me`
  - returns current user's balance and recent transactions
  - admin may return an unlimited/admin marker instead of a numeric balance

- `GET /api/credits/transactions`
  - user: only own transactions
  - admin: all transactions
  - filters: `userId`, `type`, `limit`, `offset`
  - default order: newest first
  - default limit: `50`; maximum limit: `500`

- `GET /api/credits/accounts`
  - admin only
  - returns portal users with credit balances for the admin user table
  - normal users include numeric `balance`
  - admin users include `unlimited: true` and no enforced balance

The existing `GET /api/users` response may alternatively be extended with `creditBalance` and `creditUnlimited` fields. Planning should choose the smaller implementation for the existing frontend shape, but it must provide a clear backend source for the User Management balance column.

### Admin Only

- `POST /api/users/:id/credits`
  - body:

```json
{
  "amount": 25,
  "remark": "Monthly test credit"
}
```

Behavior:

- only admins can call it
- target user must exist, be active, and have role `user`
- amount must be positive
- remark must be non-empty after trimming
- creates a `grant` transaction
- updates target balance
- returns updated account and transaction

## Frontend Design

### User Management

Extend `UserManagement.vue` for admins:

- add balance column for normal users
- show `Unlimited` for admins
- add an icon action to open `Add Credit`
- `Add Credit` dialog fields:
  - amount
  - remark

### Credit History Page

Add a portal tab or settings entry named `Credit History`.

User view:

- current balance
- transaction table
- grant rows show admin username, amount, remark, time
- debit rows show request cost, model/endpoint/provider if available, request time

Admin view:

- all user transactions
- filter by user and transaction type
- grant rows show actor admin, target user, amount, remark, time
- debit rows show target user, amount, source request log, model/endpoint/provider if available

Debit display can join request-log metadata when the linked log still exists. If the log was cleaned up, show the stored debit amount and source request ID.

## Authorization

- Admins can grant credit and view all transactions.
- Normal users can view only their own account and transactions.
- Normal users cannot grant, edit, or delete credit.
- Admin-owned API keys bypass credit checks even if an account row exists.
- Normal-user-owned admin keys are already forbidden by API-key ownership rules and must remain forbidden.

## Error Handling

- Insufficient balance before request: `402` with `INSUFFICIENT_CREDIT`.
- Missing or disabled owner: existing API-key validation behavior should continue to fail closed.
- Duplicate debit for a request log: treat as success/no-op.
- Failed debit after a successful upstream response: log the error, keep the response delivered, and leave an alertable server log. Do not fail the already completed user request.

## Testing

Backend tests:

- admin can grant credit with remark
- normal user cannot grant credit
- user can list own grants and debits
- admin can list all transactions
- user cannot see another user's credit transactions
- normal user with `0` balance gets `INSUFFICIENT_CREDIT` for every owned key
- normal user with positive balance can start a request
- admin-owned key bypasses balance check
- debit uses `request_logs.price`
- debit is idempotent by `source_request_log_id`
- concurrent/overspend path allows balance to go negative

Frontend tests:

- admin user table shows balance and add-credit action
- add-credit dialog sends amount and remark
- user credit history renders grants and debits
- normal user cannot see grant controls
- admin can filter transaction history

## Rollout Notes

- Existing users start at `0` balance unless they are admins.
- Existing admin behavior remains unchanged.
- Existing API keys owned by normal users will stop working until credit is granted.
- The bootstrap/master key remains unlimited.
