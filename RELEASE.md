# Release Guide

Use this checklist for CC-Bridge releases.

1. Ensure the working tree only contains release changes.
2. Run backend and frontend verification.
3. Update `VERSION`.
4. Update `CHANGELOG.md`.
5. Build release artifacts.
6. Tag the release with `vX.Y.Z`.
7. Push the tag and publish the GitHub release after CI finishes.

## Verification

```bash
cd backend-go && go test ./...
cd frontend && bun run type-check && bun test && bun run build
make build
```
