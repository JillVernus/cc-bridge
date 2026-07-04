# Environment Variables

CC-Bridge is configured through environment variables and `.config/config.json`. Environment changes require a restart. Config file changes can hot-reload when supported by the manager.

## Required

| Variable | Description | Default |
|---|---|---|
| `PROXY_ACCESS_KEY` | Access key for the admin UI and proxy APIs. | Required |
| `CC_BRIDGE_ADMIN_PASSWORD` | Initial web portal admin password. Must be set for first startup when no admin user exists. | Required for first startup |

## Common Settings

| Variable | Description | Default |
|---|---|---|
| `PORT` | HTTP server port. | `3000` |
| `ENV` | `development` or `production`. | `development` |
| `ENABLE_WEB_UI` | Enables the embedded web UI. | `true` |
| `CC_BRIDGE_ADMIN_USERNAME` | Initial web portal admin username. Whitespace is trimmed. | Empty |
| `CC_BRIDGE_ADMIN_RESET` | Resets the bootstrap admin password from `CC_BRIDGE_ADMIN_PASSWORD` when set to `true`. | `false` |
| `LOG_LEVEL` | `error`, `warn`, `info`, or `debug`. | `info` |
| `REQUEST_LOG_ENABLED` | Enables request logging. | `true` |
| `CORS_ORIGIN` | Allowed CORS origin in production. | Empty |
| `HEALTH_CHECK_PATH` | Public health check path. | `/health` |

## Security Notes

Use `ENV=production` for deployments. Set a strong `PROXY_ACCESS_KEY`, configure trusted proxies explicitly, and avoid legacy URL-path API key endpoints unless temporary compatibility requires them.

For web portal authentication, set `CC_BRIDGE_ADMIN_PASSWORD` before the first startup when no admin user exists. Keep `CC_BRIDGE_ADMIN_RESET=false` during normal operation; set it to `true` only when intentionally resetting the bootstrap admin password.
