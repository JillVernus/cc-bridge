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

## Security Notes

Use `ENV=production` for deployments. Set a strong `PROXY_ACCESS_KEY`, configure trusted proxies explicitly, and avoid legacy URL-path API key endpoints unless temporary compatibility requires them.

For web portal authentication, set both `CC_BRIDGE_ADMIN_USERNAME` and `CC_BRIDGE_ADMIN_PASSWORD` before the first startup when no admin user exists. Existing API keys/request logs are backfilled to that admin during migration. Keep `CC_BRIDGE_ADMIN_RESET=false` during normal operation; set it to `true` only when intentionally resetting the bootstrap admin password.

Portal roles:

- `admin`: full Web UI administration, user management, all API-key pools, all/admin Logs and Report scope toggle, and channel details.
- `user`: own API-key pool only, plus Logs and Report data scoped to requests made by owned keys. Channel/provider details are hidden.

Database migrations run automatically for SQLite and PostgreSQL at startup, including the web-auth user/session tables and API-key ownership backfill. For PostgreSQL production deployments, run the new version against a disposable copy or staging database before upgrading production.
