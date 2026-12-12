# CC-Bridge

[![Latest tag](https://img.shields.io/github/v/tag/JillVernus/cc-bridge)](https://github.com/JillVernus/cc-bridge/tags)
[![License: MIT](https://img.shields.io/badge/License-MIT-yellow.svg)](LICENSE)
[![Docker Image](https://img.shields.io/badge/ghcr.io-jillvernus%2Fcc--bridge-blue?logo=docker)](https://github.com/JillVernus/cc-bridge/pkgs/container/cc-bridge)

**One self-hosted AI proxy and audit gateway for your clients, providers, and usage.**

CC-Bridge brings Claude Messages, OpenAI Responses, Gemini, and Chat Completions behind one service—combining multi-provider proxying with full request, payload, cost, and native-client traffic auditing in an embedded web UI.

Built with Go and Vue 3. Run it as a Docker container or a single binary with the frontend included.

## Why CC-Bridge?

- **Multi-protocol AI proxy.** Provider adapters and protocol converters bridge supported Claude, OpenAI, and Gemini request/response formats, including streaming, WebSockets, and tool calls.
- **Resilient upstream routing.** Configure priority, failover, round-robin or random scheduling, composite channels, model mappings, quotas, circuit breakers, trace affinity, and concurrency limits.
- **Request & payload audit.** Live SSE request logs record latency, TPS, provider/channel and user/key attribution, and token/cache breakdowns, with optional parsed request/response debug body inspection and configurable retention.
- **Native client audit (Forward proxy).** A separate TLS-intercepting forward proxy captures supported Claude Code and Codex traffic without protocol conversion—recording SSE/WebSocket exchanges, discovered endpoints, and subscription quota readings into the same audit logs.
- **Access control, cost & credit audit.** Portal users, scoped API keys, endpoint/model/channel permissions, configurable model pricing, usage/cost reports, credit grant/debit ledgers, and invoice settings support shared deployments.
- **Self-hosted storage & control.** PostgreSQL-backed runtime state, configurable debug-log retention and archiving, and backup/restore tools are part of the service.

Protocol conversion depends on the selected upstream and its supported features. Use a matching upstream protocol when you need provider-specific behavior preserved.

## Quick start: Docker Compose + PostgreSQL

You need Docker with Compose v2, Git, and OpenSSL. The PostgreSQL Compose file is the recommended starting point; the database does not publish a host port.

### 1. Get the project and create local credentials

```bash
git clone https://github.com/JillVernus/cc-bridge.git
cd cc-bridge

(
  umask 077
  set -C
  cat > .env <<EOF
PROXY_ACCESS_KEY=$(openssl rand -hex 32)
CC_BRIDGE_ADMIN_USERNAME=admin
CC_BRIDGE_ADMIN_PASSWORD=$(openssl rand -hex 24)
DB_PASSWORD=$(openssl rand -hex 24)
EOF
)
```

The block refuses to overwrite an existing `.env`. If you already have one, update it instead. Keep this file private; it is ignored by Git.

**On a remote host:** before starting, change the app's port mapping in `docker-compose.postgres.yml` from `3000:3000` to `127.0.0.1:3000:3000` and put an HTTPS reverse proxy in front of it. The sample mapping otherwise listens on all host interfaces. Configure `TRUSTED_PROXIES` for your reverse proxy, passing the variable through the Compose service's `environment` section.

### 2. Start the service

```bash
docker compose -f docker-compose.postgres.yml up -d
curl --fail http://localhost:3000/health
```

Open [http://localhost:3000](http://localhost:3000) and sign in as `admin` with the password saved in `.env`.

The stack stores PostgreSQL data in a named volume and mounts `.config/` and `logs/` locally. Keep these when upgrading. Images are built for `linux/amd64` and `linux/arm64`; the sample uses `latest`. Pin an available version tag from the [container package](https://github.com/JillVernus/cc-bridge/pkgs/container/cc-bridge) for a controlled deployment.

### 3. Add an upstream and connect a client

1. In the web UI, add a channel under the API family your client uses. Choose its provider type, base URL, upstream credentials, and model mappings.
2. Create a CC-Bridge API key with the permissions the client needs. `PROXY_ACCESS_KEY` also works for proxy requests; it is separate from the portal login.
3. Point the client at the corresponding endpoint below, using the **CC-Bridge key**, not the upstream provider key.
4. Send a request and open **Logs** to inspect its route and usage.

Normal portal users need a positive credit balance to spend; admins can grant credits. The admin account is not subject to that balance check.

## API endpoints

| Client protocol | Endpoint |
| --- | --- |
| Claude Messages | `POST /v1/messages` |
| OpenAI Responses | `POST /v1/responses` |
| Responses WebSocket | `GET /v1/responses` with a WebSocket upgrade |
| OpenAI Chat Completions | `POST /v1/chat/completions` |
| Gemini | `POST /v1beta/models/{model}:generateContent` or `:streamGenerateContent` |

Gemini also accepts the `/v1/models/`, `/v1alpha/models/`, and `/v1/gemini/models/` paths. OpenAI-compatible clients generally use `http://localhost:3000/v1` as their base URL; Messages clients use `http://localhost:3000`.

Proxy requests accept `Authorization: Bearer <key>` or `x-api-key: <key>`. The web portal uses a separate username/password session.

### Try a request

Set `CC_BRIDGE_API_KEY` to a key created in the portal. Replace the model names below with names configured on your channels.

```bash
export CC_BRIDGE_API_KEY='paste-your-cc-bridge-key'
```

**Claude Messages**

```bash
curl http://localhost:3000/v1/messages \
  -H "x-api-key: $CC_BRIDGE_API_KEY" \
  -H 'Content-Type: application/json' \
  -d '{
    "model": "your-claude-model",
    "max_tokens": 256,
    "messages": [{"role": "user", "content": "Hello!"}]
  }'
```

**OpenAI Responses**

```bash
curl http://localhost:3000/v1/responses \
  -H "Authorization: Bearer $CC_BRIDGE_API_KEY" \
  -H 'Content-Type: application/json' \
  -d '{
    "model": "your-responses-model",
    "input": "Hello!"
  }'
```

**Chat Completions**

```bash
curl http://localhost:3000/v1/chat/completions \
  -H "Authorization: Bearer $CC_BRIDGE_API_KEY" \
  -H 'Content-Type: application/json' \
  -d '{
    "model": "your-chat-model",
    "messages": [{"role": "user", "content": "Hello!"}]
  }'
```

Add `"stream": true` to these request bodies for SSE streaming and use `curl -N` to display it as it arrives. Responses continuation behavior depends on the upstream protocol and channel; do not assume response IDs work across different providers.

## Audit, observability, and billing

Beyond proxying, CC-Bridge provides an integrated audit trail across gateway requests and intercepted native-client traffic:

- **Live request & debug payload audit:** View real-time request logs (via SSE) with status, latency, TPS, channel/provider attribution, user/API-key attribution, reasoning effort, and input/output/cache token breakdowns. When debug logging is enabled, inspect parsed request and response bodies in the UI with configurable retention, archiving, and cleanup.
- **Usage & cost reporting:** Aggregate request volume, token usage, and estimated cost by user, API key, channel, and model using configurable model pricing (including context-window and priority/service-tier pricing).
- **Credit ledger & invoicing:** Track per-user credit grants and per-request debits with token/cost breakdowns in **Credit History**, and configure invoice branding and customer billing metadata in the web UI.
- **Routing feedback loop:** Recorded request outcomes feed the channel scheduler's suspension and circuit-breaker checks so failing upstreams are automatically deprioritized.

## Forward proxy: audit native client traffic

The forward proxy is a **separate ingress**, not another protocol-conversion endpoint. A client configured with `HTTPS_PROXY` continues speaking its native protocol to the upstream. For configured interception domains, CC-Bridge decrypts traffic using its generated CA and records supported exchanges—including SSE streams, WebSocket frames, endpoint discovery entries, and subscription quota readings—into the same request logs as gateway traffic.

- Clients must trust the generated CA for HTTPS interception. Protect the CA private key and install the CA only on clients you control.
- The default proxy port is `3001`. **It has no client authentication.** Keep it on a trusted interface/network or behind a firewall; do not publish it as an open internet proxy.
- The supplied Compose files publish only the gateway's port `3000`, not the forward-proxy port.
- Subscription quota displays reflect observed upstream traffic; idle clients may show older readings.
- In the UI, **Forwarding** closes or opens the listener. **Intercept** controls decryption, not access: turning interception off still permits blind tunneling.

See [ENVIRONMENT.md](ENVIRONMENT.md#forward-proxy) for listener and destination-policy settings. Configure clients only for traffic and accounts you are authorized to inspect.

## Configuration and data

Use the web UI for channel configuration, model aliases, pricing, access keys, and log settings. The database is authoritative for runtime state; `.config/config.json` is a local configuration mirror, not a substitute for a database backup.

| Setting | Purpose |
| --- | --- |
| `PROXY_ACCESS_KEY` | Gateway/integration access key; use a random value of at least 16 characters. |
| `CC_BRIDGE_ADMIN_USERNAME` / `CC_BRIDGE_ADMIN_PASSWORD` | Create the initial portal admin on first startup. |
| `CC_BRIDGE_ADMIN_RESET` | Intentionally reset the bootstrap admin password; leave `false` normally. |
| `ENV` | Use `production` for deployed web portals. |
| `STORAGE_BACKEND` | Set to `database` for database-backed configuration; already set by the PostgreSQL Compose file. |
| `DB_PASSWORD` | Required by the PostgreSQL Compose sample. Use a URL-safe value, such as the hexadecimal password generated above. |
| `DATABASE_TYPE` / `DATABASE_URL` | Select/connect the database; already set by the PostgreSQL Compose file. |
| `FORWARD_PROXY_ENABLED` | Disable the separate proxy entirely with `false`. |

Environment changes require a restart. Supported configuration changes made through the UI apply without restarting. When adding an environment setting to a Compose deployment, pass it through the service's `environment` section; putting an unused variable in `.env` alone does not pass it to the container.

The basic [docker-compose.yml](docker-compose.yml) retains the legacy SQLite fallback for local evaluation. Do not switch an existing deployment between storage backends without migrating its data.

The container ships a fictional demo invoice template, logo, and stamp, marked for testing only. For real invoicing, supply your own private template directory through `INVOICE_TEMPLATE_DIR`. Keep private inputs under `.config/` or `invoice_template/`, which are excluded from Git and the public Docker build context.

### Before sharing a deployment

- Use HTTPS, strong credentials, and explicit reverse-proxy trust. Do not use insecure development overrides on a public service.
- Give clients their own scoped API keys rather than distributing the shared proxy access key.
- Debug logs can contain full prompts, responses, tool output, and other sensitive content. Choose retention deliberately and limit access to the database, logs, backups, and debug exports.
- Back up the database and local configuration before upgrades. Migrations run automatically at startup; test upgrades against a disposable database copy first.
- Keep `.env`, `.config/`, logs, certificates/private keys, OAuth exports, and private invoice templates out of Git and support attachments.

### Upgrading and troubleshooting

For an existing PostgreSQL volume, set `DB_PASSWORD` to the **current** password of the `ccbridge` role before running Compose. Changing the environment variable alone does not change the database password. If you used the old default, rotate it in PostgreSQL and update the deployment together.

For the published image, after backing up and reviewing the [changelog](CHANGELOG.md):

```bash
docker compose -f docker-compose.postgres.yml pull
docker compose -f docker-compose.postgres.yml up -d
docker compose -f docker-compose.postgres.yml logs --tail=100 cc-bridge
```

| Symptom | Check |
| --- | --- |
| Portal login fails | Use the portal username/password, not an API key; check that the user is active. |
| Gateway returns an auth/permission error | Check the CC-Bridge key, its owner status, endpoint/model/channel permissions, and available credits. |
| No channel serves a model | Check the relevant API pool, upstream credentials, model mappings, quota/cooldown state, and Logs. |
| Startup fails | Read the Compose logs; confirm bootstrap credentials, a non-placeholder access key, and database connectivity. |
| Native client rejects intercepted TLS | Install the forward proxy's CA in the trust store used by that client. |

Do not delete `.config/` or database volumes as a troubleshooting shortcut: they contain persistent state.

## Build and contribute

To build your own image locally from the repository root, run `docker build -t cc-bridge:local .`. This uses the checked-out `VERSION` and does not require a GitHub release. The sample Compose file uses the published image; see [local builds](DEVELOPMENT.md#local-docker-image) to use your own.

The source build requires **Go 1.27.5+**, **Bun**, and **Make**. From the repository root:

```bash
cd frontend && bun install && cd ..
make build
```

The output is `dist/cc-bridge`, with the web UI embedded. Configure its environment and database before running it. For local development, tests, and vulnerability checks, see [DEVELOPMENT.md](DEVELOPMENT.md).

Bug reports and focused pull requests are welcome. Include the version, client/protocol, reproduction steps, and relevant **sanitized** logs. Remove keys, OAuth tokens, prompts, and personal data before posting. See [CONTRIBUTING.md](CONTRIBUTING.md) for the workflow.

## Documentation

- [Environment variables and deployment settings](ENVIRONMENT.md)
- [Architecture and data flow](ARCHITECTURE.md)
- [Development guide](DEVELOPMENT.md)
- [Contributing](CONTRIBUTING.md)
- [Reporting security issues privately](SECURITY.md)
- [Changelog](CHANGELOG.md)
- [Release process](RELEASE.md)

## License and acknowledgments

CC-Bridge is an independently maintained fork of [BenedictKing/claude-proxy v2.0.44](https://github.com/BenedictKing/claude-proxy/tree/v2.0.44), distributed under the [MIT License](LICENSE). The upstream copyright notice is retained.

Claude, OpenAI, Gemini, and other provider names belong to their respective owners. CC-Bridge is a community project, not an official provider service.
