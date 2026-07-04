# Web Portal Authentication Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Add username/password web portal authentication with `admin` and `user` roles, per-user API-key pools, scoped logs/reports, and automatic SQLite/PostgreSQL database migration.

**Architecture:** Add a dedicated portal auth domain (`internal/webauth`) for users and sessions, keep proxy API-key auth separate, and layer role-aware route middleware over existing `/api` handlers. API-key ownership is immutable, request-log/report scope is derived from key ownership, and user-facing log/report responses redact channel/provider data.

**Tech Stack:** Go 1.22, Gin, SQLite/PostgreSQL database migrations, `golang.org/x/crypto/bcrypt`, Vue 3, Vuetify, Bun/Vite.

---

## File Structure

Create:

- `backend-go/internal/database/migrations/023_web_portal_auth_tables.sql` - users and sessions tables.
- `backend-go/internal/database/migrations/024_api_key_owner_column.sql` - API-key owner column.
- `backend-go/internal/database/migrations/025_api_key_owner_index.sql` - retry-safe owner index migration.
- `backend-go/internal/webauth/types.go` - user/session/request DTOs and role constants.
- `backend-go/internal/webauth/store.go` - database CRUD for users and sessions.
- `backend-go/internal/webauth/service.go` - password hashing, login, session creation, bootstrap/reset.
- `backend-go/internal/webauth/bootstrap.go` - environment-driven admin initialization and ownership backfill.
- `backend-go/internal/webauth/store_test.go` - user/session storage and migration behavior tests.
- `backend-go/internal/webauth/service_test.go` - login, reset, session revocation, last-admin tests.
- `backend-go/internal/webauth/postgres_bootstrap_test.go` - production-like PostgreSQL bootstrap/backfill validation.
- `backend-go/internal/handlers/webauth_handler.go` - auth and user-management HTTP handlers.
- `backend-go/internal/handlers/webauth_handler_test.go` - auth/user route tests.
- `frontend/src/components/UserManagement.vue` - admin user management UI.
- `frontend/src/components/LoginDialog.vue` - username/password login dialog.

Modify:

- `backend-go/internal/config/env.go` - parse admin bootstrap env vars.
- `backend-go/main.go` - run web-auth bootstrap, wire middleware, route groups, and handlers.
- `backend-go/internal/middleware/auth.go` - add web-session middleware and preserve proxy/integration API-key auth.
- `backend-go/internal/middleware/auth_test.go` - route protection, session behavior, integration endpoint tests.
- `backend-go/internal/apikey/types.go` - add `ownerUserId`, owner filters, and role-aware request fields.
- `backend-go/internal/apikey/manager.go` - ownership, soft-delete, user key defaults, owner-status validation.
- `backend-go/internal/apikey/db_storage.go` - shared DB initialization remains migration-only.
- `backend-go/internal/apikey/*_test.go` - ownership, max-key count, soft-delete, disabled-owner validation.
- `backend-go/internal/handlers/apikey_handler.go` - role-scoped API-key CRUD.
- `backend-go/internal/handlers/apikey_handler_test.go` - admin/user key access matrix.
- `backend-go/internal/requestlog/types.go` - scope fields and redaction support.
- `backend-go/internal/requestlog/manager.go` - scoped filters for logs/stats/sessions/history.
- `backend-go/internal/requestlog/manager_*_test.go` - scoped log/report/stat tests.
- `backend-go/internal/handlers/requestlog_handler.go` - role scope parsing, admin-only routes, redaction.
- `backend-go/internal/handlers/requestlog_handler_test.go` - handler route matrix tests.
- `backend-go/internal/requestlog/events.go` and `backend-go/internal/requestlog/broadcaster.go` - scoped SSE event delivery or scoped handler filtering.
- `frontend/src/services/api.ts` - cookie auth, CSRF, auth/user APIs, scope query support, owner fields.
- `frontend/src/App.vue` - login state, role-aware navigation, user-management entry, admin-only settings.
- `frontend/src/components/APIKeyManagement.vue` - admin/user modes, owner display/filter, simplified user form.
- `frontend/src/components/RequestLogTable.vue` - role-aware channel columns, admin scope toggle, disallowed user filters.
- `frontend/src/components/ReportView.vue` - role-aware scope toggle and channel/provider breakdown hiding.
- `frontend/src/components/GlobalStatsChart.vue` - pass admin/user scope to stats endpoints.
- `frontend/src/composables/useLogStream.ts` - cookie-authenticated scoped SSE stream.
- `frontend/src/locales/en.ts` - labels and messages for login, users, scopes, ownership.
- `frontend/src/App.navigation.test.ts`, `frontend/src/components/RequestLogTable.test.ts`, `frontend/src/components/ReportView.test.ts` - frontend coverage.
- `backend-go/.env.example`, `docker-compose.yml`, `docker-compose.postgres.yml`, `README.md`, `ENVIRONMENT.md` - admin bootstrap env docs.

---

## Task 1: Database Migration and Env Config

**Files:**

- Create: `backend-go/internal/database/migrations/023_web_portal_auth_tables.sql`
- Create: `backend-go/internal/database/migrations/024_api_key_owner_column.sql`
- Create: `backend-go/internal/database/migrations/025_api_key_owner_index.sql`
- Modify: `backend-go/internal/config/env.go`
- Modify: `backend-go/internal/database/database_test.go`
- Modify: `backend-go/.env.example`
- Modify: `docker-compose.yml`
- Modify: `docker-compose.postgres.yml`
- Modify: `ENVIRONMENT.md`

- [ ] **Step 1: Write failing migration tests**

Add tests in `backend-go/internal/database/database_test.go` that run migrations on an existing schema containing `api_keys` and `request_logs`, then assert:

```go
assertColumnExists(t, db.Raw(), "users", "username_normalized")
assertColumnExists(t, db.Raw(), "web_sessions", "token_hash")
assertColumnExists(t, db.Raw(), "api_keys", "owner_user_id")
```

Also add a PostgreSQL-placeholder conversion assertion for the new migration using the existing migration conversion helpers.

