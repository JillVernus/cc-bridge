# Codex composite failover and model verification

## Background

Under capacity pressure OpenAI sometimes serves a cheaper, weaker model than the one requested.
The substitution is per-channel rather than global — a sibling channel asked for the same model at
the same moment still answers correctly — so routing around it is possible if we can see it.

We can already see it. `RequestLog.ResponseModel` (`backend-go/internal/requestlog/types.go:76`) is
populated on all four pools from the upstream's own `model` field, and `RequestLogTable.vue:2718`
surfaces it whenever it differs from the requested model. Nothing acts on it.

Acting on it needs somewhere to go, and on the Codex pool there is nowhere. An explicit Responses
composite rule routes to exactly one channel, and the validator rejects backups outright:

```go
// internal/config/composite_responses.go:170-177
if explicit {
    if len(mapping.FailoverTargets) > 0 || len(mapping.FailoverChain) > 0 {
        return fmt.Errorf("%s: backup channels are not supported; a rule routes to exactly one channel", context)
    }
    continue
}
```

That rejection was a deliberate deferral when explicit rules were introduced — a payload carrying
backups is refused rather than accepted-and-ignored, so a stale client cannot leave configuration
on screen the router will never honour. The guard is right; what is missing is the router support
it was guarding against. Messages composites have had per-pattern chains all along
(`CompositeChannelEditor.vue`); the Codex editor (`ResponsesCompositeRuleEditor.vue`) never grew
them.

So the work is two things that must land in that order: give Codex composites a failover chain,
then make a substituted model one of the things that triggers it.

## Approach

### Phase A — failover inside Codex composites

The runtime is already pool-agnostic. `responses.go:363` calls `GetNextCompositeFailover` with
`isResponses=true`, and the chain hop at `responses.go:581` writes the `StatusFailover` row and
opens a fresh pending log exactly as the Messages path does. One `if` withholds the chain:

```go
// internal/scheduler/channel_scheduler.go:596-599
fullChain := []config.CompositeTargetRef{primaryTarget}
if !explicitRules {
    fullChain = append(fullChain, config.GetCompositeFailoverTargetRefs(matchedMapping)...)
}
```

Let explicit rules build the chain too and everything downstream works unchanged —
`FailoverChain: fullChain[chainIdx+1:]` (`:660`), the hop, the logging. The `if explicitRules`
return at `:670` already sits *after* the chain loop, so its meaning stays correct once a chain
exists; only its wording and the `GetNextCompositeFailover` doc comment need updating.

There is a second chain builder with the same truncation: `CompositeMappingChain`
(`composite_responses.go:272`) also collapsed explicit rules to a single target, and the Responses
WebSocket path walks it (`responses_websocket.go:267`, `:528`). Fixing only the scheduler would
have given `POST /v1/responses` failover while the WebSocket variant silently kept routing to one
channel, so both builders change together. It needs one extra care the scheduler does not: an unset
pool defaults to Messages in `getCompositePrimaryTargetRef`, which is why the explicit branch set
the Responses pool first — that defaulting is preserved ahead of normalization so backups inherit
the right pool.

Storage needs nothing: `composite_mappings` is persisted as one JSON blob of the whole slice
(`db_storage.go:334` / `:654`) and `FailoverTargets` is already a field on `CompositeMapping`. No
migration.

Chains are **per rule** — each exact / prefix / fallback rule carries its own ordered backups,
matching the Messages model and the existing per-rule structure of the Codex editor.

### Phase B — a substituted model as a failover trigger

**Compared against `ResolvedModel`, not the client's model.** A composite rule rewrites the
outgoing model (`applyCompositeTargetModel`, `responses.go:247`), so comparing the served model to
what the client asked for would mismatch on every request that hits a rule with a target model, and
fail over forever. `ResolvedModel` is computed per rule (`channel_scheduler.go:604`) and does not
change as we hop within that rule's chain, so it is both the correct anchor and already in memory
at the call site. No new persisted column.

**Accepted models are prefix patterns, per rule, empty means off.** Snapshot expansion (`gpt-5-codex`
answered as `gpt-5-codex-2026-…`) is normal and must not trip anything, and the admin is the one who
knows which substitutions are legitimate for a given upstream. A rule listing `gpt-5-codex` accepts
anything beginning with it. An empty list disables the check, which keeps every existing composite
behaving exactly as it does today.

