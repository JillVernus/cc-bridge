# CC-Bridge Go Backend

The Go backend serves the proxy APIs, admin APIs, health checks, and embedded frontend assets.

## Development

```bash
cd backend-go
make dev
make test
make build
```

## Main Areas

- `internal/handlers`: HTTP handlers.
- `internal/providers`: upstream provider adapters.
- `internal/converters`: protocol conversion.
- `internal/config`: config loading, persistence, and migration.
- `internal/scheduler`: channel selection and failover.
- `internal/requestlog`: request log storage and aggregation.

## Configuration

Copy `.env.example` to `.env`, set `PROXY_ACCESS_KEY`, and use the web UI or `.config/config.json` for channel configuration.