- [ ] **Step 2: Run migration tests and verify failure**

Run:

```bash
cd backend-go && go test ./internal/database -run 'Test.*Migration' -count=1
```

Expected: FAIL because migrations 023-025 do not exist.

- [ ] **Step 3: Add migrations 023-025**

Create `backend-go/internal/database/migrations/023_web_portal_auth_tables.sql`:

```sql
CREATE TABLE IF NOT EXISTS users (
    id TEXT PRIMARY KEY,
    username TEXT NOT NULL UNIQUE,
    username_normalized TEXT NOT NULL UNIQUE,
    password_hash TEXT NOT NULL,
    role TEXT NOT NULL CHECK (role IN ('admin', 'user')),
    status TEXT NOT NULL DEFAULT 'active',
    created_at DATETIME DEFAULT CURRENT_TIMESTAMP,
    updated_at DATETIME DEFAULT CURRENT_TIMESTAMP,
    last_login_at DATETIME
);
CREATE INDEX IF NOT EXISTS idx_users_username_normalized ON users(username_normalized);
CREATE INDEX IF NOT EXISTS idx_users_role ON users(role);
CREATE INDEX IF NOT EXISTS idx_users_status ON users(status);

CREATE TABLE IF NOT EXISTS web_sessions (
    id TEXT PRIMARY KEY,
    user_id TEXT NOT NULL,
    token_hash TEXT NOT NULL UNIQUE,
    csrf_token_hash TEXT NOT NULL,
    expires_at DATETIME NOT NULL,
    created_at DATETIME DEFAULT CURRENT_TIMESTAMP,
    last_seen_at DATETIME,
    FOREIGN KEY (user_id) REFERENCES users(id)
);
CREATE INDEX IF NOT EXISTS idx_web_sessions_user_id ON web_sessions(user_id);
CREATE INDEX IF NOT EXISTS idx_web_sessions_expires_at ON web_sessions(expires_at);
```

Create `backend-go/internal/database/migrations/024_api_key_owner_column.sql`:

```sql
ALTER TABLE api_keys ADD COLUMN owner_user_id TEXT;
```

Create `backend-go/internal/database/migrations/025_api_key_owner_index.sql`:

```sql
CREATE INDEX IF NOT EXISTS idx_api_keys_owner_user_id ON api_keys(owner_user_id);
```

Keep table creation, owner-column addition, and owner-index creation in separate migrations. This avoids PostgreSQL multi-statement rollback hazards when `ALTER TABLE ... ADD COLUMN` hits a duplicate-column retry case. Rely on the existing migration runner's duplicate-column handling for migration 024 retry safety.

- [ ] **Step 4: Add partial migration retry test**

Add a migration retry test where `users` and `web_sessions` already exist, `api_keys.owner_user_id` already exists, schema version is still before 023, and `idx_api_keys_owner_user_id` does not exist. Run migrations and assert:

- `users` exists
- `web_sessions` exists
- migration 023 is recorded
- migration 024 is recorded through duplicate-column retry handling
- migration 025 creates `idx_api_keys_owner_user_id`

This protects retry after a partially failed startup and prevents a false-positive migration record when auth tables are missing.

- [ ] **Step 5: Add env fields**

In `backend-go/internal/config/env.go`, add:

```go
AdminUsername string
AdminPassword string
AdminReset    bool
```

Populate from:

```go
AdminUsername: strings.TrimSpace(getEnv("CC_BRIDGE_ADMIN_USERNAME", "")),
AdminPassword: getEnv("CC_BRIDGE_ADMIN_PASSWORD", ""),
AdminReset:    getEnv("CC_BRIDGE_ADMIN_RESET", "false") == "true",
```

- [ ] **Step 6: Document env vars**

Add `CC_BRIDGE_ADMIN_USERNAME`, `CC_BRIDGE_ADMIN_PASSWORD`, and `CC_BRIDGE_ADMIN_RESET` to `backend-go/.env.example`, `docker-compose.yml`, `docker-compose.postgres.yml`, and `ENVIRONMENT.md`. Make clear that the password must be set for first startup when no admin exists.

- [ ] **Step 7: Run tests**

Run:

```bash
cd backend-go && go test ./internal/database ./internal/config -count=1
```

Expected: PASS.

- [ ] **Step 8: Commit**

```bash
git add backend-go/internal/database/migrations/023_web_portal_auth_tables.sql backend-go/internal/database/migrations/024_api_key_owner_column.sql backend-go/internal/database/migrations/025_api_key_owner_index.sql backend-go/internal/database/database_test.go backend-go/internal/config/env.go backend-go/.env.example docker-compose.yml docker-compose.postgres.yml ENVIRONMENT.md
git commit -m "feat(auth): add portal auth database migration"
```

---

## Task 2: Web Auth Store and Bootstrap Service

**Files:**

- Create: `backend-go/internal/webauth/types.go`
- Create: `backend-go/internal/webauth/store.go`
- Create: `backend-go/internal/webauth/service.go`
- Create: `backend-go/internal/webauth/bootstrap.go`
- Create: `backend-go/internal/webauth/store_test.go`
- Create: `backend-go/internal/webauth/service_test.go`
- Create: `backend-go/internal/webauth/postgres_bootstrap_test.go`
- Modify: `backend-go/go.mod` if bcrypt or uuid must become direct dependencies.

- [ ] **Step 1: Write failing store tests**

In `backend-go/internal/webauth/store_test.go`, cover:

- `NormalizeUsername(" Admin ") == "admin"`
- creating `Admin` then creating `admin` fails
- creating, finding, disabling, re-enabling, and role updates
- creating and validating sessions by token hash
- revoking all sessions for a user
- counting active admins rejects last-admin removal scenarios

Run:

```bash
cd backend-go && go test ./internal/webauth -count=1
```

Expected: FAIL because package does not exist.

- [ ] **Step 2: Add types**

Create `backend-go/internal/webauth/types.go` with:

```go
package webauth

import "time"

const (
    RoleAdmin = "admin"
    RoleUser  = "user"

    UserStatusActive   = "active"
    UserStatusDisabled = "disabled"
)

type User struct {
    ID                 string     `json:"id"`
    Username           string     `json:"username"`
    UsernameNormalized string     `json:"-"`
    PasswordHash       string     `json:"-"`
    Role               string     `json:"role"`
    Status             string     `json:"status"`
    CreatedAt          time.Time  `json:"createdAt"`
    UpdatedAt          time.Time  `json:"updatedAt"`
    LastLoginAt        *time.Time `json:"lastLoginAt,omitempty"`
}

type Session struct {
    ID            string
    UserID        string
    TokenHash     string
    CSRFTokenHash string
    ExpiresAt     time.Time
    CreatedAt     time.Time
    LastSeenAt    *time.Time
}

type CurrentUser struct {
    ID       string `json:"id"`
    Username string `json:"username"`
    Role     string `json:"role"`
    Status   string `json:"status"`
}
```

- [ ] **Step 3: Implement store**

Create `backend-go/internal/webauth/store.go` using `database.DB` and dialect-aware placeholders. Include methods:

- `NormalizeUsername(username string) string`
- `CreateUser(ctx, username, passwordHash, role string) (*User, error)`
- `GetUserByID(ctx, id string) (*User, error)`
- `GetUserByUsername(ctx, username string) (*User, error)`
- `ListUsers(ctx) ([]User, error)`
- `SetUserStatus(ctx, id, status string) error`
- `SetUserRole(ctx, id, role string) error`
- `SetPasswordHash(ctx, id, hash string) error`
- `CountActiveAdmins(ctx) (int, error)`
- `CreateSession(ctx, userID, tokenHash, csrfHash string, expiresAt time.Time) (*Session, error)`
- `GetSessionByTokenHash(ctx, tokenHash string) (*Session, *User, error)`
- `UpdateSessionCSRFHash(ctx, sessionID, csrfHash string) error`
- `DeleteSession(ctx, sessionID string) error`
- `DeleteSessionsForUser(ctx, userID string) error`
- `TouchSession(ctx, sessionID string) error`

- [ ] **Step 4: Write service tests**

In `backend-go/internal/webauth/service_test.go`, cover:

- password login success/failure
- disabled user cannot login
- disabled existing session is rejected
- demote/disable last admin fails
- `CC_BRIDGE_ADMIN_RESET=true` creates missing admin
- reset re-enables disabled admin
- reset promotes existing non-admin
- reset revokes sessions
- no active admin plus missing `CC_BRIDGE_ADMIN_PASSWORD` returns a clear bootstrap error
- bootstrap backfills `api_keys.owner_user_id`

- [ ] **Step 5: Implement service and bootstrap**

Create service methods:

- `Login(ctx, username, password string) (sessionToken, csrfToken string, user *User, err error)`
- `AuthenticateSession(ctx, sessionToken string) (*User, *Session, error)`
- `IssueCSRFToken(ctx, sessionID string) (csrfToken string, err error)`
- `Logout(ctx, sessionToken string) error`
- `ChangePassword(ctx, userID, oldPassword, newPassword string) error`
- `CreateUser(ctx, username, password, role string) (*User, error)`
- `DisableUser(ctx, actorID, targetID string) error`
- `EnableUser(ctx, targetID string) error`
- `SetRole(ctx, actorID, targetID, role string) error`
- `ResetPassword(ctx, targetID, newPassword string) error`
- `BootstrapAdmin(ctx, envCfg *config.EnvConfig, db database.DB) error`

Use `bcrypt.GenerateFromPassword` and `bcrypt.CompareHashAndPassword`. Use `github.com/google/uuid` for IDs and crypto-random session token bytes encoded as hex/base64.

`IssueCSRFToken` generates a new CSRF token for an existing valid session, stores only its hash, and returns the raw token for `/api/auth/me`. This supports browser reloads because the frontend stores CSRF only in memory.

- [ ] **Step 6: Write automated PostgreSQL bootstrap/backfill validation**

Create `backend-go/internal/webauth/postgres_bootstrap_test.go` with a test that is skipped unless `CC_BRIDGE_TEST_POSTGRES_DSN` is set. The test must:

- connect to the provided disposable PostgreSQL database
- create a production-like pre-auth schema state with prior `api_keys`, `request_logs`, and `schema_migrations` state
- run `database.RunMigrations`
- assert `users`, `web_sessions`, and `api_keys.owner_user_id` exist
- run `BootstrapAdmin` with `CC_BRIDGE_ADMIN_USERNAME` and `CC_BRIDGE_ADMIN_PASSWORD`
- assert existing API keys have `owner_user_id` set
- assert existing request log rows remain present
- run `BootstrapAdmin` a second time and assert it is safe to retry

Run:

```bash
cd backend-go && CC_BRIDGE_TEST_POSTGRES_DSN="$TEST_DSN" go test ./internal/webauth -run TestPostgresWebPortalAuthBootstrap -count=1
```

Expected when DSN is set: PASS. Expected without DSN: SKIP.

- [ ] **Step 7: Run webauth tests**

Run:

```bash
cd backend-go && go test ./internal/webauth -count=1
```

Expected: PASS.

- [ ] **Step 8: Commit**

```bash
git add backend-go/internal/webauth backend-go/go.mod backend-go/go.sum
git commit -m "feat(auth): add portal user and session service"
```

---

## Task 3: Web Session Middleware and Route Wiring

**Files:**

- Modify: `backend-go/internal/middleware/auth.go`
- Modify: `backend-go/internal/middleware/auth_test.go`
- Modify: `backend-go/main.go`

- [ ] **Step 1: Write failing middleware tests**

Extend `backend-go/internal/middleware/auth_test.go` with routers that have:

- public `/api/auth/login`
- web-session-only `/api/auth/me`
- admin-only `/api/users`
- API-key-only `/api/logs/hooks/anthropic`
- API-key-only `/api/messages/channels/current`
- API-key-only `/admin/config/reload`
- API-key-only `/admin/dev/info` in development mode
- proxy `/v1/messages`

