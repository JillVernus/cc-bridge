# Backend Development Guide

Keep backend work focused and testable.

## Commands

```bash
cd backend-go
go test ./...
make fmt
make build
```

## Guidelines

- Keep business logic out of `main.go` when adding new features.
- Prefer typed helpers and package-local functions over broad abstractions.
- Keep runtime state in the database.
- Use table-driven tests for converters, handlers, config, and scheduler behavior.
