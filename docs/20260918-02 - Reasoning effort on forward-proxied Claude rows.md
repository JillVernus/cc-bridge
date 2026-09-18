# Reasoning effort on forward-proxied Claude rows

## Background

The request log renders a reasoning-effort badge next to the model, but only Codex traffic ever
fills the field in: `ReasoningEffort` is set in exactly one place on the capture path
(`ws_capture.go:101`, from a `response.create` frame's `reasoning.effort`). Claude rows captured by
the forward proxy always have it empty, so the badge never appears for them.

Confirmed against live captured traffic (`/api/logs/:id/debug` on the deployment, 2026-09-18):
Claude Code 2.1.272 negotiates `effort-2025-11-24` in its `Anthropic-Beta` header and sends

```json
{"model":"claude-opus-5","max_tokens":64000,
 "thinking":{"type":"adaptive","display":"updates"},
 "output_config":{"effort":"high"}}
```

So the effort is a first-class field on the request — `output_config.effort` — and does not have to
be inferred. Older clients predating that beta express the same intent as a thinking budget
(`thinking.budget_tokens`), which is what `convertReasoningEffortToThinking` in
`converters/chat_to_claude.go:65` already maps in the opposite direction.

The HTTP capture path also drops the effort for Codex traffic — `createInterceptedPendingLog`
never reads `reasoning.effort`, only the WebSocket tracker does — so a Codex turn captured over
HTTP has the same blank badge for the same reason.

## Approach

Extract the effort from the captured request body when the pending row is created, keyed off the
log type the path already detects:

- `claude`: `output_config.effort`, falling back to a bucket derived from `thinking.budget_tokens`
  (`>= 20000` high, `>= 10000` medium, anything above zero low — the inverse of this repo's own
  effort → budget table), and nothing at all for `thinking.type == "disabled"`
- `responses`: `reasoning.effort`, closing the HTTP-path gap above
- `openai`: `reasoning_effort`, the same field under its Chat Completions name

Stored lowercased and capped at 32 characters, matching what the hook-ingest handler already
accepts, but *not* whitelisted: Anthropic adds effort values over time and a whitelist would
silently drop a new one, while the frontend already styles unrecognised values with
`effort-neutral`. The value is client-supplied, like `model` beside it, and carries the same trust.

The completion record deliberately does not set the field — `Manager.Update` does not write
`reasoning_effort`, so the value the pending row captured survives the turn.

No frontend change: the badge is `v-if="item.reasoningEffort"` with no type gate, and `low`,
`medium` and `high` already have styles.

## Steps

- [x] Step 1: Add `extractInterceptedReasoningEffort()` + the Claude budget fallback, and set the
      field in `createInterceptedPendingLog`
- [x] Step 2: Route the WebSocket tracker's existing extraction through the same normalizer so both
      transports agree and neither writes an unbounded string
- [x] Step 3: Tests — the real captured body shape, budget buckets, disabled thinking, the
      Codex/OpenAI paths, and the WS tracker
- [x] Step 4: `make test`, `bun run type-check`

`TestGetActiveSessions_UsesAPIKeyScope` (`internal/requestlog`) still fails, as it does at HEAD
without this change — pre-existing, unrelated.

## Out of scope

- Gemini's `generationConfig.thinkingConfig.thinkingBudget` — no Gemini traffic on this deployment
  to verify against, and no badge has ever been asked for there.
- The non-forward-proxy `/v1/messages` handler, which also never records an effort. Same extraction
  would work; it is a separate path with its own tests and is not what this change is about.

## Commits

- `f2fc305` - All steps complete (v1.5.100)
