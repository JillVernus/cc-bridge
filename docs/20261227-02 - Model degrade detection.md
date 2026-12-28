# Model degrade detection

Status: redesigned in v1.5.169. Conversations are pinned to checked upstream sessions and the sessions are checked
by separate requests. v1.5.166 to v1.5.168 put a question into every request instead; see "Why not a question in every
request".

## Background

Some upstreams route requests to accounts that answer with a weaker model while still reporting and billing the
requested one.

## Agreed with the owner

- It is a channel-level switch, off by default. The admin chooses which models it applies to.
- The conversation is not touched: no added question and no edited response.
- When a request arrives and the last check of its session is older than x minutes, a separate request checks the same
  session. With such small requests every minute is affordable, so that is the default.
- When no healthy session can be found, the turn stops with an error. There is no failover to another channel.
- Checks have a price like any other request.

## The probe

A request of its own that asks for 6 facts of late 2025, with "unknown" allowed, and passes with 4. It uses about 200 to
250 tokens. Healthy accounts named all 6 in 9 of 9 responses and degraded ones none in 7 of 7. Facts of 2026 separate
`gpt-6.3-astra` just as well, but a healthy `gpt-6.2-sol` does not know them.

A degraded account is not a model with older knowledge. Allowed to say "unknown" it does so; forced to answer it is
usually right. For the same low-effort problems it used 126 to 309 output tokens against 16 to 82. So any future question
must:

- **State its date.** Codex always sends `current_date`, which gives "current" facts away.
- **Allow "unknown".** Without it the degraded model usually answers correctly.

## How one such upstream picks accounts

Measured on 2026-12-27. The feature only helps on upstreams that pick the account by session.

| Question | Result |
|---|---|
| New sessions | They land on one shared account, which answered well in 13 of 44 requests, at random |
| What decides the account | `session-id` and `prompt_cache_key` together. `thread-id`, `x-client-request-id` and the metadata have no effect |
| Which IDs reach other accounts | Only a `session-id` that is not on the shared account: 12 of 12 new cache keys then reached other accounts. For other IDs 12 of 12 stayed |
| How an ID gets off the shared account | It is a new ID while that account is at its limit of 20 requests a minute. Of 142 new IDs sent without a pause, exactly 20 in each minute landed on the shared account and all others, 61, elsewhere. 32 of those answered well. The limit seems to count the requests of everybody who uses that account |
| Whether the model matters | No. The limit counts all models together, and an ID that `gpt-6-luna` got off the shared account stayed off for `gpt-6.3-astra`. In 9 sessions `gpt-6.2-sol` and `gpt-6.3-astra`, asked twice each in turn, always reached the same account and agreed on it (7 good with 6 of 6 facts, 2 degraded with none) |
| How long that lasts | About an hour after the last use, and about 7 hours in all for the one ID that was in use throughout |
| How long an idle session stays on its account | 60 minutes: 3 of 3 stayed. 75 and 90 minutes: 0 of 6, they were on other pool accounts |
| Whether small requests keep it there | Every 30 or 45 minutes kept 9 of 9 for 90 minutes. Then their ID fell back to the shared account, and all of them with it |
| How many other accounts are good | 16 of 36 (44%) passed 4 of 4 probes. Of 21 that passed once, 5 failed later, 2 of those after a second pass |
| Whether a good account stays good | Yes. Of pairs of checks on one account where the first passed, the second passed in 636 of 641 within 5 minutes and in 194 of 194 later than that |
| Requests at the same time in one session | One of them is often served by another account, and later requests may stay there: seen in all 3 sessions tried. Once a check that started just before a request pushed the conversation to another account, while the check itself and the next one stayed on the old one |
| Requests one after the other in one session | 22 of 22 checks and conversation requests stayed on one account, with two sessions running side by side |

## Approach

### Settings

One JSON column, `channels.degrade_check`, for Responses-pool channels with `serviceType` `responses`:

```json
{"enabled": true, "rules": [{"model": "gpt-6.3-astra"}], "checkMinutes": 1, "searchLimit": 8}
```