Assert:

- valid web session reaches `/api/auth/me`
- user session cannot reach `/api/users`
- admin session reaches `/api/users`
- mutating portal route without `X-CSRF-Token` returns 403
- mutating portal route with invalid `X-CSRF-Token` returns 403
- mutating portal route with matching `X-CSRF-Token` succeeds
- API key cannot reach web-session portal endpoints
- web session cannot reach API-key-only integration endpoints
- API-key integration endpoints still accept admin API key or allowed key per existing rules

- [ ] **Step 2: Add middleware types and helpers**

In `backend-go/internal/middleware/auth.go`, add context keys:

```go
ContextKeyWebUserID = "webUserID"
ContextKeyWebUsername = "webUsername"
ContextKeyWebUserRole = "webUserRole"
ContextKeyWebUser = "webUser"
```

Add:

- `WebSessionMiddleware(authSvc *webauth.Service) gin.HandlerFunc`
- `RequireWebAuth(authSvc *webauth.Service) gin.HandlerFunc`
- `RequireAdminWebAuth(authSvc *webauth.Service) gin.HandlerFunc`
- `RequireCSRF(authSvc *webauth.Service) gin.HandlerFunc`
- `ValidateCSRFForSession(c *gin.Context, authSvc *webauth.Service) bool`

Keep existing `ProxyAuthMiddlewareWithAPIKey` behavior for `/v1*` and integration routes.

- [ ] **Step 3: Wire auth service in main**

In `backend-go/main.go`:

- construct `webauth.Store` and `webauth.Service` after database setup
- call `webauth.BootstrapAdmin(...)` after migrations and before route setup
- split routes into public auth, web-session portal groups, admin web groups, and API-key integration routes
- keep `/v1`, `/v1beta`, `/v1alpha` on proxy API-key middleware
- apply `RequireCSRF` to all mutating web-session portal route groups: `POST`, `PUT`, `PATCH`, and `DELETE`
- do not apply `RequireCSRF` to API-key-only integration routes such as hook ingest
- keep `/api/logs/hooks/anthropic`, `/api/messages/channels/current`, `/admin/config/reload`, and development-only `/admin/dev/info` on API-key authentication, not web-session authentication
- ensure migration 023 is applied for both `STORAGE_BACKEND=database` and the default SQLite storage path used by `.config/request_logs.db`; webauth tables must exist before `webauth.Store` is constructed in both modes
- for JSON/default storage mode, run the embedded migration path against the same SQLite database that stores `api_keys` and `request_logs`, not against a separate database file

Explicitly audit and keep these existing portal APIs admin-only:

- channel CRUD/reorder/status/key routes for messages, responses, gemini, and chat
- load-balance routes
- ping/model-fetch routes
- pricing routes
- model alias routes
- rate-limit routes
- debug-log config and maintenance routes
- responses websocket/user-agent/outbound-header/failover config routes
- backup/restore routes
- forward-proxy config, certificate, and discovery routes
- user alias routes
- usage quota routes
- log destructive/debug maintenance routes

- [ ] **Step 4: Run middleware tests**

Run:

```bash
cd backend-go && go test ./internal/middleware -run Auth -count=1
```

Expected: PASS.

- [ ] **Step 5: Run startup-related package tests**

Run:

```bash
cd backend-go && go test ./... -run 'Auth|Bootstrap|Migration' -count=1
```

Expected: PASS.

- [ ] **Step 6: Commit**

```bash
git add backend-go/internal/middleware/auth.go backend-go/internal/middleware/auth_test.go backend-go/main.go
git commit -m "feat(auth): add web session middleware"
```

---

## Task 4: Auth and User Management Handlers

**Files:**

- Create: `backend-go/internal/handlers/webauth_handler.go`
- Create: `backend-go/internal/handlers/webauth_handler_test.go`
- Modify: `backend-go/main.go`

- [ ] **Step 1: Write failing handler tests**

In `backend-go/internal/handlers/webauth_handler_test.go`, test:

- `POST /api/auth/login` sets cookie and returns user + csrf token
- login cookie has `HttpOnly`, `SameSite=Lax`, 7-day expiry, and `Secure` when production/secure mode is configured
- `GET /api/auth/me` returns current user
- `GET /api/auth/me` rotates/reissues a CSRF token for the current valid session
- `POST /api/auth/logout` clears/revokes session
- logout clears the session cookie
- expired sessions are rejected
- `POST /api/auth/change-password` requires old password
- mutating auth/user routes reject missing or invalid CSRF tokens
- admin can list/create/disable/enable/promote/demote/reset users
- user cannot access `/api/users`
- disabling/demoting/resetting revokes sessions

- [ ] **Step 2: Implement auth handler**

Create `AuthHandler` with:

- `Login`
- `Logout`
- `Me`
- `ChangePassword`

Cookie name recommendation: `cc_bridge_session`.

Response for login/me:

```json
{
  "user": { "id": "...", "username": "admin", "role": "admin", "status": "active" },
  "csrfToken": "..."
}
```

`Me` must call `IssueCSRFToken` and return a fresh CSRF token while keeping only the hash in `web_sessions`.

- [ ] **Step 3: Implement user handler**

In `backend-go/internal/handlers/webauth_handler.go`, create `UserHandler` with:

- `ListUsers`
- `CreateUser`
- `DisableUser`
- `EnableUser`
- `SetRole`
- `ResetPassword`
- `RevokeSessions`

Use concise request structs and validate roles/statuses at handler boundary.

- [ ] **Step 4: Wire routes**

In `backend-go/main.go`, add:

```go
apiGroup.POST("/auth/login", authHandler.Login)
webGroup := apiGroup.Group("/")
webGroup.Use(middleware.RequireWebAuth(webAuthService))
webGroup.POST("/auth/logout", authHandler.Logout)
webGroup.GET("/auth/me", authHandler.Me)
webGroup.POST("/auth/change-password", authHandler.ChangePassword)

adminGroup := apiGroup.Group("/")
adminGroup.Use(middleware.RequireAdminWebAuth(webAuthService))
adminGroup.GET("/users", userHandler.ListUsers)
adminGroup.POST("/users", userHandler.CreateUser)
adminGroup.POST("/users/:id/disable", userHandler.DisableUser)
adminGroup.POST("/users/:id/enable", userHandler.EnableUser)
adminGroup.PUT("/users/:id/role", userHandler.SetRole)
adminGroup.POST("/users/:id/reset-password", userHandler.ResetPassword)
adminGroup.POST("/users/:id/revoke-sessions", userHandler.RevokeSessions)
```

Adjust final route shape to avoid duplicate `/api` groups and preserve existing route order.
Every mutating web-session route must also use `RequireCSRF`. Public login and API-key-only integration routes do not use CSRF middleware.

- [ ] **Step 5: Run handler tests**

Run:

```bash
cd backend-go && go test ./internal/handlers -run 'WebAuth|User' -count=1
```

Expected: PASS.

- [ ] **Step 6: Commit**

```bash
git add backend-go/internal/handlers/webauth_handler.go backend-go/internal/handlers/webauth_handler_test.go backend-go/main.go
git commit -m "feat(auth): add portal auth handlers"
```

---

## Task 5: API-Key Ownership and Role-Scoped CRUD

**Files:**

- Modify: `backend-go/internal/apikey/types.go`
- Modify: `backend-go/internal/apikey/manager.go`
- Modify: `backend-go/internal/apikey/db_storage.go`
- Modify: `backend-go/internal/apikey/manager_rotate_test.go`
- Modify: `backend-go/internal/apikey/permissions_test.go`
- Create: `backend-go/internal/apikey/ownership_test.go`
- Modify: `backend-go/internal/handlers/apikey_handler.go`
- Modify: `backend-go/internal/handlers/apikey_handler_test.go`

- [ ] **Step 1: Write failing manager ownership tests**

Create `backend-go/internal/apikey/ownership_test.go` for:

- `Create` stores `owner_user_id`
- `List` can filter by owner
- `GetByIDForOwner` denies other owner
- `Delete` sets `status = revoked` and keeps row
- `maxKeysPerUser` counts active/disabled, not revoked
- owner transfer is rejected
- `is_admin=true` with normal owner is rejected by handler/service layer
- active key owned by disabled user fails validation
- re-enabled owner validates again

- [ ] **Step 2: Extend types**

In `backend-go/internal/apikey/types.go`, add:

```go
OwnerUserID string `json:"ownerUserId,omitempty"`
OwnerUsername string `json:"ownerUsername,omitempty"`
```

Add to create/list filters:

```go
OwnerUserID string
ViewerUserID string
ViewerRole string
```

Keep JSON request ownership admin-only.

- [ ] **Step 3: Update manager queries**

In `backend-go/internal/apikey/manager.go`:

- include `owner_user_id` in `INSERT`, `SELECT`, and response structs
- add `List(filter)` owner filtering
- add helper `CountActiveOrDisabledByOwner(ownerUserID string) (int, error)`
- change `Delete(id)` to `SetStatus(id, StatusRevoked)` style soft-delete
- ensure validation cache includes owner status or has an owner-status validator callback

Recommended minimal interface:

```go
type OwnerStatusResolver func(ownerUserID string) (active bool, role string, err error)
```

Manager `Validate` rejects keys whose owner exists and is disabled.

- [ ] **Step 4: Update handler tests**

In `backend-go/internal/handlers/apikey_handler_test.go`, add route tests for:

- admin lists all keys
- user lists own keys only
- user create forces owner and non-admin
- user cannot set permissions
- admin cannot create admin key for normal owner
- admin cannot update an existing normal-user-owned key to `is_admin = true`
- user cannot get/rotate/disable/revoke another user's key
- user cannot enable another user's key
- `PUT` by user only changes name/description

- [ ] **Step 5: Update API-key handler**

In `backend-go/internal/handlers/apikey_handler.go`:

- read current web user from middleware context for portal routes
- admin may pass owner for create; if admin omits owner, default `owner_user_id` to the current admin user
- reject API-key creation if no owner can be resolved
- user cannot pass owner and always creates keys for self
- enforce user defaults:

```go
AllowedEndpoints: []string{"messages", "responses", "gemini", "chat"}
RateLimitRPM: 0
IsAdmin: false
```

- block owner changes on update
- reject admin updates that would set `is_admin = true` on a key owned by a normal portal user
- enforce max 20 active/disabled user keys

- [ ] **Step 6: Run API-key tests**

Run:

```bash
cd backend-go && go test ./internal/apikey ./internal/handlers -run 'APIKey|Ownership|Key' -count=1
```

Expected: PASS.

- [ ] **Step 7: Commit**

```bash
git add backend-go/internal/apikey backend-go/internal/handlers/apikey_handler.go backend-go/internal/handlers/apikey_handler_test.go
git commit -m "feat(auth): scope api keys by portal user"
```

---

## Task 6: Request Log Scope and Redaction

**Files:**

- Modify: `backend-go/internal/requestlog/types.go`
- Modify: `backend-go/internal/requestlog/manager.go`
- Modify: `backend-go/internal/requestlog/manager_query_test.go`
- Modify: `backend-go/internal/requestlog/manager_stats_test.go`
- Modify: `backend-go/internal/requestlog/manager_filter_test.go`
- Modify: `backend-go/internal/handlers/requestlog_handler.go`
- Create: `backend-go/internal/handlers/requestlog_handler_test.go`

- [ ] **Step 1: Write failing requestlog manager tests**

Add tests for:

- filter by API key IDs returns only matching rows
- include master includes `api_key_id = 0` and `NULL`
- stats use same scope as list
- active sessions use same scope
- provider/channel history functions are not used for user scope

Expected failing command:

```bash
cd backend-go && go test ./internal/requestlog -run 'Scope|Stats|Filter' -count=1
```

