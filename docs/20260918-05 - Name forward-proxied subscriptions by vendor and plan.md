# Name forward-proxied subscriptions by vendor and plan

## Background

Three related problems, all downstream of one thing: forward-proxied traffic is still described by
the **intercepted domain** in places where it should be described by the **subscription**.

1. **The summary card cannot separate plus from team.** Every "by provider" aggregate groups on
   `COALESCE(provider_name, provider)`, and for a forward-proxied row `provider_name` is
   `resolveInterceptedProviderName(host)` — the Intercept Domains display name. Both ChatGPT
   accounts relay through `chatgpt.com`, so both collapse into one row. The log table below it has
   told them apart since v1.5.99; the card above it still cannot.
2. **The channel label repeats what the icon already says.** `Forward Proxied - Demo User (team)` spends
   its width on the words "Forward Proxied", which the shield icon on every one of these rows
   already conveys, and on an account name that is the same person on both subscriptions.
3. **The action-bar chip leads with the account name**, which is the part that does not vary,
   pushing the percentages — the reason to look at the chip — further right.

## Approach

**Channel name becomes the subscription's name**, keyed off the traffic's own protocol and
credential rather than the host it was sent to:

| Traffic | Label |
| --- | --- |
| Claude Code (OAuth subscription bearer) | `Anthropic Subscription` |
| Codex with a ChatGPT account and a plan | `ChatGPT (team)`, `ChatGPT (plus)` |
| Codex with an account but no plan claim | `ChatGPT` |
| Anything else — API-key Claude, Gemini, unrecognised | `Forward Proxied` |

The Claude case tests the credential, not just the path: a `/v1/messages` call authenticated with
`x-api-key` is not a subscription, and labelling it one would be a lie the summary card then
totals up. Claude Code sends an `sk-ant-oat…` OAuth bearer and negotiates the `oauth-2025-04-20`
beta; either is enough to identify it.

**Every "by provider" aggregate groups forward-proxied rows on the channel name**, through one
shared SQL expression rather than four hand-edited copies — the summary card and the two provider
history queries behind the charts, so the card and the chart cannot disagree about what a
subscription is.

**The chip leads with the plan** (`team 5h 45% · wk 36%`). The account name, masked ID and plan all
stay in the tooltip, which is where identity belongs; the chip is a gauge.

## Steps

- [x] Step 1: Backend — rename the forward-proxy channel label by protocol + credential; the
      completion record takes the resolved label rather than re-deriving an account
- [x] Step 2: Backend — one `providerGroupExpr` used by the summary stats and both provider history
      queries, grouping forward-proxied rows by channel name
- [x] Step 3: Frontend — chip label drops to the plan; tooltip keeps the full identity
- [x] Step 4: Tests + `make test`, `bun run type-check`, `bun test`

The summary table needed no frontend change: it renders the keys the backend groups by, and its
one transform (`formatSummaryKey` → `getForwardProxyDomainAlias`) is a host lookup that a
subscription label does not match.

## Notes

- Labels are per row and written at capture time, so rows already in the database keep
  `Forward Proxied - Demo User (team)`. The summary card will show old and new keys side by side until
  those rows age out of the window being viewed. A one-time UPDATE could fold them together if
  that turns out to be annoying — deliberately not done here, since it rewrites history.
- Rows written before `channel_uid` existed are not matched by the grouping expression and keep
  grouping by provider name. They predate forward-proxy capture having a stable identifier at all.
- Two subscriptions on the *same* plan would collapse in the summary again, since the label no
  longer carries the account name. Not the case here (one plus, one team).

## Commits

- `f1989f8` - All steps complete (v1.5.104)