`checkMinutes` is 1 to 30 (default 1), `searchLimit` 1 to 20 (default 8). Enabling without a model is rejected by the
form and the API. The model is compared with the one sent upstream, after model mapping. Settings of older versions load;
their `efforts` and `switchSession` are ignored.

### Routing a request

`routeResponsesSession` runs before `ConvertToProviderRequest` in both the single- and multi-channel loops and replaces
the session ID and `prompt_cache_key` sent upstream.

- A conversation, known by its own `prompt_cache_key`, stays in the session it used last. So its prompt cache is lost once
  per change of session.
- A session serves one request or check at a time, because requests at the same time may move to other accounts. The
  others wait, first come first served, and 1 second longer when the last request was from another conversation. A
  request is over when its response ends or its client gives up. There is no other limit on the wait.
- A new conversation takes the session with the shortest queue, then the one that the fewest conversations used in the
  last 2 minutes, then the one that others have not used for the longest, because a pausing conversation may come back.
  It does not start a search while 2 sessions are known: one in use and a spare, should it fail.
- A conversation that has waited 30 seconds in all for others, and would have to wait again, moves to a session that
  nobody uses, or starts a search for one and moves when it is found. So the number of sessions follows the work that
  really runs at the same time, not the number of conversations. Of 3,170 Codex requests half took less than 5.2 seconds
  and 99% less than 17.4, so short conversations rarely wait that long.
- A conversation that joined another one, for lack of a spare at that time, moves to a session that nobody uses as soon
  as it would have to wait. The one that was there first stays, because it has more prompt cache to lose.
- When no session is known, the request waits for a search.
- The request with which Codex names a new conversation is left alone: it is recognized by an output schema with only a
  `title`. Codex sends it beside the first turn with a cache key of its own, so it took a second session, started a second
  search, and failed when that took longer than the 30 seconds Codex waits.
- Sessions are kept per channel, model and API key, in memory. After a restart they are read back from the request log.

### Checking

- When a request uses a session whose last pass is older than `checkMinutes`, a check runs first and the request waits
  for it, 7 seconds on average. Nothing is checked while nobody uses the channel.
- A check never overlaps a request of its session: it is put off while one is being served.
- A failed check is repeated at once. If both fail on the account of the session, it is dropped and the waiting request
  gets another one.
- If they fail on another account, the session is set aside: no request is sent in it, and the keep-alive checks it again
  after about 5 minutes. It is back when it passes, and dropped at the third such check in a row. On 2026-12-28 an
  upstream served two sessions from its shared account for some seconds at least, and 20 minutes later both were back.
- Responses name the account in `safety_identifier`. When it differs from the checked one, the next request waits for a
  check. If that does not reach the account of the conversation, the session is dropped.
- A check without an answer after 30 seconds, or with an upstream error, decides nothing. The next one is a minute later.

### Searching

A search takes up to 90 seconds and tries two sessions at a time. A session must pass two probes: the first with
`gpt-6.2-sol`, which costs a quarter, the second with the model of the conversation. If the upstream does not answer the
first, the model of the conversation does both. An account that failed is not accepted for 2 minutes, even if it passes
then. The steps are:

1. The ID of a session used in the past hour, a seed, with new `prompt_cache_key`s. An account where at least 2 IDs have
   been and stayed in the past 24 hours counts as the shared one, and an ID that is on it now is no seed. IDs that have
   been on more accounts come first. After 3 probes on failed accounts the ID is given up.
2. New IDs. When two of them reach the same failed account, that is the shared one. Steps 1 and 2 together try at most
   `searchLimit` sessions, but step 2 always tries at least 2, since step 3 needs to know the shared account.
3. Up to 40 requests to `gpt-6-luna` that only say hi, each with a new ID, until one is served by another account. That
   uses up what the shared account serves in a minute. This took about 25 seconds. That ID is then tried like a seed,
   again up to `searchLimit` sessions. When no ID gets off the account, this step is left out for 10 minutes, but not
   when the search only ran out of time. If the upstream has not answered `gpt-6-luna` and gives an error, the model of
   the conversation is used.