- [ ] **Step 2: Extend filter types**

In `backend-go/internal/requestlog/types.go`, add:

```go
APIKeyIDs     []int64 `json:"-"`
IncludeMaster bool    `json:"-"`
RedactChannel bool    `json:"-"`
```

Add this helper type:

```go
type AccessScope struct {
    Role string
    UserID string
    Mode string // own, admin, all
}
```

- [ ] **Step 3: Implement scoped SQL conditions**

In `backend-go/internal/requestlog/manager.go`, add one helper used by `GetRecent`, `GetStats`, stats history, daily stats, and active sessions:

```go
func appendAPIKeyScope(conditions []string, args []interface{}, filter *RequestLogFilter, column string) ([]string, []interface{})
```

Behavior:

- no IDs + no master for user scope means no rows
- IDs build `column IN (?, ?, ...)`
- IncludeMaster adds `column = 0 OR column IS NULL`

Also add a scoped single-record method:

```go
func (m *Manager) GetByIDScoped(id string, filter *RequestLogFilter) (*RequestLog, error)
```

`GET /api/logs/:id` must use this method or an equivalent query that applies the same API-key scope as list/stats. Do not call unscoped `GetByID` from web-session routes.

- [ ] **Step 4: Add response redaction**

Add a small helper near handlers or requestlog types:

```go
func redactChannelForUser(record *requestlog.RequestLog) {
    record.ChannelID = 0
    record.ChannelUID = ""
    record.ChannelName = ""
    record.ProviderName = genericProviderLabel(record.Type, record.Endpoint)
}
```

Use only for non-admin web sessions. Admin responses stay as today.

- [ ] **Step 5: Write failing handler tests**

In `backend-go/internal/handlers/requestlog_handler_test.go`, cover:

- user sees only own key rows
- user cannot fetch another user's log with `GET /api/logs/:id`
- admin scoped modes apply to `GET /api/logs/:id`
- user gets no channel fields
- admin all sees all rows with channel fields
- admin admin-scope sees admin-owned/bootstrap rows
- user `channel` filter returns 400
- user provider filter returns 400
- provider history returns 403 for user
- channel history returns 403 for user
- destructive/debug maintenance endpoints return 403 for user
- hook ingest stays API-key authenticated

- [ ] **Step 6: Implement handler scope resolver**

In `backend-go/internal/handlers/requestlog_handler.go`, add:

```go
func (h *RequestLogHandler) resolveLogScope(c *gin.Context) (*requestlog.RequestLogFilter, bool)
```

It should:

- detect admin vs user from web session context
- for users, fetch owned key IDs via API-key manager or injected resolver
- reject hidden filters for users
- for admins, support `scope=all` and `scope=admin`
- for `scope=admin`, fetch admin-owned key IDs and include master

This may require `RequestLogHandler` to receive `apikey.Manager` and `webauth.Store` or a narrow resolver interface.

- [ ] **Step 7: Run tests**

Run:

```bash
cd backend-go && go test ./internal/requestlog ./internal/handlers -run 'Log|Stats|Scope|Debug' -count=1
```

Expected: PASS.

- [ ] **Step 8: Commit**

```bash
git add backend-go/internal/requestlog backend-go/internal/handlers/requestlog_handler.go backend-go/internal/handlers/requestlog_handler_test.go
git commit -m "feat(auth): scope request logs by portal user"
```

---

## Task 7: SSE Scope and Admin/User Report Scope

**Files:**

- Modify: `backend-go/internal/requestlog/events.go`
- Modify: `backend-go/internal/requestlog/broadcaster.go`
- Modify: `backend-go/internal/requestlog/manager.go`
- Modify: `backend-go/internal/handlers/requestlog_handler.go`
- Modify: `backend-go/internal/requestlog/manager_stats_test.go`
- Modify: `backend-go/internal/handlers/requestlog_handler_test.go`

- [ ] **Step 1: Write failing SSE scope tests**

Add handler tests that subscribe as:

- user A
- user B
- admin all
- admin admin-scope

Publish records for different API keys and assert each stream receives only allowed events. Implement and test the handler's event filter function directly, then add one lightweight SSE handler test for a user stream.

- [ ] **Step 2: Add event filter helper**

Implement a pure helper:

```go
func eventAllowedForScope(event requestlog.Event, scope LogScope) bool
```

Use the same owned key IDs and master rules as `GET /api/logs`.

For `log:debugdata` events, do not rely on the event payload alone. Implement one of these explicit behaviors:

- preferred: perform a scoped lookup by log ID before sending the debug-data notification
- acceptable MVP fallback: send `log:debugdata` only to admin streams and drop it for normal users

Normal users must never receive debug-data notifications for logs outside their scope.

- [ ] **Step 3: Apply redaction before SSE write**

For user streams, redact channel fields before encoding events.

- [ ] **Step 4: Ensure report endpoints use same scope**

Verify these endpoints call the same scope resolver:

- `/api/logs/stats`
- `/api/logs/stats/daily`
- `/api/logs/stats/history`
- `/api/logs/sessions/active`

Ensure provider/channel history endpoints are admin-only.

For normal users, shape stats/report responses on the backend:

- remove or empty `ByProvider`
- remove any channel-derived breakdown fields
- ensure `ByAPIKey` contains only the user's own API-key IDs/names
- ensure no provider/channel label is derivable from stats payloads

- [ ] **Step 5: Run tests**

Run:

```bash
cd backend-go && go test ./internal/handlers ./internal/requestlog -run 'Stream|SSE|Stats|History|Scope' -count=1
```

Expected: PASS.

- [ ] **Step 6: Commit**

```bash
git add backend-go/internal/requestlog backend-go/internal/handlers/requestlog_handler.go backend-go/internal/handlers/requestlog_handler_test.go
git commit -m "feat(auth): scope live logs and reports"
```

---

## Task 8: Frontend Auth Service and Login Flow

**Files:**

