# Contributing

Thanks for helping improve CC-Bridge. Keep changes focused, tested, and easy to review.

For security issues, follow [SECURITY.md](SECURITY.md) instead of opening a public bug report.

## Workflow

1. Create a branch for the change.
2. Make small, scoped commits.
3. Run the relevant frontend and backend checks.
4. Open a pull request with a short summary, test evidence, and screenshots for UI changes.

## Versioning

The project follows Semantic Versioning. Update `VERSION` for releases and keep `CHANGELOG.md` in conventional commit style.

## Code Style

- Go: use `gofmt`, check errors, wrap errors with context, and keep handlers thin.
- Vue: use `<script setup>`, typed props and emits, Vuetify components, and Prettier formatting.
- Database-backed runtime state should stay in the database, not ad hoc JSON files.

## Verification

Before submitting, run the checks that match your change:

```bash
(cd frontend && bun install --frozen-lockfile && bun run type-check && bun test)
make embed-frontend
(cd backend-go && go test ./...)
```