**A mismatch does not go through the failover rules engine.** `failoverTracker.DecideAction` is keyed
on HTTP status and body (`ErrorCodes: "429:QUOTA_EXHAUSTED"`); a substituted model arrives as a 200
with a valid body and has no status to match. More importantly its actions are wrong here: `retry`
with `WaitSeconds` assumes a condition that clears in seconds, while a capacity-driven substitution
lasts minutes to hours, so retrying the same channel buys another billed call and the same weak
model. `ActionSuspend` is a no-op inside a composite regardless, because composite target selection
deliberately passes `skipStatusCheck=true` (`channel_scheduler.go:645`) and ignores suspension and
the circuit breaker.

The mismatch path therefore builds a `failoverErr` directly and shares only the *output* shape:
`FailoverInfo` uses the existing `"%s > %s"` format (`requestlog/types.go:55-62`) as
`model_mismatch > failover`, so the admin table renders it beside every other failover reason with
no frontend change. The rules engine keeps owning errors; this owns "the response was not what we
asked for".

It is also decoupled from `cfg.Failover.Enabled`, matching the composite chain hop, which does not
consult that switch either. The per-rule accepted list is already a closer, more explicit switch.

**Detection has to happen before the headers go out.** `responses.go:2861` calls
`ForwardResponseHeaders` before reading a single event; once that runs the client has a 200 and
failover is impossible. Streaming therefore peeks the first `response.created` frame, which carries
`model`, and only then writes headers and replays the frame. Non-streaming compares the parsed body
directly.

**A mismatch must not rotate API keys.** Detection lands inside
`tryResponsesChannelWithAllKeys` (`responses.go:531`), whose loop walks every key on the channel. A
substitution is a property of the channel, not the key, so it needs an exit that leaves the key loop
immediately and goes to the next chain entry. Multi-key channels are not the common setup here, so
this is a cheap guard rather than a designed-for case — but the exit has to exist from the start,
because retrofitting it into the key loop later is awkward.

**No attempt cap.** The chain length is the bound, and composite hops already do not consume the
top-level `maxChannelAttempts` budget (`responses.go:350-352`). When the chain is exhausted the
client gets an error, which is the existing sticky-composite behaviour (`responses.go:365-367`);
clients retry on their own.

#### Cooldown

Without state, every request pays a wasted round-trip to the degraded channel before failing over.
The token cost is modest — we abort at the first frame, so only input is billed — but the latency
cost is not: time-to-first-token doubles for as long as the substitution lasts.

So a mismatch puts **(target channel ID, resolved model)** into cooldown for `T`, and
`resolveCompositeChannel` filters cooling entries out while building `fullChain`. Keyed on the model
as well as the channel because substitution is decided per model; a channel serving `gpt-5-codex`
badly may serve `gpt-5` fine, and excluding the healthy one costs us a channel for nothing.

One knob, not two. There is no "how many mismatches before cooling" threshold: unlike a flaky 5xx
there is no noise to average out — the upstream stated which model it served, so one observation is
conclusive. `T` is a system-level setting beside the existing failover rules, because it answers
"how long does this vendor's substitution last", which is a property of the vendor rather than of
any one channel.

`T` defaults to `0`, meaning no cooldown — pure per-request failover. That is a deliberate starting
position: every mismatch is logged as a `StatusFailover` row naming the channel, so a few days at
`T=0` produce the measured duration to set `T` from, instead of a guess.

**The filter must never empty the chain.** If every entry is cooling, fall back to the primary
anyway rather than returning `ErrCompositeTargetUnavailable`. A wide substitution event would
otherwise hard-fail all Codex traffic for `T` minutes when a weaker answer was available, and a
weaker answer beats no answer.

State lives in memory, following `FailoverTracker` (`failover_tracker.go:48-51`) — a sub-hour timer
is the same class of ephemeral bookkeeping, not the durable runtime state CLAUDE.md requires the DB
for. `T` itself is configuration and persists. A restart clears all cooldowns, which is consistent
with the self-healing intent.

### Phase C — seeing and clearing the cooldown

A button that clears invisible state is unusable, so the state is exposed first.
`GetSchedulerStats` (`channel_metrics_handler.go:128`, `/api/channels/scheduler/stats`) already
answers "why was this channel not picked" and is where the debugging guide sends admins, so cooling
pairs and their remaining seconds belong there rather than in a new concept.

Clearing is offered at three granularities — one (channel, model), every model on a channel, all —
which is one handler with a parameter, and covers the situations an admin actually hits. Editing a
composite's rules also clears that channel's cooldowns, since changing the rules is usually the act
of responding to the problem and stale state would only produce "I changed it, why is it still
routing away".