- Modify: `frontend/src/services/api.ts`
- Modify: `frontend/src/composables/useLogStream.ts`
- Create: `frontend/src/components/LoginDialog.vue`
- Modify: `frontend/src/App.vue`
- Modify: `frontend/src/locales/en.ts`
- Modify: `frontend/src/App.navigation.test.ts`

- [ ] **Step 1: Write failing frontend auth tests**

Update `frontend/src/App.navigation.test.ts` or create a focused auth test to assert:

- app renders login when `/auth/me` fails
- login calls `/api/auth/login`
- authenticated admin sees full navigation
- authenticated user sees only Logs, API Keys, Report
- raw proxy access key is not read from or written to `sessionStorage`

Run:

```bash
cd frontend && bun test App.navigation.test.ts
```

Expected: FAIL until auth flow is updated.

- [ ] **Step 2: Update API service auth model**

In `frontend/src/services/api.ts`:

- remove primary reliance on `proxyAccessKey` storage for portal requests
- add `currentUser` type:

```ts
export interface CurrentUser {
  id: string
  username: string
  role: 'admin' | 'user'
  status: 'active' | 'disabled'
}
```

- add `csrfToken` storage in memory
- make fetch use `credentials: 'include'`
- add `X-CSRF-Token` on mutating requests when token is present
- update `getLogStreamUrl` or equivalent stream helper so `/api/logs/stream` no longer appends `?key=...`
- include admin scope in the stream URL as `?scope=all` or `?scope=admin` when the current user is admin
- add methods:

```ts
login(username: string, password: string)
logout()
getMe()
changePassword(oldPassword: string, newPassword: string)
```

Keep API-key header support only for proxy/integration helper cases if still needed by dev tools.

- [ ] **Step 2b: Update live-log composable**

In `frontend/src/composables/useLogStream.ts`:

- remove use of `api.getApiKeyForSSE()` and legacy `?key=` query auth
- create `EventSource` with the cookie-authenticated `/api/logs/stream` URL
- pass admin scope when provided by `RequestLogTable`
- reconnect behavior must preserve the current scope
- user streams must not request provider/channel scopes

- [ ] **Step 3: Create login dialog**

Create `frontend/src/components/LoginDialog.vue` with username/password fields, error display, and submit event. Use Vuetify controls and avoid explanatory security-tip clutter from the old access-key dialog.

- [ ] **Step 4: Update App auth state**

In `frontend/src/App.vue`:

- replace access-key dialog with `LoginDialog`
- on mount call `api.getMe()`
- store current user in `ref<CurrentUser | null>`
- logout calls `api.logout()`
- pass current user role to children as props where needed
- remove migration from localStorage `proxyAccessKey`

- [ ] **Step 5: Update labels**

In `frontend/src/locales/en.ts`, add labels for:

- username
- password
- login
- logout
- invalid credentials
- user role names
- scope toggle labels

- [ ] **Step 6: Run frontend tests**

Run:

```bash
cd frontend && bun test App.navigation.test.ts
cd frontend && bun run type-check
```

Expected: PASS.

- [ ] **Step 7: Commit**

```bash
git add frontend/src/services/api.ts frontend/src/components/LoginDialog.vue frontend/src/App.vue frontend/src/locales/en.ts frontend/src/App.navigation.test.ts
git commit -m "feat(auth): add portal login flow"
```

---

## Task 9: Frontend User Management and API-Key UI

**Files:**

- Create: `frontend/src/components/UserManagement.vue`
- Modify: `frontend/src/components/APIKeyManagement.vue`
- Modify: `frontend/src/services/api.ts`
- Modify: `frontend/src/App.vue`
- Modify: `frontend/src/locales/en.ts`

- [ ] **Step 1: Add API service methods**

In `frontend/src/services/api.ts`, add:

```ts
getUsers()
createUser(req)
disableUser(id)
enableUser(id)
setUserRole(id, role)
resetUserPassword(id, password)
revokeUserSessions(id)
```

Use these exact paths:

```ts
GET    /api/users
POST   /api/users
POST   /api/users/:id/disable
POST   /api/users/:id/enable
PUT    /api/users/:id/role
POST   /api/users/:id/reset-password
POST   /api/users/:id/revoke-sessions
```

Extend API-key types with:

```ts
ownerUserId?: string
ownerUsername?: string
```

- [ ] **Step 2: Create admin user-management component**

Create `frontend/src/components/UserManagement.vue` with:

- user table
- create user dialog
- disable/enable action
- promote/demote action
- reset password dialog
- revoke sessions action

Keep hard delete out of UI.

- [ ] **Step 3: Wire admin navigation**

In `frontend/src/App.vue`, add a Users tab or admin settings menu entry visible only to admins.

- [ ] **Step 4: Update API-key management component**

In `frontend/src/components/APIKeyManagement.vue`:

- accept prop `currentUser`
- admin mode shows owner column/filter and full permission controls
- user mode shows only own keys and simplified create/edit form
- user mode hides `isAdmin`, endpoints, channels, and model permissions
- user create sends only name/description
- owner transfer is not represented in edit UI

- [ ] **Step 5: Add/update tests**

Add or extend component tests to assert:

- user mode hides admin controls
- admin mode shows owner controls
- user mode create body omits permission/admin fields

Run:

```bash
cd frontend && bun test APIKeyManagement
cd frontend && bun run type-check
```

Expected: PASS.

- [ ] **Step 6: Commit**

```bash
git add frontend/src/components/UserManagement.vue frontend/src/components/APIKeyManagement.vue frontend/src/services/api.ts frontend/src/App.vue frontend/src/locales/en.ts
git commit -m "feat(auth): add user and owned key management UI"
```

---

## Task 10: Frontend Scoped Logs and Reports

**Files:**

- Modify: `frontend/src/components/RequestLogTable.vue`
- Modify: `frontend/src/components/ReportView.vue`
- Modify: `frontend/src/components/GlobalStatsChart.vue`
- Modify: `frontend/src/composables/useLogStream.ts`
- Modify: `frontend/src/services/api.ts`
- Modify: `frontend/src/components/RequestLogTable.test.ts`
- Modify: `frontend/src/components/ReportView.test.ts`

