# Development

This document summarizes the local development flow for CC-Bridge.

## Requirements

- Go 1.22+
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

`PROXY_ACCESS_KEY` protects the admin UI and proxy endpoints. Do not use the default key outside local development.

## Frontend

The frontend is English-only. User-facing copy should be added to `frontend/src/locales/en.ts` unless the component already has a narrowly scoped literal.

## Backend

Backend changes should preserve provider boundaries, avoid global state, and keep runtime state in the configured database.
