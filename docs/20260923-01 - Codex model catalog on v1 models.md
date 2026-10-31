# Codex model catalog on /v1/models

**Status:** closed 2026-09-23 — **not building it.** Nothing in this repo changed. See *Verified findings*
below; the rest of the document is the original handoff, kept for context.

## Verified findings (2026-09-23)

Checked against Codex source at tag `rust-v0.156.0` and a mock `/v1/models` server with an isolated
`CODEX_HOME` and fake tokens.

1. **The bridge profile never fetches `/v1/models` on 0.156.** `experimental_bearer_token` counts as API-key auth, and
   `refresh_available_models` (`models-manager/src/manager.rs`) returns early for API-key auth unless the
   provider sets `model_catalog_url` *and* `features.api_key_model_discovery = true` (stage UnderDevelopment,
   default off). The mock got 0 requests with the bridge settings; the existing `models_cache.json` was written by
   0.155. Whatever `models` holds has no effect on the bridge profile. The startup error came from the **bundled**
   catalog, which marks `gpt-5.6-sol` unsupported — as the handoff's corrected diagnosis says.
2. **Partial lists** (`apply_remote_models`), measured:
   - any entry with `visibility: "list"` → the bundled catalog is **dropped entirely**;
   - all entries `hide`/`none` → merged with bundled by slug (same slug overrides, new slugs added; hidden
     entries stay selectable via `model=`);
   - one malformed entry → the whole response fails to decode and Codex silently keeps the bundled catalog.
   Lookup is longest-prefix on slug, so a served `gpt-5` would also cover `gpt-5.6-sol`.
3. **Required fields:** `slug`, `display_name`, `supported_reasoning_levels`, `shell_type`, `visibility`,
   `supported_in_api`, `priority`, `support_verbosity`, `truncation_policy`, `experimental_supported_tools`,
   **plus** `base_instructions` or `model_messages.instructions_template` (checked in
   `deserialize_model_infos_with_legacy_base`). A minimal entry cannot avoid shipping a system prompt.
4. **`use_history_notes_extension` could not work through the bridge anyway.** The notes/history tools POST to
   `alpha/notes/v2/*` and `alpha/history/v2/*` on the provider's `base_url` (`ext/history-notes/src/backend.rs`);
   they install when the provider's `name == "OpenAI"` plus Codex-backend auth, which the bridge profile satisfies.
   The bridge serves none of those routes, so notes would fail and `new_context` could drop task state. The
   feature is also unstable on OpenAI itself: openai/codex #43194, #43709, #42449, #44873 (all open).
5. **Client-side alternative:** `model_catalog_json = "<path>"` gives Codex an authoritative static catalog with
   no bridge involvement (read from source, not tested). If bridge-only models need real metadata, that belongs
   in the client configuration.

**Outcome:** `models: []` in `models.go` stays (harmless; 0.155 and other clients still read it).
The tested profiles use `use_history_notes_extension = false`.

## Background

After the Codex CLI update from 0.155 to **0.156.0**, the bridge profile failed to start:

```
thread/start failed: features.token_budget.use_history_notes_extension is not supported by model
`gpt-5.6-sol`; disable it or select a model that supports experimental context (code -32600)
```

`use_history_notes_extension` is an experimental Codex feature: instead of compacting when the context window
fills, the model writes a checkpoint to a `notes` tool, calls `functions.new_context`, and continues in a fresh
window carrying only the notes (`history` and `get_context_remaining` tools support it). 0.156 added a
startup check that the selected model's catalog entry has `supports_experimental_context: true`; 0.155 did not
check.

**Workaround:** disable `use_history_notes_extension` in the client profile.

## What `/v1/models` serves today

`backend-go/internal/handlers/models.go` answers two consumers on one URL:

- `data` — OpenAI shape, 52 entries of `{id, object, created, owned_by}` from the pricing manager.
- `models` — **always `[]`**, added deliberately so Codex's decode stops failing with
  `missing field 'models'`. The comment there explains why it was left empty: populating it means the bridge
  asserting capabilities it has no source for. `models_test.go` pins `"models":[]` in the raw body.

Codex caches what it read in `~/.codex/models_cache.json`, which reads `"models": []` for this provider.

## The corrected diagnosis — read this before building anything

The first theory was: *`models` is empty, so Codex has no metadata for `gpt-5.6-sol`, so it assumes no
support.* **That is wrong.** With the remote list empty, Codex falls back to its **bundled** catalog, and the
bundled catalog itself marks `gpt-5.6-sol` as not supporting experimental context. Measured with
`codex debug models -c model_provider=<p>` and `codex debug prompt-input -c model_provider=<p> -c model=<m>
-c features.token_budget.use_history_notes_extension=true hi`:

| provider | model | `supports_experimental_context` | notes flag = true |
| --- | --- | --- | --- |
| `bridge-example` (bundled catalog) | `gpt-6-astra` | **true** | starts |
| `bridge-example` (bundled catalog) | `gpt-5.6-sol` | false | **rejected** |
| `openai` (ChatGPT catalog) | `gpt-6-astra` | false | **rejected** |
| `openai` (ChatGPT catalog) | `gpt-5.6-sol` | false | **rejected** |

With the bridge profile, `gpt-6-astra` would have started fine with the flag on; the failure came from the model choice, not
from the empty list. Among the bundled entries only `gpt-6-astra` is `true`. OpenAI's own ChatGPT catalog marks
every model `false`, which suggests the feature is not enabled for general use yet.

## What a populated `models` would actually buy

Codex uses `models` entries **instead of** its bundled catalog for this provider. So populating it would
give the bridge control of:

1. **`supports_experimental_context` per model.** Turning it on for `gpt-5.6-sol` would claim a capability
   OpenAI's own catalogs deny. The feature needs the model to follow the notes / new-context protocol; if the
   model does not, long sessions lose context instead of compacting. Not recommended without testing it.
2. **Real metadata for the other models the bridge serves.** Most of the 52 `data` ids are not in Codex's
   bundled catalog at all, so Codex runs them with fallback defaults (context window, reasoning levels, tool
   mode, truncation). This is probably the more valuable part — and it is exactly the "values Codex then obeys"
   risk the current comment warns about.

A partial list is possible: models listed in `models` get the bridge's metadata; whether unlisted ones still
fall back to the bundled catalog is **unverified** and must be tested before relying on it.

## Codex's model entry schema (0.156.0)

Source: `codex debug models`, bundled catalog. One entry has 39 fields; `slug` is the key. For `gpt-5.6-sol`:

```
slug, display_name, description, default_reasoning_level, supported_reasoning_levels[{effort,description}],
shell_type ("unified_exec"), visibility ("list"), supported_in_api, priority, additional_speed_tiers,
service_tiers[{id,name,description}], availability_nux, upgrade, model_messages{…}, include_skills_usage_instructions,
include_plugin_usage_instructions, include_apps_usage_instructions, default_reasoning_summary, support_verbosity,
default_verbosity, apply_patch_tool_type ("freeform"), web_search_tool_type, truncation_policy{mode,limit},
supports_image_detail_original, context_window (272000), max_context_window (872000), comp_hash,
effective_context_window_percent (95), experimental_supported_tools, input_modalities, supports_search_tool,
supports_experimental_context, use_responses_lite, supports_reasoning_effort_updates,
node_repl_auto_review_required, node_repl_disabled, tool_mode ("code_mode_only"), multi_agent_version ("v2"),
base_instructions (~21 KB system prompt)
```

`model_messages` carries prompt text including `token_budget` (`enabled`, `use_history_notes_extension`,
`guidance_message`, `auto_compact_fallback_prompt`, `auto_compact_fallback_buffer_tokens`,
`reminder_message_template`, `reminder_threshold_tokens`). `base_instructions` and `model_messages` are the
model's **system prompt** — whatever the bridge serves there replaces Codex's own.

To dump the full schema: `codex debug models > /tmp/models.json` (run from the bridge profile).

## Open decisions

1. **Build it at all?** The trigger incident is fully explained without the bridge. Worth building only for
   point 2 above (real metadata for bridge-only models), or to experiment with point 1.
2. **Source of truth.** Copy entries from Codex's bundled catalog (goes stale with every Codex release, and
   carries ~21 KB of OpenAI's system prompt per model), or build minimal entries from pricing config — which
   requires knowing which fields are optional in Codex's serde model (unverified).
3. **Scope.** All exported models, or only those a Codex client should see (a per-model opt-in in pricing
   config, like `exportToModels`).
4. **Serving `supports_experimental_context: true` for any model** — only after a manual long-session test.

## Constraints

- `models` must stay a JSON array, never `null` (Rust serde `Vec<T>`); keep the raw-body test.
- `data` must stay OpenAI-compatible — other clients use it.
- Codex treats a wrong `context_window` or `tool_mode` as truth; an incorrect entry is worse than none.

## Verification, once built

```bash
codex debug models                           # from the bridge profile: entries come from the bridge
cat ~/.codex/models_cache.json               # models no longer []
codex debug prompt-input -c features.token_budget.use_history_notes_extension=true hi   # if point 1 done
```

Only re-enable `use_history_notes_extension` in the client profile after implementing and testing point 1.
