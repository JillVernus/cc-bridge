# Development

This document summarizes the local development flow for CC-Bridge.

## Requirements

- Go 1.25+
- Bun
- SQLite for local development

## Common Commands

```bash
make dev
make build
cd backend-go && go test ./...
cd frontend && bun run dev
cd frontend && bun run type-check
cd frontend && bun test
```

## Local Configuration

Copy the example environment file and set a strong access key:

```bash
cp backend-go/.env.example backend-go/.env
```

`PROXY_ACCESS_KEY` protects proxy endpoints and API-key-only integrations. The Web UI uses portal username/password auth, bootstrapped with `CC_BRIDGE_ADMIN_USERNAME` and `CC_BRIDGE_ADMIN_PASSWORD`.

## Frontend

The frontend is English-only. User-facing copy should be added to `frontend/src/locales/en.ts` unless the component already has a narrowly scoped literal.

## Backend

Backend changes should preserve provider boundaries, avoid global state, and keep runtime state in the configured database.
