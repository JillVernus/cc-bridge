# Subscription account labels

## Recognize and name accounts from subscription usage

Use the pencil beside a subscription chip to give the account a recognizable **Account label**, then choose **Save account label**. The existing editors in Forward Proxy settings remain available. Label saves are independent of the proxy switches. Reopening settings starts with saved labels; refreshing usage preserves edits in progress.

Names resolve in this order: saved label, captured Codex name, captured masked email, masked account ID. Clearing a label restores that fallback rather than saving a copy of the captured name. Claude's current captured metadata has no name or email, so its organization ID remains the fallback until it is named. Full email addresses and credentials are not stored for this feature.

If you cannot recognize an ID, enable **Live** updates and choose **Identify next request**:

1. Pause activity from other accounts, then send one request from the Codex or Claude account you want to name.
2. The dialog shows accounts from newly observed forward-proxied requests, with the model, request time and request count. Claude appears once its organization is known from response headers.
3. Choose **Name this account**, enter a label and save it.

The dialog requires the live log stream, works independently of the table's channel/date filters, and ignores completions for requests whose creation it did not observe. Multiple active accounts remain separate candidates with a warning; nothing is automatically named. If the connection drops, reconnect and choose **Start again** to begin a fresh observation session.

The same label appears in subscription usage, request-log channels, channel filters, grouped totals, reports and provider cost charts. Codex's plan remains secondary on usage chips; grouped views include it in brackets. An ID suffix is added only when two accounts within the same provider have both the same saved label and the same account type. For example, `Work [team]` and `Work [plus]` need no suffix; two saved `Work [team]` labels do. Accounts with no reported type are compared together, including Claude organizations. Matching captured names alone do not trigger a suffix. Unnamed accounts with no captured name/email still use the masked ID as their fallback. Chips keep their positions as new usage arrives.

The usage section appears above the action bar only for administrators, with at least one visible account, while Forward Proxy is available, running, forwarding enabled and interception enabled. Turning either switch off removes the entire section without deleting labels, snapshots or history. Existing Hide actions still expire when fresh usage arrives.

## Identity and API compatibility

New forward-proxy logs carry an optional `subscriptionAccountKey`:

- `codex:<account-id>` comes from the existing request-header identity extraction, including WebSocket handshakes.
- `claude:<organization-id>` comes from subscription response headers. A pending request can remain generic until those headers arrive.

The existing `subscription:forward-proxy` channel marker is unchanged. Identity survives completion/error updates and travels through request-log REST and SSE. Non-admin channel redaction also removes the identity.

Subscription entries in `byProvider` and provider-history series now use the stable identity as their key. Names are resolved for display, so renaming an account cannot split its attributed history. The existing `channel` log filter accepts these identities as well as legacy channel/provider names. Ordinary channel keys are unchanged.

The admin-only label endpoint uses the existing portal authentication and CSRF protection:

```http
PUT /api/forward-proxy/subscription-accounts/alias
Content-Type: application/json

{"provider":"codex","accountId":"account-id","alias":"Work A"}
```

`provider` is `codex` or `claude`; account IDs are required and limited to 256 bytes. Labels are trimmed and limited to 64 Unicode characters. An empty label clears it. The response and subscription-quota SSE events expose a provider-qualified `aliases` map. An empty map clears clients' cached labels; a missing/null map leaves cached labels unchanged.

The config API retains `codexAccountAliases` and adds `claudeAccountAliases`. Omitted maps do not change labels; explicitly supplied maps retain whole-provider replacement semantics. Legacy combined config/label saves roll back label changes when config persistence fails.

## Storage and upgrade

Migration 032 adds the nullable `request_logs.subscription_account_key` column. Shared-storage labels live in the database `settings` table under category `subscription_account_alias`. Existing Codex labels are imported once from legacy configuration; an import marker prevents cleared labels from returning after restart. Standalone legacy manager callers retain their existing file-based configuration behavior.

Historical logs without account identity keep their original names and grouping. No historical attribution is guessed. Claude logins in the same organization remain grouped.

For a binary rollback, leave the additive column and settings rows in place: previous binaries can ignore them. There is no need to remove historical data.

## Decisions and trade-offs

- Reuse chips in a separate row rather than add cards or another page: a little more vertical space, with less UI and the controls kept separate.
- Use explicit labels and stable account IDs rather than plan names or account numbering: one-time naming is required, but equal plans stay distinguishable and activity cannot reorder the chips.
- Compare saved label plus account type rather than name alone for ID suffixes: Team and Plus can share a label without extra codes. Captured names alone do not add suffixes; save labels to distinguish same-name accounts of the same type. Grouped views show known types so different-type accounts remain recognizable without IDs.
- Store identities separately from editable names rather than persist names as grouping keys: an additive migration and database-backed labels are needed, but renaming preserves grouping.
- Save each label separately rather than bundle it with proxy switches: one extra save control per account prevents accidental proxy changes and stale-label writebacks.
- Reuse captured name/email metadata rather than make upstream profile calls: recognition adds no provider requests, but missing metadata still needs identification and a saved label. Reports and charts read the existing usage API once on mount to resolve the same fallback without the log table.
- Keep the identification/rename dialog separate from the large request-log table: a small component and a tested observation state machine add files, but keep draft/save/session behavior together; the table only forwards existing events.
- Use the existing Live log stream rather than add polling, credential access or a new endpoint for identification: the view must remain connected and other accounts should be paused. Explicit candidate selection avoids silently assigning a label to concurrent background traffic.
- Widen the default channel column and wrap subscription labels rather than rely on truncated text/tooltips: some table space and row height are used to keep account names readable. Existing saved column widths remain respected.
- Guard passive configuration and quota reads with separate status/label revisions rather than add polling or serialize all requests: delayed reads cannot undo newer saves, while frequent label events do not block status updates.
- Seed label drafts from the shared saved-label map rather than cached quota aliases: cleared labels stay empty, while refresh still preserves typing.
- Escape CSV fields with a small shared formatter rather than add an export dependency: quotes, commas and newlines round-trip without changing existing column layouts.
- Keep legacy history generic and Claude grouped by organization rather than guess missing identities or identify individual same-organization logins: those cases retain their existing grouping.

## Verification

From the repository root:

```bash
TZ=UTC go -C backend-go test ./... -timeout 90s
cd frontend && bun test && bun run type-check && bun run build
```

The PostgreSQL integration test uses only `CC_BRIDGE_SUBSCRIPTION_TEST_POSTGRES_URL`, never runtime database settings. It requires a disposable database named `cc_bridge_subscription_test` and creates a fresh schema on each run without deleting prior test data:

```bash
TZ=UTC go -C backend-go test ./internal/requestlog -run TestSubscriptionAccountsPostgreSQL -count=1
```

Set that environment variable before running the command; otherwise the PostgreSQL test is skipped. Browser verification uses synthetic accounts, not real subscription credentials. Regression checks hold a chart configuration response across an interception-disable save, reopen a cleared label editor before quota refresh completes, and download and parse a report CSV containing quotes, commas and a newline.

Recognition checks cover name/email fallback and label precedence, direct rename/clear/error recovery, new-request attribution (including delayed Claude identity), concurrent candidates, reconnect/restart and mobile layout. Ordinary channel grouping and proxy-disabled visibility remain unchanged.
