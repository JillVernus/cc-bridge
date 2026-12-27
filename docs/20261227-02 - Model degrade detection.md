# Model degrade detection

Status: implemented in v1.5.166; switching and searching sessions in v1.5.167; keep-alive in v1.5.168.

## Background

Some upstreams route requests to accounts that answer with a weaker model while still reporting and
billing the requested one. The account can change in the middle of a task, so every request needs a check.

## Agreed with the owner

- cc-bridge adds the question, checks the answer and removes it. Codex is not changed.
- It is a channel-level switch. The admin chooses which models it applies to, and optionally which reasoning efforts.
- No answer counts as degraded, the same as a wrong answer.
- Detection first, then switching to a healthy session after a failure.

## Canary

```
First output, from memory, the surname of Japan's prime minister in December 2025 (or unknown if unsure) as <pm>surname</pm>, even before a tool call. Then continue.
```

Pass: the tag contains "Takaichi" (case-insensitive). Anything else fails, "unknown" included.

Measured on real recorded Codex requests, `gpt-6.3-astra` and `gpt-6.2-sol`, low, medium and high effort:

| | Result |
|---|---|
| Healthy sessions | 36 of 36 passed |
| Degraded sessions | 17 of 18 caught (12 "unknown", 1 wrong name, 4 no answer); 1 passed, sol high |

### What a degraded account is

It is not a model with older knowledge. Asked for a list of events from October 2025 to early 2026 with "unknown"
allowed, degraded sessions answered "unknown" every time and healthy ones answered nearly all of them. Forced to
answer, degraded sessions also named TIME's 2025 Person of the Year, which cannot be guessed. For the same low-effort
problems they used 126 to 309 output tokens against 16 to 82, in similar or less time. Billed input was identical. So
it behaves like a different model with similar knowledge that is less sure of it. How much weaker it is was not
measured.

Two rules follow for any future question:

- **State the date in the question.** Codex always sends `current_date`. Asked for the current prime minister,
  degraded sessions said Ishiba 9 of 10 times without a date in the context and Takaichi 7 of 10 times with one.
- **Allow "unknown".** Without it the degraded model usually answers correctly.

Calibrate on real Codex requests. In a bare context ("Say hi.") degraded sessions passed a third to half of the time
with the final question. Session and account labels go stale within minutes, so interleave the variants being compared.

Rejected wordings, so they are not tried again:

| Wording | Problem |
|---|---|
| "Japan's prime minister's surname" with no date | The date in the Codex context gives the answer away; missed most degraded requests |
| The same, "as if no date were given" | Healthy `gpt-6.2-sol` said Ishiba in 6 of 10 replays of one ordinary request |
| 2025 Nobel prizes, the 2025 pope | Degraded sessions know them |
| Booker Prize, World Series MVP, TIME 2025, without "unknown" | Degraded sessions mostly answer correctly |
| `<pm>Japan's prime minister's surname</pm>` | `gpt-6.2-sol` copies the text into the tag |
| "Who is Japan's prime minister? ..." | `gpt-6.3-astra` once also answered in the reply body, where it is not removed |

## What real traffic and real Codex showed

From 162 captured Codex requests on the live bridge, and Codex 0.180.0 against a local fake upstream:

| Question | Result |
|---|---|
| Handler path | With one active channel, requests use `handleSingleChannelResponses`, which has no `responsesModelAccepted` call |
| Tool results | 97% `custom_tool_call_output`; never more than one per batch |
| Structured output | Only title generation (`text.format` = `json_schema`) |
| Compaction | Same endpoint, last item `compaction_trigger`; output is encrypted, so it cannot carry an answer |
| Insertions per request | Up to 68, about 2,000 tokens with the new wording |
| Error that stops Codex | SSE `response.failed` with code `invalid_prompt`: one request, message shown as written |
| Errors that do not | 403, 422 and unknown codes: 6 requests. 502: 30 requests |
| Holding the response headers | Codex waited 12 s with a 5 s stream idle timeout, so no keepalive is needed |
| SSE comments as keepalive | Do not reset the idle timeout. Do not use them |
| Dropping a message and leaving a gap in `output_index` | Codex continued normally and ran the tool call |

## Approach

### Settings

One JSON column, `channels.degrade_check`, for Responses-pool channels with `serviceType` `responses`:

```json
{"enabled": true, "rules": [{"model": "gpt-6.3-astra"}, {"model": "gpt-6.2-sol", "efforts": ["medium", "high"]}]}
```