Active probing — a periodic cheap request to detect recovery — is deliberately *not* in this plan.
It is attractive because the cost is inverted from the usual tradeoff: a ten-token probe is orders
of magnitude cheaper than letting a full-context request discover the substitution. But a small
probe may not be substituted the way real traffic is, if the upstream's routing is sensitive to load
or context size, in which case it reports recovery early and the channel flaps. If it is built later
it should shorten `T`, not replace the passive check. `PingChannel` (`config.go:928`) is the natural
home for it.

## Steps

- [x] Step 1: Allow chains on explicit Responses rules — dropped the `!explicitRules` guard in `resolveCompositeChannel` and the matching truncation in `CompositeMappingChain` (the WebSocket path's builder), reworded the exhaustion return and the `GetNextCompositeFailover` doc comment
- [x] Step 2: Accept and validate backups in `composite_responses.go` — removed the rejection, letting the existing `validateTarget` loop run over failover targets
- [x] Step 3: Per-rule backup channel list in `ResponsesCompositeRuleEditor.vue`, with `en.ts` copy; the mirrored rejection in `AddChannelModal.vue`'s validation removed and its backups validated as Responses-pool targets
- [x] Step 4: Backend tests for Phase A — chain built per rule, hop order, exhaustion still errors to the client, validation rejects composite/unknown backups
- [x] Step 5: `AcceptedResponseModels` on `CompositeMapping`, `ResponseModelAccepted` as the shared comparison, normalization in the Responses validator, and a per-rule chips field in the editor (empty = off)
- [x] Step 6: Detection primitives — `peekResponsesStreamModel` reads to the first frame naming a model and restores the stream; `peekResponsesBodyModel` does the same for a whole body; both report `""` for "no evidence". Wiring them to a rule is Step 7.
- [x] Step 7: `responsesModelCheck` threaded through `tryResponsesChannelWithAllKeys` / `tryResponsesChannelWithOAuth`; a mismatch returns a `failoverErr` and leaves the key loop. `SelectionResult` gained `CompositeMapping` so the rule reaches the call site. The single-channel path passes nil — it has no chain to fall over to.
- [x] Step 8: `scheduler.ModelCooldown`, in-memory, keyed on (channel ID, resolved model); `Failover.ModelMismatchCooldownSeconds` as the single knob, default 0
- [x] Step 9: `withoutCoolingTargets` filters the chain and returns it untouched when every entry is cooling
- [x] Step 10: Backend tests for Phase B — cooldown record/lapse/clear granularities, chain skipping and the never-empty guard, cooling keyed on the resolved model, and the check anchoring on the sent model
- [x] Step 11: `modelCooldowns` and `modelMismatchCooldownSeconds` in `GetSchedulerStats`
- [x] Step 12: `DELETE /api/channels/scheduler/model-cooldowns` at three granularities; `clearModelCooldownForEditedChannel` releases the channels a composite's edited rules name
- [x] Step 13: Cooldown panel with per-pair and clear-all resume in `ChannelOrchestration.vue`; the cooldown knob in `FailoverSettings.vue`
- [x] Step 14: backend `go test ./...`, `bun run type-check`, `bun test`; VERSION + `frontend/package.json` + CHANGELOG at v1.5.108

## Self-review findings

Three defects were found reading the finished change back, all fixed, all now covered by tests.

**The streaming check read the whole stream.** `responsesModelAccepted` computed the
non-streaming answer first and then overwrote it for streams, so every streamed response was
drained to completion before the model could be judged — a streamed answer delivered as a
batched one. It passed every test because `httptest` servers send their whole body at once.
The regression test now drives a pipe that never closes, so a check that waits for more
frames hangs instead of passing.

**The peek was unbounded on a body with no newline.** The line budget does not help when the
body is one line, so `ReadString` would pull it all into memory. The reader is now wrapped in
an `io.LimitedReader`, with whatever `bufio` buffered past the last line handed back to the
client along with the remainder of the body.

**The cooldown setting could not survive a round trip.** `UpdateFailoverConfig` and
`GetFailoverConfig` both whitelist fields rather than passing the struct, so the new setting
was dropped on save *and* on read — the editor would have reopened showing nothing and saved
that back over the admin's value. Both paths plus the reset response now name it, and a test
covers save, read-back, omission leaving it alone, an explicit zero, and rejecting negatives.

One gap accepted rather than closed: the routing preview (`TestCompositeMapping`) still
describes only a rule's primary target. That remains the honest answer to "where does this
model go", and listing backups there would mean changing the preview's response shape and its
rendering for a second, worse copy of what the rule editor already shows in order.

## Commits

- `a4499ee` - All steps: Codex composite failover, the substituted-model check, the cooldown, and its admin controls (v1.5.108)
