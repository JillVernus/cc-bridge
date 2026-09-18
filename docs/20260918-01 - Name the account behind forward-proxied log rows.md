# Name the account behind forward-proxied log rows

## Background

Every row the forward proxy captures is labelled `Forward Proxied` in the request log's channel
column — a single hardcoded string (`forwardProxyChannelName`, `requestlog_capture.go:28`). Two
ChatGPT subscriptions (plus and team) run through this proxy, and the action bar already tells
them apart: quota snapshots are keyed per account and the usage tooltip names each one. The log
table does not, so a row cannot be attributed to a subscription and the channel filter cannot
narrow to one account's traffic.

The identity is already resolved at capture time — `codexAccountFromRequestHeaders()` reads the
account ID, plan type, profile name and masked email off the intercepted bearer, and the
WebSocket tracker resolves it once per socket into `t.account`. Nothing new needs to be observed;
the label just needs to carry what is already known.

## Approach

Render the channel label as `Forward Proxied - <name> (<plan>)` and persist it per row, exactly
as the current fixed string is persisted. `ChannelUID` stays `subscription:forward-proxy`, so
`isForwardProxyLog()` in the frontend keeps classifying rows off the stable identifier and no
frontend change is needed; the channel filter picks up the new names for free, since its options
are built from `channelName`.

Name resolution mirrors `codexAccountDisplayName()` (`frontend/src/utils/codexQuotaDisplay.ts:94`)
so the log column and the usage tooltip never disagree on what an account is called:

1. profile name from the token
2. masked email (already masked at parse time — the full address is never stored)
3. masked account ID
4. no account at all → plain `Forward Proxied`

Case 4 is not an edge case: the same proxy captures Claude and Gemini traffic, which carries no
ChatGPT account, and the label must not claim one it could not read. A resolved account with no
plan drops the parens rather than printing `Jill ()`.

Operator aliases (`codexAccountAliasMap`) are deliberately *not* used here. The label is frozen
into the row at write time, so a later rename would leave old rows on the old alias and split the
channel filter into two entries for one account. The token-derived name does not drift that way;
aliases keep doing their job in the usage tooltip, where they are resolved on read.

## Steps

- [x] Step 1: Add `forwardProxyChannelNameForAccount()` with the fallback chain above; resolve the
      account inside `createInterceptedPendingLog` (it already takes the request) and take it as a
      parameter on `createInterceptedCompletionRecord` (WebSocket frames carry no headers, so the
      tracker's once-per-socket `t.account` has to be passed in)
- [x] Step 2: Thread it through the six write sites — `interceptor.go` (SSE + JSON completions),
      `server.go` (SSE + JSON completions), `ws_capture.go` (pending, completion, error record)
- [x] Step 3: Tests — label construction table test, plus assertions that a captured request and a
      WebSocket response carry the account-qualified name
- [x] Step 4: `make test`, `make fmt`

No frontend change was needed: `getChannelDisplayName()` already renders `channelName` verbatim
for forward-proxy rows, and `isForwardProxyLog()` classifies off `channelUid`.

`TestGetActiveSessions_UsesAPIKeyScope` (`internal/requestlog`) fails on this branch, and also
fails at HEAD with the change stashed — pre-existing, untouched by this work.

## Commits

- `c05cfe4` - All steps complete (v1.5.99)