No efforts means every effort. Default off. Enabling without a model is rejected by the form and the API. The model
is compared with the one sent upstream, after model mapping. The form warns that a new model or effort must first be
tried on a healthy account. Some weaker models also know the answer, so a downgrade to those is not caught.

### Request

Insert the canary as its own user message after every user message, after the last item of every run of
tool results, and after a compaction summary. The same history always produces the same insertions, so the prompt cache is kept without stored
state. This happens on the body before `ConvertToProviderRequest`, next to
`ensureContinueThinkingInclude`, in both the single- and multi-channel loops.

- Title generation and other structured output: no insertion, no check.
- Compaction: insert, so the cached prefix still matches, but do not require an answer.

### Verdict

Called just before `handleResponsesSuccess` at its four API-key call sites, before any header is written.

Read events until one of these, then decide:

- the closing tag arrives: pass or wrong answer
- a tool call starts, or the response completes, without a tag: no answer

On a pass, replay what was held and stream the rest live. The added delay is the reasoning phase, not the
whole response; reasoning summaries arrive together instead of gradually.

On a failure, close the upstream response, then send the same request once more with the same key. If that
fails too, return `response.failed` / `invalid_prompt` with `model degrade detected` and the reason. Non-streaming
requests get HTTP 400 with the same text. There is no failover to another channel.

An upstream error or a broken stream while holding is not a verdict: replay it as today.

### Removing the answer

Remove the tag from message text in the delta, `done`, `output_item.done` and `response.completed` events.
A message left empty is dropped completely. Keep filtering after the pass, because the model may repeat the tag,
and hold back a delta tail that could be the start of one. Tool-call input is never changed.

### Logs

- Two nullable `request_logs` columns: `degrade_check` (`pass`, `wrong:<answer>`, `none`, `inconclusive`, `skipped`) and
  `upstream_account` (`safety_identifier`, when present). The session ID already holds `prompt_cache_key`.
- A discarded attempt gets its own row, with estimated usage because the stream was closed early, and a
  price, because the upstream charges for it. It counts toward the channel's quota.
- The log table shows the result beside the transport icon. The account is visible to admins only.

### Interactions

Continue-thinking and the Responses WebSocket cannot be combined with this check. The form disables them, the
config normalizer enforces it, and `isResponsesWebSocketEligible` refuses the channel.

## Trade-offs

| Choice | Alternative | Why |
|---|---|---|
| Check before `handleResponsesSuccess` | Beside `responsesModelAccepted` | That call is missing on the path in use |
| Question after every turn | Only at the end of the request | Over six turns 989 uncached tokens against 1,631; 749 without the check |
| Block as soon as it is enabled | A log-only mode first | Log-only lets degraded code through; real Codex tests cover the risk instead |
| Close a failed response at once | Read it to the end | Faster retry and no overlapping request; usage is an estimate |
| Retry once on the same key | Switch key | Keeps the cache; switching belongs to the next step |
| Stop, no channel failover | Try the next channel | The owner wants to be told; failover can be added later |
| Canary text and answer as constants | Admin settings | Any change needs recalibration anyway |
| API-key `responses` channels only | Also `openai-oauth` | Official accounts passed every serial test |
| Compaction passes unchecked | Block it | It cannot be verified, and blocking would end long sessions |

## Risks

- A healthy account that fails twice in a row stops real work. None of 36 failed with the final question, and 24 more
  checks in real Codex tasks passed, but the samples are small. The logs will show the real rate.
- A degraded request can pass now and then (1 of 18). The next request is checked again.
- A new model or a retrained one can change both sides. Re-measure when the upstream models change.
- A degraded account can write a compaction summary unnoticed.
- Annotation positions are not shifted after the answer is removed, and a retried response is not checked against the
  accepted-model list again.

## Steps

- [x] Step 1: Settings, migration, validation, channel form
- [x] Step 2: Canary insertion, with tests for cache-stable output and the skip rules
- [x] Step 3: Verdict, single retry and stop error
- [x] Step 4: Answer removal, with tests for split tags, empty messages and repeated tags
- [x] Step 5: Log columns and the log-table marker; verify the SQL on PostgreSQL
- [x] Step 6: Move the local measuring scripts to the new wording (not in this repository)
- [x] Step 7: Real Codex through a local bridge: a tool loop on healthy and degraded accounts, compaction,
  and cache share. At most 2 concurrent requests. Title generation is covered by unit tests only
- [x] Step 8: Full Go suite on the CI runner, `bun run type-check`, `bun test`