- [ ] **Step 1: Update API service filters**

Add `scope?: 'all' | 'admin'` to log/report filter types. Send scope only for admin users.

- [ ] **Step 2: Add admin scope toggles**

In `RequestLogTable.vue` and `ReportView.vue`:

- if current user is admin, show toggle `All requests` / `Admin keys`
- default admin scope to `all`
- if current user is user, no toggle and no scope query
- pass the selected admin scope into `useLogStream` so live logs match table/report scope

- [ ] **Step 3: Hide user channel/provider UI**

For normal users:

- hide channel columns in log table
- hide provider/channel filters that are rejected by backend
- hide provider/channel history charts or breakdowns
- keep model, endpoint, client, session, date, and status filters

For admins:

- keep channel columns visible in mainlog
- keep provider/channel report behavior

- [ ] **Step 4: Update GlobalStatsChart**

Pass admin scope to stats calls. Ensure user role does not request provider/channel hidden endpoints.

- [ ] **Step 5: Add tests**

In `RequestLogTable.test.ts` and `ReportView.test.ts`, assert:

- user rows do not render channel columns
- admin rows can render channel columns
- admin toggle changes query scope
- user report hides channel/provider breakdowns
- admin report can show them

Run:

```bash
cd frontend && bun test RequestLogTable ReportView
cd frontend && bun run type-check
```

Expected: PASS.

- [ ] **Step 6: Commit**

```bash
git add frontend/src/components/RequestLogTable.vue frontend/src/components/ReportView.vue frontend/src/components/GlobalStatsChart.vue frontend/src/services/api.ts frontend/src/components/RequestLogTable.test.ts frontend/src/components/ReportView.test.ts
git commit -m "feat(auth): scope portal logs and reports UI"
```

---

## Task 11: Integration, Docs, and Full Verification

**Files:**

- Modify: `README.md`
- Modify: `ENVIRONMENT.md`
- Modify: `CHANGELOG.md`
- Modify: `VERSION` only if release policy requires it.

- [ ] **Step 1: Add end-to-end backend route matrix test**

Create or extend handler integration tests to cover the route access matrix from the spec. This can live in `backend-go/internal/handlers/webauth_handler_test.go` if it can share setup helpers.

The test must include at least one representative route from each admin-only family:

- channels
- responses channels
- gemini channels
- chat channels
- pricing
- model aliases
- rate-limit config
- health details
- debug-log config/maintenance
- responses websocket/user-agent/outbound-header/failover config
- backup/restore
- forward-proxy config/discovery
- user aliases
- usage quota
- log maintenance/debug endpoints

Assert a normal user web session receives 403 for each representative route and admin receives the expected non-auth response.

Also include every API-key-only integration route from the spec route matrix:

- `POST /api/logs/hooks/anthropic`
- `GET /api/messages/channels/current`
- `/admin/config/reload`
- `/admin/dev/info` in development mode

Assert web sessions cannot authenticate these routes, and valid API-key credentials still use the existing authorization rules.

- [ ] **Step 2: Run full backend tests**

Run:

```bash
cd backend-go && go test ./... -count=1
```

Expected: PASS.

- [ ] **Step 3: Run frontend checks**

Run:

```bash
cd frontend && bun test
cd frontend && bun run type-check
cd frontend && bunx prettier --check .
```

Expected: PASS.

- [ ] **Step 4: Run production build**

Run:

```bash
make build
```

Expected: PASS and frontend embeds successfully.

- [ ] **Step 5: Manual smoke test with SQLite**

Run:

```bash
CC_BRIDGE_ADMIN_USERNAME=admin CC_BRIDGE_ADMIN_PASSWORD=local-test-password make dev
```

Verify:

- first admin can login
- admin can create normal user
- normal user can create a key
- normal user sees only own logs/report after a request with that key
- admin sees all/admin scope toggle
- user does not see channel fields
- admin sees channel fields

- [ ] **Step 6: PostgreSQL migration smoke test**

Using the existing project PostgreSQL compose path, run against a copy or disposable PG database:

```bash
docker compose -f docker-compose.postgres.yml up -d
```

Then start backend with PG env and admin env. Verify startup applies migrations 023-025 and backfills API-key ownership. Do not run against production directly.

Also run the automated PG bootstrap/backfill validation from Task 2:

```bash
cd backend-go && CC_BRIDGE_TEST_POSTGRES_DSN="$TEST_DSN" go test ./internal/webauth -run TestPostgresWebPortalAuthBootstrap -count=1
```

Expected: PASS.

- [ ] **Step 7: Update docs and changelog**

Document:

- `CC_BRIDGE_ADMIN_USERNAME`
- `CC_BRIDGE_ADMIN_PASSWORD`
- `CC_BRIDGE_ADMIN_RESET`
- first-start behavior
- PG auto-migration behavior
- removal of portal login via `PROXY_ACCESS_KEY`
- normal user permissions

Add `CHANGELOG.md` entry:

```md
feat: add web portal user authentication and scoped API-key pools
```

- [ ] **Step 8: Final status**

Run:

```bash
git status --short
```

Expected: clean except intentional generated artifacts, if any.

- [ ] **Step 9: Commit**

```bash
git add README.md ENVIRONMENT.md CHANGELOG.md VERSION backend-go frontend
git commit -m "feat(auth): add web portal authentication"
```

---

## Implementation Notes

- Keep proxy API-key authentication untouched for `/v1`, `/v1beta`, and `/v1alpha`.
- Do not allow web sessions to authenticate integration endpoints listed as API-key-only.
- Keep API-key ownership immutable after creation.
- Treat `DELETE /api/keys/:id` as revoke/soft-delete.
- Do not expose debug bodies to normal users.
- Reject normal-user `channel` and `provider` log filters with `400 Bad Request`.
- Provider and channel history endpoints are admin-only.
- Use backend redaction, not frontend-only hiding, for user log/report responses.
- The PostgreSQL migration path is release-critical because production already uses PG.
