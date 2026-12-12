# Environment Variables

CC-Bridge is configured through environment variables and `.config/config.json`. Environment changes require a restart. Config file changes can hot-reload when supported by the manager.

## Required

| Variable | Description | Default |
|---|---|---|
| `PROXY_ACCESS_KEY` | Access key for proxy APIs and API-key-only integration endpoints. Does not log into the web portal. | Required |
| `CC_BRIDGE_ADMIN_PASSWORD` | Initial web portal admin password. Must be set for first startup when no admin user exists. | Required for first startup |

## Common Settings

| Variable | Description | Default |
|---|---|---|
| `PORT` | HTTP server port. | `3000` |
| `ENV` | `development` or `production`. | `development` |
| `ENABLE_WEB_UI` | Enables the embedded web UI. | `true` |
| `CC_BRIDGE_ADMIN_USERNAME` | Initial web portal admin username. Must be set for first startup when no admin user exists. Whitespace is trimmed. | Required for first startup |
| `CC_BRIDGE_ADMIN_RESET` | Resets the bootstrap admin password from `CC_BRIDGE_ADMIN_PASSWORD` when set to `true`. | `false` |
| `LOG_LEVEL` | `error`, `warn`, `info`, or `debug`. | `info` |
| `REQUEST_LOG_ENABLED` | Enables request logging. | `true` |
| `CORS_ORIGIN` | Allowed CORS origin in production. | Empty |
| `HEALTH_CHECK_PATH` | Public health check path. | `/health` |

## Forward Proxy

| Variable | Description | Default |
|---|---|---|
| `FORWARD_PROXY_ENABLED` | Whether the forward proxy exists at all. `false` means it is never created and no port is bound; the web UI can then show nothing to configure and cannot switch it on. | `true` |
| `FORWARD_PROXY_PORT` | Forward proxy port. | `3001` |
| `FORWARD_PROXY_BIND` | Listener bind address. | `0.0.0.0` |
| `FORWARD_PROXY_INTERCEPT_DOMAINS` | Comma-separated domains to MITM-intercept. | `api.anthropic.com` |
| `FORWARD_PROXY_CERT_DIR` | Directory for the generated CA and leaf certificates. | `.config/certs` |
| `FORWARD_PROXY_ALLOW_PRIVATE_DESTINATIONS` | Allows relaying to loopback, RFC1918, link-local, and CGNAT addresses. Leave `false` unless a deployment genuinely proxies to an internal host. | `false` |

Two switches in the web UI sit below these, both persisted in `.config/forward-proxy.json` (alongside intercept domains and domain aliases) and unaffected by a restart:

- **Forwarding** is the master switch. Off closes the listener and every connection through it, so the port is no longer bound and nothing can connect. It is the runtime equivalent of `FORWARD_PROXY_ENABLED=false`, without the restart.
- **Intercept** decides only whether traffic to a domain in the intercept list is MITM-decrypted for request logging. With it off the proxy still relays everything as blind tunnels — this is not a way to stop forwarding.

Subscription quota snapshots and account labels are stored separately in the shared database `settings` table.

## Debug Log Archiving & Invoicing

| Variable | Description | Default |
|---|---|---|
| `ARCHIVE_DATABASE_URL` | Optional dedicated PostgreSQL connection string for archiving selected users'/API keys' debug logs. Empty disables archiving. | Empty |
| `ARCHIVE_INTERVAL_SECONDS` | Background archive worker poll interval in seconds (`> 0`). | `300` |
| `ARCHIVE_BATCH_SIZE` | Maximum debug log rows archived per batch (`1`–`1000`). | `200` |
| `ARCHIVE_MAX_BATCHES_PER_PASS` | Maximum batches processed per archive worker pass (`> 0`). | `20` |
| `ARCHIVE_PASS_BYTE_BUDGET_MB` | Soft byte budget in MiB per archive pass (`> 0`). | `128` |
| `INVOICE_TEMPLATE_DIR` | Optional directory for a custom private HTML invoice template (`invoice-template.html` and `assets/`). Database-configured provider branding in the web UI takes precedence once configured. | Empty (falls back to `.config/invoice` if present, else bundled demo template) |

## Security Notes

Use `ENV=production` for deployments. Set a strong `PROXY_ACCESS_KEY`, configure trusted proxies explicitly, and avoid legacy URL-path API key endpoints unless temporary compatibility requires them.

`PROXY_ACCESS_KEY` has no default and must not be one of the repo's sample values (`your-proxy-access-key`, `your-super-strong-secret-key`, `changeme`, …): startup refuses them, since they are published here and would leave `/v1*` and `/admin/config/reload` open to anyone. The Compose files fail fast rather than substituting a default.

**The forward proxy has no client authentication.** Anything that can reach `FORWARD_PROXY_PORT` can relay through it, so treat that port as trusted-network-only — bind it to an interface only your clients can reach, or firewall it. Destinations on loopback, RFC1918, link-local (including the cloud metadata address `169.254.169.254`), and CGNAT are refused by default so the proxy cannot be used as a pivot into internal services; `FORWARD_PROXY_ALLOW_PRIVATE_DESTINATIONS=true` lifts that, and should only be set when the port itself is restricted.

Because there is no authentication, the only reliable way to deny access is for the port to be closed — which is what the Forwarding switch does, and why it closes the listener rather than answering requests with a refusal.

For web portal authentication, set both `CC_BRIDGE_ADMIN_USERNAME` and `CC_BRIDGE_ADMIN_PASSWORD` before the first startup when no admin user exists. Existing API keys/request logs are backfilled to that admin during migration. Keep `CC_BRIDGE_ADMIN_RESET=false` during normal operation; set it to `true` only when intentionally resetting the bootstrap admin password.

Portal roles:

- `admin`: full Web UI administration, user management, all API-key pools, all/admin Logs and Report scope toggle, and channel details.
- `user`: own API-key pool only, plus Logs and Report data scoped to requests made by owned keys. Channel/provider details are hidden, as is the response model — the model an upstream answered with, which after a channel's model mapping or a composite target override is the model cc-bridge routed to — along with the flag saying the cost was priced by it. A user sees the model they requested; an admin sees both, since the pair is how a mapping is diagnosed. Upstream error text is reduced to a status code for the same reason. Debug log bodies are not redacted: a user can still read the full request and response of their own call when debug logging is enabled, and the upstream's own reply names its model there.

Database migrations run automatically for SQLite and PostgreSQL at startup, including the web-auth user/session tables and API-key ownership backfill. For PostgreSQL production deployments, run the new version against a disposable copy or staging database before upgrading production.