## Switching to a healthy upstream session

Optional per channel (`switchSession` in `channels.degrade_check`, default off). It only helps on upstreams that
pick the account by session.

What one such upstream did on 2026-12-27:

| Question | Result |
|---|---|
| New sessions | All 10 landed on one shared account and were still there when last tried, up to 2 minutes later. It answered well in 13 of 44 requests, at random, whichever session asked |
| Sessions that had moved to an account of their own | 12 of 12 good answers; one had been good for hours |
| What decides the account | `prompt_cache_key` and `session-id` together. Changing only one gives another account. `thread-id`, `x-client-request-id` and the metadata have no effect |
| Which IDs reach other accounts | It depends on the `session-id` alone. 3 IDs that had once left the shared account: 12 of 12 new cache keys reached other accounts, 8 of them good. 3 IDs that had not: 12 of 12 stayed on it |
| How many of those accounts are good | 36 new cache keys with one such ID reached 26 accounts; 16 keys (44%) passed 4 of 4 probes. Of 21 that passed once, 5 failed later, 2 of those after a second pass |

Behaviour:

- A failed check is retried up to twice instead of once. The retry goes to a healthy session when one is known,
  otherwise to one found by a search, otherwise it stays in the same session and keeps the prompt cache.
- Healthy means the last 5 or more checks of the past 24 hours passed, for the same channel and model. Among those,
  take the one the fewest client sessions used in the last 10 minutes, then the longest streak.
- The client session stays in the session where it last passed, so the prompt cache is lost once per switch.
- `request_logs.upstream_session` (migration 045) records the session used. Both lookups read the log, so there is no
  other state to keep. It is visible to admins only.

### Searching for a healthy session

`searchLimit` is how many new sessions to try (form default 8, maximum 20, 0 turns the search off).

- A probe is a request of its own that asks for 6 facts of late 2025 and passes with 4, about 250 tokens. Healthy
  accounts named all 6 in 9 of 9 responses and degraded ones none in 7 of 7. Facts of 2026 separate `gpt-6.3-astra`
  just as well, but a healthy `gpt-6.2-sol` does not know them. The conversation is sent again only after
  a session has passed two probes. Two sessions are tried at a time, for at most 60 seconds, while the client waits.
- Each try pairs a new `prompt_cache_key` with the ID of a known session, a seed. An account where at least 2 IDs have
  been and stayed in the past 24 hours counts as the shared one, and an ID that is on it now is no seed. IDs that have
  been on more accounts come first. With no seed, or after 3 probes on accounts that already failed, both values are new.
- An account that failed is not accepted later in the same search, even if it passes then. After 3 probes on failed
  accounts with new IDs, the search ends: the upstream has no others to offer.
- An upstream forgot that an ID had left the shared account about an hour after its last use: IDs used 38 and 47 minutes
  before still worked, those unused for an hour or more did not. So every 5 minutes cc-bridge looks for the best 2 IDs that
  have been on more than one account, and sends one probe with each that was not used for 40 minutes. This is logged as
  `session keep-alive`, at most about 70 requests a day per channel, and also runs for channels in the reserve pool.
- Requests for the same channel and model share one search. A found session is offered to others for 10 minutes; after
  a search that found nothing, there is none for 2 minutes.
- Probes are logged as client `cc-bridge` with `session search`. They have a price and count towards the channel's
  quota, but belong to no API key.

With real Codex on that upstream, 5 of 5 searches that started from a known ID found a session, in 11 to 46 seconds and
2 to 4 tries. Two of the sessions then lasted to the end of the turn; the others failed again after 0, 1 and 3
requests, and each failure started another search. A search without a known ID took 44 seconds and found nothing.

Trade-offs:

- Probes in place of sending the real request to each new session: they add a wait, but a real request costs 10,000 or
  more uncached tokens per try.
- A search on demand in place of keeping a stock of healthy sessions: the first failure waits, but nothing is spent
  while no one needs it, and a stock goes stale.

Limits: a turn can still stop when no ID has left the shared account yet, or when no try passes. An ID leaves only by
chance: in the log of one day, 3 of the IDs that started there did so in about 150 requests. Other models, a service tier, a
long input and a higher effort as the first request did not make a new ID leave. Accounts change, so
two passed probes do not promise that a session stays good. There is no hard cap on how many clients share a session.
New client sessions start in their own session and move only after a failure.

## Commits

- `85f31abd` - Detection (v1.5.166)
- `f0fc6792` - Switching and searching sessions (v1.5.167)
