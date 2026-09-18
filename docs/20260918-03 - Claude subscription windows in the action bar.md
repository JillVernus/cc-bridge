# Claude subscription windows in the action bar

## Background

The action bar carries a usage chip per ChatGPT account — 5h and weekly availability, each with the
instant it resets — built from quota that forward-proxied Codex traffic happened to carry. Claude
traffic goes through the same proxy and gets no chip, even though Anthropic reports the same two
windows on every response.

Verified against live captured traffic on the deployment (2026-09-18), every `/v1/messages`
response carries:

```
Anthropic-Ratelimit-Unified-5h-Utilization: 0.55
Anthropic-Ratelimit-Unified-5h-Reset:       1789725000
Anthropic-Ratelimit-Unified-7d-Utilization: 0.64
Anthropic-Ratelimit-Unified-7d-Reset:       1789822800
Anthropic-Organization-Id:                  34e1f1a9-...
Anthropic-Workspace-Id:                     wrkspc_01MSD75s...
```

The numbers are live: across four hours of logs the 5h reset rolled 04:50 → 09:50 UTC (exactly
5.0h apart, on clean boundaries), the weekly reset held at 2026-09-19 13:00 UTC, and 5h utilization
climbed 0.19 → 0.29 → 0.55. `/v1/messages/count_tokens` responses carry the organization and
workspace but *no* rate-limit headers at all.

## Approach

Only what Anthropic actually reports and the user asked for: 5h and weekly percentage remaining,
plus both reset instants. The Claude-specific extras the headers also carry — fallback state,
overage status, the representative claim — are deliberately skipped, as is the Opus-specific weekly
window, which these headers do not contain at all.

**Windows are the same shape as Codex's**, so the two-window type is reused through a type alias
(`quota.SubscriptionWindows = quota.CodexQuotaInfo`) rather than duplicated. That keeps one JSON
shape, which in turn lets the frontend's existing `summarizeCodexUsage`, reset formatting and chip
markup render Claude with no new display logic. Two differences have to be handled:

- Anthropic reports **utilization as a 0..1 fraction**, so it is multiplied by 100 into the used
  percent the shape already stores.
- Anthropic reports **only the reset instant, not the window length**, so 300 and 10080 minutes are
  synthesized from the window each header names. Confirmed against observed reset spacing.

Identity keys on the **organization ID from the response**, not on a token: Claude Code's
`sk-ant-oat…` bearer is opaque, so unlike a ChatGPT JWT there is no plan, name or email to read.
That also means there is nothing to label an account with beyond the organization and workspace.

Reset instants render through the existing `formatCodexResetTarget`, which formats in the viewer's
local timezone — Singapore for this deployment's operator — rather than pinning a timezone that
would be wrong for every other viewer and would disagree with the Codex chip beside it.

## Steps

- [x] Step 1: `quota.ParseAnthropicQuotaHeaders` + the `SubscriptionWindows` alias, with tests over
      the real header block
- [x] Step 2: `forwardproxy/claude_quota.go` — per-organization snapshot store, persisted in
      settings under `forward_proxy_claude_quota`, mirroring the Codex store's merge/prune/load
- [x] Step 3: Observe on the intercepted response paths, beside the existing Codex header observer
- [x] Step 4: Serve the snapshots on the existing forward-proxy usage endpoint
- [x] Step 5: Frontend — a chip per Claude organization, reusing the Codex chip markup and helpers
- [x] Step 6: `make test`, `bun run type-check`, `bun test`

`TestGetActiveSessions_UsesAPIKeyScope` (`internal/requestlog`) still fails, as it does at HEAD
without this change — pre-existing, unrelated.

## Out of scope

- Fallback / overage / representative-claim headers, and the Opus weekly window (absent here).
- The forward-proxy settings card, which lists Codex accounts and their aliases; this is the action
  bar only.

## Commits

- `eaa7323` - All steps complete (v1.5.101)
