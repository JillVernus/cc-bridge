# Architecture and Design

CC-Bridge is a Go backend with an embedded Vue 3 administration UI. It proxies multiple AI provider protocols and audits gateway and intercepted native-client traffic through a single service, storing runtime state in the configured database.

## Structure

- `backend-go/`: Gin server, provider adapters, protocol converters, schedulers, middleware, config, pricing, quotas, and request logs.
- `frontend/`: Vue 3, Vuetify, Vite, and the web management UI.
- `docs/`: design notes, implementation plans, and issue writeups.
- `.config/`: local runtime configuration and database files.

## Backend

The backend exposes health checks, admin APIs, and proxy APIs for Claude Messages, OpenAI Responses, Gemini, and OpenAI Chat Completions. Provider and converter packages keep protocol-specific logic out of handlers where possible. The scheduler coordinates channel priority, health, failover, circuit-breaker state, quotas, and trace affinity.

The request-log manager also feeds scheduling. `main.go` registers it as the scheduler's suspension checker (`channelScheduler.SetSuspensionChecker(reqLogManager)`), so recorded request outcomes decide whether a channel is currently suspended. Logging is therefore not a passive sink — it is part of the routing decision, and changes to suspension bookkeeping affect which channel serves traffic.

## Forward Proxy

`internal/forwardproxy` is a second ingress, independent of the Gin router. It runs its own listener, accepts HTTP `CONNECT`, and — for destinations allowed by its policy — terminates TLS with a certificate minted by its self-signed CA so request and response bodies can be captured (`server.go` `handleConnect`, `interceptor.go` `handleMITMConnect`, `cert.go`). Traffic it cannot or should not inspect is passed through as a blind tunnel.

The point is auditing and observability of native AI clients: clients such as Claude Code, Codex, Gemini/Antigravity, and Devin CLI (Codeium) configured with `HTTPS_PROXY` keep talking their own protocols directly to the upstream, while the proxy captures the exchange — including SSE streams, WebSocket frames, and Connect RPC/protobuf chat streams (`codeium.go`) — into the same request log the `/v1` surfaces write to (`requestlog_capture.go`). It also performs endpoint discovery, attributes subscription accounts, and records upstream quota snapshots. No protocol conversion happens on this path.

Clients using this path do need to trust the proxy's CA; non-Node clients that do not read the system trust store will fail until it is installed.

## Frontend

The frontend is an English-only Vue application. It uses Vuetify for controls, ApexCharts for reporting, and API service helpers in `frontend/src/services/api.ts`. The Go binary embeds the production frontend assets.

## Runtime State

Runtime state belongs in the database (with an optional dedicated PostgreSQL database via `ARCHIVE_DATABASE_URL` for selective debug-log archiving). JSON files are reserved for static or node-local configuration such as `.config/config.json`, model aliases, and local forward-proxy listener/discovery state (`.config/forward-proxy.json`, `.config/forward-proxy-discovery.json`), while subscription quota snapshots and account labels are persisted in the shared database `settings` table.

Channel configuration is the exception to read carefully, because it lives in both places. The database copy is authoritative: `ConfigManager` holds a `DBConfigStorage` (`internal/config/db_storage.go`) and reconciles against it by revision on startup and on write (`config.go` `RefreshFromDBIfNewer`, `RefreshFromDBIfRevisionAhead`). `.config/config.json` is a local mirror that fsnotify watches for hot reload, not the source of truth. Editing the file by hand is not a reliable way to change channel state — a newer DB revision wins — and a channel edit made through the admin API lands in the database first.
