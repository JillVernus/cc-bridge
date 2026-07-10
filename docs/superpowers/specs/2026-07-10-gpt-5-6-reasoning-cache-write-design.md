# GPT-5.6 Reasoning Effort and Cache-Write Support

## Goal

Update CC-Bridge for Codex clients using GPT-5.6 by:

- accepting and preserving the new `max` and `ultra` reasoning efforts;
- recording GPT-5.6 `cache_write_tokens` as existing cache-creation usage;
- keeping usage and pricing consistent across supported transports; and
- replacing reasoning-effort icons with polished text badges in request logs.

## Scope

### Reasoning effort

Add `max` and `ultra` to the existing reasoning-effort allowlists, model-suffix
handling, protocol conversion, request-log display, and channel model-mapping UI.
`ultra` must be forwarded literally and must not be translated to `max`, because
Codex clients expose it as a selectable value.

The supported display values are:

`low`, `medium`, `high`, `xhigh`, `max`, and `ultra`.

Existing `none` and `minimal` handling remains unchanged where those values are
already part of an API contract.

### Cache-write accounting

Read `cache_write_tokens` from the protocol-specific input-token details object:

- Responses API: `usage.input_tokens_details.cache_write_tokens`
- Chat Completions API: `usage.prompt_tokens_details.cache_write_tokens`

Map the value to CC-Bridge's existing `CacheCreationInputTokens` and
`cache_creation_input_tokens` fields. No database migration is required.

Cache-write mapping applies only when the effective model, after trimming and
case normalization, starts with `gpt-5.6`. Prefer the upstream response model;
fall back to the requested model when the response omits it. Ignore
`cache_write_tokens` for all other models.

Use one shared normalized GPT-5.6 predicate for this decision. Thread the
requested model into model-blind usage parsers such as stream synthesis,
forward-proxy capture, and Responses-to-Claude conversion. A present upstream
response model is authoritative: when it is not a GPT-5.6 model, cache writes
must be ignored even if the requested model starts with `gpt-5.6`.

## Usage Calculation

OpenAI reports cache reads and writes as portions of the total input-token count.
For GPT-5.6, CC-Bridge calculates ordinary input as:

```text
ordinary input = max(0, input_tokens - cached_tokens - cache_write_tokens)
```

The existing pricing manager then prices ordinary input, output, cache creation,
and cache reads as separate buckets. This prevents cache-written tokens from
being charged once as ordinary input and again as cache creation.

The calculation must be consistent for native Responses HTTP, SSE, WebSocket,
continue-thinking aggregation, provider conversion, Chat Completions, stream
synthesis, and forward-proxy request-log capture.

Continue-thinking applies the same calculation to every upstream round. Billed
request-log aggregation sums each round's ordinary input, output, cache-write,
and cache-read buckets. The folded downstream terminal usage preserves the
first round's input, cache-write, and cache-read values, matching the existing
first-round input usage semantics rather than exposing accumulated internal
continuation context as client input.

## Request-Log UI

Replace the reasoning-effort gauge icon beside the model name with a compact text
badge in desktop and mobile request-log layouts.

- Show the lowercase effort value directly.
- Use a fixed height, centered semibold text, a subtle border, and restrained
  effort-specific colors.
- Keep the badge compact enough not to dominate the model name or resize rows.
- Retain a tooltip with `Reasoning effort: <value>`.
- Render unknown future non-empty values with a neutral badge instead of hiding
  them.

The channel model-mapping control must offer `max` and `ultra` alongside the
existing suffix values.

## Compatibility And Error Handling

- Existing models and usage payloads remain unchanged.
- Missing, zero, malformed, or negative cache-write values contribute no cache
  creation usage.
- When cache details exceed total input, ordinary input is clamped to zero.
- Unknown reasoning suffixes retain the existing pass-through/backward-
  compatibility behavior outside validated Codex effort paths.
- No model aliases, default pricing rows, or historical fixtures are upgraded as
  part of this change.

## Testing

Use test-driven development for each behavior:

1. Add failing tests for `max` and `ultra` normalization, suffix conversion, and
   protocol conversion.
2. Add failing tests showing GPT-5.6 cache writes populate cache creation and are
   subtracted from ordinary input for HTTP/SSE and WebSocket paths.
3. Add negative tests showing the same field is ignored for pre-5.6 models and
   malformed usage cannot produce negative accounting.
4. Cover continue-thinking, stream synthesis, and forward-proxy parsing where
   they have independent usage parsers.
5. Add positive and pre-5.6 negative tests for Chat Completions JSON/SSE and
   Responses-to-Claude conversion. Cover response-model precedence and
   request-model fallback for model-aware parsers.
6. Run focused Go tests, the full backend test suite, frontend type-check, and
   frontend production build.
7. Inspect desktop and mobile request-log screenshots to confirm badges do not
   overlap or resize rows unexpectedly.

## Success Criteria

- Codex requests can select and forward literal `max` and `ultra` effort values.
- All GPT-5.6 usage paths record `cache_write_tokens` as cache creation without
  double-counting ordinary input.
- Earlier model families ignore `cache_write_tokens`.
- Request logs show readable text badges for all six displayed effort levels.
- Existing tests remain green and the frontend builds successfully.