- `gpt-6.2-sol` and `gpt-6-luna` are sent without the model mapping of the channel, because a broad rule could turn them
  into an expensive model. An upstream that knows them only by other names gets the model of the conversation.
- Behind a composite channel, probes use the model that is sent to the target channel, not the one the client named.
- Requests for the same channel, model and key share one search. After one that found nothing there is none for 2
  minutes; then, for 30 minutes after a request was turned away, searches go on by themselves with the settings the
  channel has by then, and stop when it no longer checks the model.
- The log does not tell the API key, so after a restart a session goes to the first key that needs one. Two keys never
  use the same session.
- If no probe gets any answer, the request is sent as usual, so normal errors and failover apply.

### Keep-alive

Every 5 minutes cc-bridge looks at the 2 sessions used last of each channel, model and API key, and checks those whose
last check is 30 minutes old. This keeps them on their account during a break, unless the upstream drops the ID. A
session is dropped or set aside as above, and none is searched until a request needs it. This ends 3 hours after the last
request, so at most about 12 requests go into a break. It starts with the first request after a restart.

### Stopping

A request without a session gets `response.failed` with code `invalid_prompt` and the text
`model degrade detected, request abort`, which Codex 0.180.0 shows as written and does not retry; 403, 422 and unknown
codes were tried 6 times and 502 30 times. Non-streaming requests get HTTP 400. Normal users see this text in their
request log, while other errors are reduced to a code for them.

### Logs

- `degrade_check`: `routed` or `blocked` for client requests, `pass`, `fail` or `inconclusive` for probes. Rows of older
  versions keep their labels. `upstream_account` and `upstream_session` are visible to admins only.
- Probes are logged as client `cc-bridge` with `session check`, `session search`, `session search for <a new ID or the
  model>` or `session keep-alive`, and have a debug log like other requests. They have a price and count towards the
  channel's quota.
- A check or search is charged to the API key whose request started it, so its user pays, also when other users then share
  the session. The keep-alive belongs to no key.
- Only admins see probes. For normal users the request log, its statistics, active sessions, debug logs and live events
  leave them out. The credit history shows them as `System check` with the amount only, because the balances would not add
  up without them. So the cost in a user's statistics is a little lower than what was debited.
- In the admin's request log, probes have a blue bar at the left edge and `Check`, `Search` or `Keep-alive` as client.
  Requests sent in a checked session have no mark; the tooltip of the client says so.

### Status in the request log

The bar above the request log has one chip per channel with detection, for admins only. It shows how many sessions are
in use and counts down to their earliest check. A session whose time is over is left out, because it may wait long for
its next request; when that holds for all, the chip says `Check on next request`. A click lists the healthy accounts:
how many conversations use each, its last and next check, and how long it stays usable (an hour after its last passed
check).

`GET /api/responses/checked-sessions` returns this from memory, with times in seconds from now, so the clock of the
browser does not matter. After a restart the list is empty until the first request reads the sessions from the log.

### Interactions

Continue Thinking and the Responses WebSocket cannot be combined with this feature. The form disables them, the config
normalizer enforces it, and `isResponsesWebSocketEligible` refuses the channel.

## Why not a question in every request

v1.5.166 to v1.5.168 inserted a question after every turn and removed the answer. On real traffic:

- On short messages healthy sessions looked the answer up instead: 17 of 21 replays ended in a web search that the user
  saw. "Never look it up or verify it." stopped that.
- In tool loops healthy sessions left the answer out. All 40 replays did, with every wording tried. That was counted as
  degraded, so working turns were stopped and searches started for nothing. Earlier results that found sessions "go bad
  again" came mostly from this.

Because good accounts stay good, a check every few minutes is enough and none of this is needed.

## Trade-offs

