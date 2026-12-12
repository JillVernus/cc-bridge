# Development

This document summarizes the local development flow for CC-Bridge.

## Requirements

- Go 1.27.5+
- Bun
- Make
- PostgreSQL for the standard deployment; SQLite for isolated tests and legacy development

## Local Docker image

From the repository root, build a local image independently of GitHub Actions:

```bash
docker build -t cc-bridge:local .
```

The Dockerfile reads `VERSION` unless you supply a `VERSION` build argument. It builds the web UI, Go service and migration tool, and runs the Go vulnerability scan. No running database or deployment credentials are needed to build the image.

To use it with the PostgreSQL sample, keep the original Compose file and add an ignored `tmp/local-image.yml` override:

```yaml
services:
  cc-bridge:
    image: cc-bridge:local
    pull_policy: never
```

After setting up credentials as described in the [quick start](README.md#quick-start-docker-compose--postgresql), check the merged settings without printing secrets:

```bash
docker compose -f docker-compose.postgres.yml -f tmp/local-image.yml config --quiet
```

Use the same two files with `up -d` when ready. Keep the project name, volume names and mounts of an existing installation. A local image build alone never restarts a service.

## Common Commands

From the repository root:

```bash
(cd frontend && bun install --frozen-lockfile)
make build
(cd backend-go && go test ./...)
(cd frontend && bun run type-check && bun test)
make dev
```

## Go Vulnerability Checks

From the repository root, prepare the embedded frontend and scan the backend:

```bash
(cd frontend && bun install)
make embed-frontend
make -C backend-go vulncheck
```

The scan uses govulncheck v1.9.0 with the current advisory database. The embedded
frontend must exist because Go loads the main package during the scan. CI uses a
scan-only placeholder; release builds always use the actual frontend bundle.

Pull requests, pushes to main, and a weekly schedule run the scan. Docker release
builds also run it before publication, without cached build steps. Configure the
`govulncheck` check as required in repository rules to block merging on failures.

After upgrading, replace and restart deployed binaries or recreate containers;
updating the build toolchain alone does not patch running processes. A rollback
to an older binary restores its vulnerable dependencies.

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
