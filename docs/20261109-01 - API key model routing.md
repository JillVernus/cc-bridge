# API key model routing

## Contract

An admin can assign a concrete upstream to an API key for an exact client model and API pool (Messages, Responses, Gemini, Chat). Assignments use stable channel IDs, persist in the database, survive secret rotation, and do not change Portal User or key permissions. An empty assignment list keeps existing behavior.

A matching assignment precedes enabled-channel selection, promotion and trace affinity, including when the assigned channel is disabled or is the only configured channel. Operational suspension/circuit-breaker behavior remains applicable. Existing error rules and failover thresholds govern upstream errors (the current legacy threshold migration creates same-upstream retry steps followed by failover); fallback goes to the normal enabled/allowed channel pool. Assignment configuration does not change on failover. A subsequent request tries the assigned channel again when operationally available.

Concurrency and RPM use the upstream's existing settings. A capacity rejection or queue timeout on the assigned channel returns an error, not a channel switch or breaker failure. Queue-enabled channels wait for release; queue-disabled channels reject immediately. No per-key queue configuration is added.

Responses WebSocket routing must wait for the first model-bearing frame. Once connected, provider state is connection-bound; a model requiring another route must reconnect, as with existing composite sessions. Never replay a partially delivered response on another upstream.

## Implementation plan

1. Add optional modelAssignments JSON to API key records, CRUD, authentication cache and rotation. Add migration 033; old binaries can ignore the nullable column on rollback. Validate exact unique pool/model pairs, concrete channel existence and key permissions at writes; enforce ACLs again at use. Keep assignments admin-managed.
2. Add request-scoped preferred selection to the scheduler, reuse existing failover loops and expand their attempt budget for a disabled primary. Force scheduler paths for matched assignments even with zero/one enabled channel. Keep unassigned requests unchanged. Complete transport-specific threshold and capacity handling.
3. Add an admin-only Model routing section to the existing key dialog, with pool, editable model, upstream (including disabled state), add/remove controls and a list summary. No wildcard precedence or new routing strategy.
4. Test storage/rotation/clearing and permissions; disabled primary, per-key and per-model isolation; threshold before/after fallback; concurrency wait/release/timeout without fallback; WebSocket initial routing and model-change guard. Run affected backend packages, frontend tests/type-check/build, PostgreSQL persistence checks on an isolated local test database, and inspect the actual UI with synthetic data.

## Deliberate choices

- Concrete channels rather than composites: the assignment identifies the cache-owning provider; existing composite rules remain available in the ordinary fallback pool.
- Exact client model, before upstream mapping: no wildcard ordering or alias ambiguity.
- Use upstream queue settings unchanged: admins enable its concurrency queue to wait; disabled queues still reject without moving an assigned request.
- Admin-only editing: matches existing channel/permission controls. No Portal User-level defaults, automatic balancing or credential pinning.
- Additive nullable JSON column instead of a new routing table: reuse the existing API key storage/cache lifecycle; each admin save replaces the small assignment list. Preserve existing data and permit binary rollback without dropping routing evidence.
- Request-scoped scheduler preference instead of changing global channel status: old callers keep their signatures and other keys keep their existing routes.
- File reload clones the previous configuration before decoding rather than starting from zero: readers retain stable snapshots and omitted fields retain their previous meaning; the extra copy happens on reload, not on each request.

## Use

As an admin, open Keys, edit a key, then add a row in Model routing. Select the API pool, enter the exact client model, and select a concrete upstream. Disabled upstreams remain selectable and show their status. Save. Removing all rows restores ordinary scheduling. Set the upstream's concurrency queue on if requests should wait for a slot; when it is off, full assigned requests return 429 without switching.

API payload example (admin create/update):

```json
{"modelAssignments":[{"pool":"responses","model":"model-a","channelId":"stable-channel-id"}]}
```

An omitted update field preserves assignments; an empty array clears them. Renaming or rotating a key preserves its assignments. Model routing does not enable a disabled upstream for other keys.

## Verification and operational boundaries

- SQLite and isolated PostgreSQL 16: migration 033, create/get/list, cached and uncached authentication, cache refresh, rotation, update and clearing passed. No application database was used.
- Four HTTP pools: disabled primary, zero enabled channels, exact model and key isolation within one Portal User, runtime channel ACL, configured retry threshold with primary recovery and enabled fallback, next-request return to primary, full-capacity rejection/queue timeout without fallback, and slot reuse passed.
- Responses WebSocket: first-frame disabled-primary routing, raw and continue-thinking modes, model-change reconnection guard, idle-turn slot release, and handshake threshold greater than the channel count passed.
- Browser exercised the actual Vue component with synthetic API responses: display of disabled upstream, add/save/reopen/remove, desktop and mobile layouts. API persistence/routing was verified separately by the real Go handlers and database tests.
- The normal channel routing and composite WebSocket paths remain unchanged for keys without assignments.
- Race testing exposed shared config hot-reload defects: JSON decoding reused slices already held by readers, and the four API-key selectors read global strategies without locking. Reload now clones before decoding (retaining omitted-field semantics), and selectors use the existing locked snapshot accessor. Snapshot and concurrent-reload regression tests cover these adjacent repairs.

Checks: affected API key/scheduler/middleware/database suites, complete handler and config suites, focused race tests, frontend type-check, 162 frontend tests, production frontend build, and Go application compilation. Build tooling reports the existing large-JavaScript-chunk warning.

WebSocket failover applies while establishing the upstream connection. Once established, a failed response is delivered on that connection; it is not replayed elsewhere because upstream response IDs and reasoning/tool state are connection-owned. A subsequent connection re-evaluates routing. HTTP/SSE retain their existing retry/failover handling.

Rollback: run the previous binary and retain the nullable `model_assignments` column. Previous code ignores it. No data deletion or automatic assignment rewrite is necessary.

