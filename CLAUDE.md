# CLAUDE.md

This file provides guidance to Claude Code (claude.ai/code) when working with code in this repository.

## Project Overview

**CC-Bridge** — Multi-vendor AI proxy server exposing four API surfaces (Claude Messages, Codex/OpenAI Responses, Gemini, OpenAI Chat Completions) with protocol conversion between formats, channel-based load balancing, and a web admin UI. Forked from BenedictKing/claude-proxy v2.0.44.

**Tech Stack**: Go 1.27.3+ (Gin) + Vue 3 + Vuetify 3 + Vite (Bun) + PostgreSQL (SQLite = legacy fallback) + Docker

Single binary: the Go service embeds the production frontend via `go:embed`. Build order matters: frontend first (`make embed-frontend` copies `frontend/dist` → `backend-go/frontend/dist`), then the Go build.

## Commands

```bash
# Root directory
make dev              # Backend Air hot-reload + frontend Vite dev server together
make build            # Production build (frontend assets + Go binary → dist/)
make sync-version     # Sync VERSION into frontend/package.json

# Backend (cd backend-go)
make dev              # Run with air hot-reload
make test             # go test -v ./...
make test-cover       # Coverage HTML
make fmt              # go fmt ./...
make lint             # golangci-lint

# Run a single backend test / package
go test ./internal/handlers -run TestProxyHandler
go test ./internal/converters/...

# Frontend (cd frontend)
bun install           # Install deps
bun run dev           # Dev server (port 5173)
bun run build         # Production build → dist/
bun run type-check    # vue-tsc --noEmit
bun test              # Bun test runner (colocated *.test.ts)
```

Deeper guides: [`backend-go/AGENTS.md`](backend-go/AGENTS.md), [`backend-go/internal/handlers/AGENTS.md`](backend-go/internal/handlers/AGENTS.md), [`backend-go/internal/providers/AGENTS.md`](backend-go/internal/providers/AGENTS.md), [`frontend/AGENTS.md`](frontend/AGENTS.md), plus [ARCHITECTURE.md](ARCHITECTURE.md), [ENVIRONMENT.md](ENVIRONMENT.md), [DEVELOPMENT.md](DEVELOPMENT.md).

## Architecture

```
Client ──▶ Router ──▶ Auth middleware ──▶ Handler ──▶ Scheduler ──▶ Converter ──▶ Provider ──▶ Upstream
                                            │                                        ▲
                                            └──▶ Metrics / Request log / Quota       │
                                                (recorded during/after the call) ◀──┘
```

**Request flow**: parse request → `ChannelScheduler.SelectChannel()` → converter translates to the upstream format (`internal/converters/`) → provider forwards upstream and streams back (`internal/providers/`) → response converted back to client format → metrics/logs/quota recorded.

**Four independent channel pools**, each with its own channel CRUD (`/api/{,responses/,gemini/,chat/}channels`), metrics, and load-balance settings:


| Client endpoint                                        | Pool                     | Handler                        |
| ------------------------------------------------------ | ------------------------ | ------------------------------ |
| `POST /v1/messages`                                    | Messages (Claude format) | `handlers/proxy.go`            |
| `POST /v1/responses` + `GET /v1/responses` (WebSocket) | Responses (Codex format) | `handlers/responses*.go`       |
| `POST /v1/gemini/*`, `/v1beta`, `/v1alpha`             | Gemini passthrough       | `handlers/gemini.go`           |
| `POST /v1/chat/completions`                            | Chat (OpenAI format)     | `handlers/chat_completions.go` |

Any pool can serve any upstream `serviceType`: `claude`, `openai`, `openaiold`, `gemini`, `responses` (factory in `providers/provider.go`; conversion matrix in `converters/factory.go`). Composite channels fan out to target channels at selection time (`resolveCompositeChannel` in the scheduler).

**Two separate auth layers**:

- *Proxy/integration endpoints* (`/v1*`, key-only integrations): `x-api-key` header matching `PROXY_ACCESS_KEY` or a per-user CC-Bridge API key (`internal/apikey/`).
- *Web portal* (`/api/auth/*`, admin/config APIs): username/password session cookies (`internal/webauth/`), bootstrapped via `CC_BRIDGE_ADMIN_USERNAME`/`CC_BRIDGE_ADMIN_PASSWORD`; mutating portal routes require CSRF (`middleware.RequireCSRF`). Admins manage users/roles; normal users are scoped to their own key pool and their keys' logs/reports.

**Scheduler** (`internal/scheduler/channel_scheduler.go`): priority order → trace affinity (sticky user→channel) → circuit breaker (≥50% failures in a 10-request window suspends a channel; disabled when failover mode is enabled) → fallback rotation. Channel status/promotion/suspension feed back through the same selection path.

**Persistence** (`internal/database/`): all runtime state lives in the DB. **This project runs on PostgreSQL** (`DATABASE_TYPE=postgresql` + `DB_*`/`DATABASE_URL`); SQLite is a legacy fallback from the early versions and what the tests use, so never write SQLite-only SQL (`?` placeholders are a syntax error on PostgreSQL) — see [`backend-go/AGENTS.md`](backend-go/AGENTS.md) § DATABASE. Migrations apply automatically at startup; `cmd/dbmigrate` is a standalone migration CLI. Request logs, quotas, pricing, users, sessions, forward-proxy state are all DB-backed.