| Choice | Alternative | Why |
|---|---|---|
| Check every few minutes | Check in every request | See above. The price: answers can be degraded until the next check |
| The request waits for the check | Check beside it | Overlapping requests change accounts, so such a check may move the conversation to an unchecked account and report on the old one. The price is about 7 seconds per check, a tenth of the time of a busy conversation at the default |
| Check only when a request arrives | A timer | Nothing is spent while the channel is idle |
| Share sessions and take turns | A session per conversation, as up to v1.5.176 | Short conversations started together each got an account that nobody used afterwards. The price is a wait of some seconds while two conversations work at the same time, up to 30 seconds in all |
| Search before the first request | Send it and search beside it | New sessions are mostly degraded, so the first answer would be too. The price is a wait of up to 90 seconds |
| Get a new ID when it is needed | Look for spare IDs all day | It takes about 25 seconds and costs nothing while the channel is idle |
| Stop, no channel failover | Try the next channel | The owner wants to be told; failover can be added later |
| Two passes for a new session, two failures to drop one | One each | One probe misjudges accounts that are good only now and then |
| Models only | Models and efforts | The probe is a request of its own, so the effort of the conversation no longer matters |
| Sessions in memory, results in the log | A table for sessions | The log already holds them |
| Facts, threshold and the cheap models as constants | Admin settings | Any change needs recalibration anyway |
| API-key `responses` channels only | Also `openai-oauth` | Official accounts passed every serial test |

## Limits

- On an upstream that does not pick the account by session, only the account watch and the periodic checks remain, and
  a new session may be served by any account. If the response names no account, only the checks remain.
- A turn can still stop when no try passes.
- A request that waits for a session already holds its slot of the channel's concurrency limit.
- A model that is not degraded but does not know the facts fails every check. Try a new model on a healthy account
  before adding it. Some weaker models also know the facts, so a downgrade to those is not caught.
- Re-measure when the upstream models change.

## Steps

- [x] Per-request question, verdict, answer removal, log columns (v1.5.166); switching and searching sessions
  (v1.5.167); keep-alive and prices (v1.5.168)
- [x] Redesign step 1: remove the question, the verdict and the response filter
- [x] Redesign step 2: session guard with routing, checks, account watch and shared search
- [x] Redesign step 3: settings, channel form and log labels
- [x] Redesign step 4: real Codex through a local bridge, `gpt-6.3-astra` and `gpt-6.2-sol`: tool loops finished with
  the right result, none stopped, and a start without any known ID was stopped with the message shown
- [x] Redesign step 4b: checks before the request in place of beside it, a session per conversation. Two tool loops of 15
  files at the same time: 36 requests, one account per conversation, no overlap, 3 checks, the first search 16 seconds
- [x] Redesign step 5: full Go suite on the CI runner, `bun run type-check`, `bun test`
- [x] Marker for probes, countdown and list of healthy accounts in the request log
- [x] New IDs on demand, and a keep-alive for the sessions themselves. From nothing, a local bridge on the real upstream
  found a session in 37 seconds and a spare in 16 more, for $0.028 in all. Two sessions idle for 33 minutes passed their
  keep-alive on the same account
- [x] Independent review of v1.5.173: 9 findings, all fixed in v1.5.174
- [x] Turns in a session, sessions on demand, and sessions away from their account
- [x] The same with real Codex conversations, 3 at a time: 96 requests, every answer right, none overlapped in a session,
  none changed account. Two that shared a session took turns more than 20 times and kept their prompt caches. The third
  got a session of its own after about 30 seconds of waiting, and two later ones used the known sessions without a search

## Commits

- `85f31abd` - Detection (v1.5.166)
- `f0fc6792` - Switching and searching sessions (v1.5.167)
- `4727af26` - Keep-alive and prices (v1.5.168)
- `c2894b9b` - Separate checks and a session per conversation (v1.5.169)
- `2e39fa0d` - Naming request, charges and visibility of checks (v1.5.170)
- `2b8405a6` - Marker, countdown and list of healthy accounts (v1.5.171)
- `b70f06ba` - No mark on ordinary requests (v1.5.172)
- `7845d768` - New IDs on demand and keep-alive of sessions (v1.5.173)
- `b1c83a49` - Fixes from a review of v1.5.173 (v1.5.174)
