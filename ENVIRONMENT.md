# Environment Variables

CC-Bridge is configured through environment variables and `.config/config.json`. Environment changes require a restart. Config file changes can hot-reload when supported by the manager.

## Required

| Variable | Description | Default |
|---|---|---|
| `PROXY_ACCESS_KEY` | Access key for the admin UI and proxy APIs. | Required |

## Common Settings

| Variable | Description | Default |
|---|---|---|
| `PORT` | HTTP server port. | `3000` |
| `ENV` | `development` or `production`. | `development` |
| `ENABLE_WEB_UI` | Enables the embedded web UI. | `true` |
| `LOG_LEVEL` | `error`, `warn`, `info`, or `debug`. | `info` |
| `REQUEST_LOG_ENABLED` | Enables request logging. | `true` |
| `CORS_ORIGIN` | Allowed CORS origin in production. | Empty |
| `HEALTH_CHECK_PATH` | Public health check path. | `/health` |

## Security Notes

Use `ENV=production` for deployments. Set a strong `PROXY_ACCESS_KEY`, configure trusted proxies explicitly, and avoid legacy URL-path API key endpoints unless temporary compatibility requires them.