**Config**: `.config/config.json` hot-reloads via fsnotify (`internal/config/`) without restart; `ENV_FILE` changes require restart. Static JSON files (`config.json`, `model-aliases.json`, `ratelimit.json`) hold configuration, never runtime state.

**Streaming**: SSE everywhere except the Responses WebSocket variant. Claude streams use `event:`/`data:` frames, OpenAI uses `data:` + `[DONE]`, Gemini is chunked JSON. Flush per chunk (`c.Writer.Flush()`).

## Key APIs


| Endpoint                                                                                 | Purpose                                            |
| ---------------------------------------------------------------------------------------- | -------------------------------------------------- |
| `/v1/messages`                                                                           | Claude Messages API proxy                          |
| `/v1/responses`                                                                          | Codex Responses API proxy (POST) + WebSocket (GET) |
| `/v1/gemini/*`, `/v1beta/*`, `/v1alpha/*`                                                | Gemini API proxy                                   |
| `/v1/chat/completions`                                                                   | OpenAI Chat API proxy                              |
| `/api/channels`, `/api/responses/channels`, `/api/gemini/channels`, `/api/chat/channels` | Per-pool channel CRUD                              |
| `/api/ping/:id`                                                                          | Channel health check                               |
| `/api/users/*`                                                                           | Portal user management                             |
| `/api/auth/login`                                                                        | Portal session login                               |
| `/admin/config/reload`                                                                   | Manual config reload (API-key auth)                |
| `/health`                                                                                | Service health (public)                            |

## Important Rules

- **No git ops**: Don't commit/push without explicit request
- **Version updates**: On commit, update `VERSION` + `frontend/package.json` (or `make sync-version`) + `CHANGELOG.md`
- **Config hot-reload**: `backend-go/.config/config.json` auto-reloads
- **Minimal changes**: Only modify what's necessary; avoid scope creep
- **Test before commit**: Run `make test` (backend) and `bun run type-check` (frontend); run `bun test` if touching tested components
- **Authentication**: Two separate auth systems — `x-api-key` for proxy endpoints (`/v1*`) and integration APIs; username/password sessions for Web portal (`/api/auth/*`). `PROXY_ACCESS_KEY` does NOT log into the portal. Portal bootstrap uses `CC_BRIDGE_ADMIN_USERNAME`/`CC_BRIDGE_ADMIN_PASSWORD`
- **Persistence**:
  - ✅ **Use DB for ALL runtime state** (channels, quota, logs, forward proxy state, etc.)
  - ✅ DB access via `requestLogManager.GetDB()` or config manager
  - ✅ Store in `settings` table with appropriate category
  - ❌ **NEVER use JSON files for runtime state/metrics**
  - ✅ JSON files ONLY for static config (config.json, model-aliases.json, ratelimit.json)
- **Backend style**: No business logic in `main.go`; no global state — pass managers as parameters; wrap errors with `%w`; table-driven tests with `t.Run()`, `gin.SetMode(gin.TestMode)` + `httptest`
- **Frontend style**: Composition API with `<script setup>` only; Vuetify 3 + Tailwind utilities; Prettier: no semicolons, single quotes, no trailing commas, width 120; English-only UI — user-facing copy goes in `frontend/src/locales/en.ts`

## Debugging Guide


| Issue                | Check                                                                                                |
| -------------------- | ---------------------------------------------------------------------------------------------------- |
| Config not reloading | Check file watcher logs; manually POST`/admin/config/reload`                                         |
| Proxy auth failing   | Verify`x-api-key` matches `PROXY_ACCESS_KEY` or a valid API key                                      |
| Portal login failing | Check portal credentials/user active state (separate from`PROXY_ACCESS_KEY`)                         |
| Channel not selected | Check channel status, promotion, suspension, circuit breaker state (`/api/channels/scheduler/stats`) |
| Stream disconnects   | Check upstream timeout settings and client keep-alive                                                |
| Protocol mismatch    | Verify`serviceType` matches upstream API format                                                      |
| DB issues            | Check`DATABASE_TYPE`/`DB_*` env vars; test migrations on a disposable copy before prod upgrades      |

## Implementation Plan Workflow

For non-trivial tasks, create a plan file before coding:

### File Naming Format

```
docs/yyyyMMdd-NN - [plan name].md
```

- `yyyyMMdd`: Date (e.g., 20260105)
- `NN`: Daily sequence, zero-padded (01, 02, 03...)
- Example: `docs/20260105-01 - Add quota management.md`

### Plan Template

```markdown
# [Plan Name]

## Background
[Why this change is needed]

## Approach
[High-level solution]

## Steps
- [ ] Step 1: Description
- [ ] Step 2: Description
- [ ] Step 3: Description

## Commits
[Added after each commit]
- `abc1234` - Step 1 complete
```

### Workflow

1. **Create plan**: Before starting implementation
2. **Update after each step**: Mark `[x]` immediately when step is done
3. **Record commits**: Add commit hash after each commit
4. **Final review**: Verify all steps completed before closing
