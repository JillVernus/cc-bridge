# Codex/Responses model-to-channel routing

Status: implemented and reviewed for **v1.5.79**, using the reduced final scope approved 2026-09-09. This document was
rewritten to describe only that scope. Earlier revisions specified an ordered backup chain per
rule with automatic failover; **that scope is withdrawn** and its requirements must not drive
further work. Deployment and browser validation remain user-run steps; no live configuration was changed during implementation.

## Outcome

An admin can route different incoming Codex/Responses models to different configured Responses
channels. Each rule names **exactly one** channel. Different models may use different channels.
There is **no automatic cross-channel failover** for these rules.

Portal users cannot view or configure composites, or discover their internal routing.

## Routing contract

1. **One rule → one channel.** A rule has a single target. Backups do not exist.
2. **Matching:** exact match wins, then the longest matching prefix, then an explicitly
   configured fallback rule. Otherwise reject with a stable, non-sensitive error.
3. **No silent alternatives.** If the assigned channel is unavailable, denied by the caller's
   API-key permissions, rate-limited, or fails, return the appropriate sanitized error. Never
   try another channel, and never fall through to another top-level channel.
4. **A fallback rule is not a failure handler.** It only serves models that match no other rule.
   It is never used because a matched rule's channel failed.
5. **Optional model override** per rule; the incoming model is preserved when absent.
6. **Legacy and Claude behaviour is untouched.** Messages-pool composites and Responses records
   written before match types existed keep their historical "contains" matching, chain, and
   failover. Shared pre-existing failover machinery stays.
7. **Existing per-channel authentication and token refresh are reused as-is.** No new retry
   system.
8. **API-key ACLs still apply to the resolved target.** Permission to use a composite is not
   permission to reach the channel it routes to.

## Configuration

- Match type: exact or prefix, plus one optional fallback rule.
- Target: one existing, compatible Responses-pool channel (`responses` or `openai-oauth`).
- Optional target model override.
- Searchable model suggestions with free custom input; suggestions are convenience, never a
  validation allowlist.
- Unmatched models: reject by default; optionally one explicitly configured default route.
- Admin-only, behind the existing admin middleware and CSRF.
- **API payloads containing backup targets are rejected**, not silently ignored, so a client or
  an older UI cannot quietly configure something the router will not honour.

## Transport

- **HTTP** (single-active and multi-channel): resolve once, forward, and on failure return the
  error. Per-target RPM and OAuth targets are supported.
- **WebSocket**: route a new session from its first model-bearing request, then bind the session
  to that upstream for its lifetime. A later request on the same connection whose model routes to
  a different channel is rejected with a reconnect error rather than silently moved.
- Client writes on a WebSocket are serialized through a single writer, as gorilla requires.

## Continuation state — what is and is not guaranteed

Ordinary follow-ups work. A same-model follow-up through an unchanged rule set reaches the same
channel that served the previous turn, because routing is now a pure function of
(model, rule set) with no failover to perturb it.

**This is determinism, not enforced ownership.** Two transitions can still change the target
mid-conversation:

- the client switches model between turns, and the new model's rule names a different channel;
- an admin edits the rules between turns.

Where routing context exists, this is guarded:

| Context | Guard |
| --- | --- |
| WebSocket, established session | `responsesWebSocketRouteGuard` pins the connection to its bound upstream and rejects a frame whose model routes elsewhere (`composite_reconnect_required`). |
| HTTP | **None.** See below. |

**Concrete remaining limitation (HTTP).** CC-Bridge records no `response id → channel` provenance,
so on HTTP it cannot detect either transition. `session.SessionManager` maps
`responseID → sessionID`, not to a channel; it is in-memory, not key-scoped, and only populated
for `store`-enabled JSON responses — and Codex CLI uses `store:false`. Therefore, if a client
switches model mid-conversation or an admin re-points a rule mid-conversation, a
`previous_response_id` or `encrypted_content` minted by the old channel will be forwarded to the
new one, and the upstream will reject it. Closing this would require recording per-key
`response id → resolved channel` provenance at response time and consulting it at resolution
time. That is deliberately **not** built here, and no guarantee is claimed that the
implementation does not enforce.

## Verification checklist

- HTTP single-active, HTTP multi-channel, and WebSocket each route model A → channel A and
  model B → channel B.
- A matched target's failure never contacts another target, including no scheduler fall-through
  to other top-level channels.
- Backup configuration is rejected by validation.
- An ordinary same-model follow-up carrying `previous_response_id` / `encrypted_content` is
  forwarded normally.
- Resolved-target ACL enforcement, per-target RPM, OAuth targets.
- Routing preview, including its stale-response guard.
- Claude/Messages composite routing and failover unchanged; legacy Responses composites
  unchanged.

---

## What was removed when the scope was reduced

Backend:

- `config.ValidateResponsesCompositeChannel` now **rejects** `failoverTargets` on explicit
  Responses rules instead of validating them.
- `config.ResponsesCompositeChain` → `config.ResponsesCompositeTarget` (single ref).
  `config.ResolveResponsesCompositeMapping` deleted (no non-test callers).
- `scheduler.GetNextCompositeFailoverFiltered` deleted. The pre-existing
  `GetNextCompositeFailover` stays for Messages and legacy Responses composites.
- `scheduler.resolveCompositeChannel` walks a single target for explicit rules and returns the
  new terminal `scheduler.ErrCompositeTargetUnavailable` instead of letting selection fall
  through to unrelated channels.
- `handlers`: the `compositeChain` loop, `advanceCompositeTarget`, and
  `nextCompositeWebSocketTarget` are gone; each transport resolves once.
- `handlers`: `carriesProviderContinuationState`, `compositeContinuationUnsupported`,
  `compositeContinuationDetail`, `writeCompositeContinuationError`, and
  `finalizeResponsesContinuationLog` deleted — the blanket continuation rejection is not a
  normal operating policy.

Frontend:

- Backup-chain rows, add/remove/reorder backup controls, and their locale strings.
- Preview renders one resolved target instead of an ordered chain.

Tests: failover-chain, chain-exhaustion, and blanket-continuation-rejection tests deleted;
replaced by single-target routing, no-fall-through, backup-rejection, and normal-follow-up
tests.

## Verification performed

Backend: `go build ./...`, `go vet ./...`, `gofmt`, and the full `go test ./...` suite pass.
The new/rewritten tests cover every item in the checklist above, in both HTTP modes and on
the WebSocket.

Removals verified load-bearing: re-enabling the failover chain in
`resolveCompositeChannel` (restoring the appended failover targets and dropping the terminal
error) fails `TestSelectChannel_ResponsesCompositeDoesNotSubstituteUnavailableTarget`,
`TestSelectChannel_ResponsesCompositeIgnoresStaleBackupData`,
`TestResolveCompositeForModel_HonorsTargetFilter`, and
`TestCompositeWebSocketTargetFilterEnforcesChannelACL`.

Frontend: `bun run type-check`, `bun test` (92 pass), `bun run build`, and
`prettier --check` on the changed files all pass.

Known, pre-existing: under `go test -race` the composite WebSocket tests are flaky at
`-count=2` because `ConfigManager.loadConfig` (the fsnotify goroutine) writes into config
whose slices share backing arrays with a previously returned `GetConfig()` value. The
**pre-existing** WebSocket composite tests fail identically under the same conditions, so
this is not introduced here. At `-count=1` the suite is stable across repeated runs.

## Release

Included in v1.5.79. Targeted Go packages, frontend type-check, preview regression tests,
and whitespace checks were also rerun by Codex successfully. Browser validation is pending.
