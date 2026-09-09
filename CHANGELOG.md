# Changelog

All notable changes to this project are documented here.

## Unreleased

## v1.5.80

- fix: show the actual channel used in the admin request-log table, preserving forward-proxy labels.
- fix: identify the client or upstream side and read/write operation for WebSocket disconnects; log client disconnects as 499 without penalizing upstream health, and upstream failures as 502.
- test: cover graceful and abrupt WebSocket disconnects from both sides and their request-log classification.

## v1.5.79

- feat: route Codex/Responses models to one assigned channel using exact, prefix, or default rules, without cross-channel failover.
- feat: add an admin-only routing editor and saved-rule preview with optional model overrides.
- fix: enforce resolved-channel permissions, OAuth authentication, and rate limits for Responses composites; serialize WebSocket client writes.
- Known limitation: HTTP model switches or routing edits during a conversation can move provider-owned continuation state to a different channel. Browser validation remains pending.

## Earlier changes

- fix: bake the permanent invoice template, logo, and stamp into the Docker image.
- fix: preserve a pending model redirection when saving a channel from the main save action.
- fix: use the configured latest User-Agent when fetching upstream models.
- fix: complete OpenAI-to-Claude streaming lifecycle and parallel tool-call conversion.
- feat: let portal users issue, retain, reopen, and print credit top-up invoices.
- fix: drop provider-specific encrypted content blocks when switching to Codex OAuth.
- feat: support GPT-5.6 max/ultra reasoning and cache-write accounting.
- feat: allow the web UI browser title to be customized with WEB_UI_TITLE.
- feat: add user credit balances with admin grants and request-cost debit history
- feat: add web portal user authentication and scoped API-key pools.
- Removed non-English UI language support and kept the frontend English-only.
- Removed non-English repository text from maintained first-party files.

## History

Earlier release history was consolidated during the English-only repository cleanup. Use git history for detailed older release notes.
