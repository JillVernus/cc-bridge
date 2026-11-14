# Refresh model prices

Open **Pricing Settings → Refresh API prices**. Matching model prices, including manually entered rates, are replaced with the latest standard token prices in the [LiteLLM cost map](https://docs.litellm.ai/docs/proxy/model_cost_map). Models absent from that catalogue are kept. Newly imported prices are hidden from `/v1/models` until their Export switch is enabled.

Search for a model and use **Context tiers** to control long-context pricing:

- **On** (default): use the applicable tier only when input tokens exceed its threshold. Input includes uncached input, cache reads and cache writes. The selected rates apply to the whole request, not only excess tokens.
- **Off**: always use that model's base rates. Existing channel multipliers still apply.

Expand the model's context details to see its thresholds and rates. Refreshing prices preserves this switch, Export and the model description. Editing or duplicating a model also retains its tier data. Existing request logs are not repriced.

## Source and scope

The refresh downloads the public JSON directly; no LiteLLM service or dependency is required. It imports first-party model vendors listed in `officialProviders` in `backend-go/internal/pricing/catalog.go`, not router, subscription, or cloud-reseller entries. Provider prefixes are normalized for request-model matching; regional Alibaba/BigModel IDs stay qualified to avoid mixing regional prices. Exact model prices take precedence over the longest matching model prefix.

Rates are converted from USD/token to USD/1M tokens. Standard input/output, cache reads/writes and published input-context thresholds are imported. A cache category without a separate published rate is stored as zero rather than applying the legacy Claude-derived cache multipliers. Separate reasoning-token rates, audio/image/tool charges, batch/flex/priority variants, and alternative cache-retention durations are outside this import. These are token-cost estimates, not provider invoice reconciliation. Catalogue entries may lag vendor announcements.

## Persistence and failure behavior

Base prices remain in `model_pricing`. Tier data, switches and refresh provenance are stored in the database `settings` table in the same transaction, so no schema migration is needed. Saves complete before the API reports success; a save failure leaves both live prices and stored prices unchanged. A revision counter synchronizes rapid changes between instances without relying on second-resolution timestamps.

Endpoints, under the existing admin/CSRF boundary:

- `POST /api/pricing/refresh`
- `PUT /api/pricing/base-rate-only` with `{ "model": "gemini-2.5-pro", "baseRateOnly": true }`

The existing pricing CRUD endpoints remain available. Rollback binaries ignore the supplemental metadata and use base rates; all instances need the new version to honor tier switches and the revision counter.

## Design choices

- One LiteLLM feed rather than merging catalogues avoids conflicting rates and adds no runtime dependency.
- A first-party vendor allowlist rather than importing every host avoids substituting router or cloud-reseller prices. Regional IDs stay qualified instead of sharing an ambiguous bare name.
- Unlisted local models and publication settings are retained rather than deleting models or advertising newly priced models as supported.
- Synchronous transactional saves replace asynchronous saves: refreshes and switches can take longer, but success means the database accepted the complete change. The existing settings table holds supplemental metadata instead of requiring a migration.
- Exact/longest-prefix matching replaces map-order prefix selection so adding hundreds of prices cannot randomly change which prefix is charged.
- Search and 25-row pages keep the existing table usable instead of rendering the entire catalogue at once. Tier details are shared with the read-only model catalogue.
- The importer covers the calculator's standard token buckets and context thresholds, rather than expanding request-usage capture to every specialised billing unit. Its limits are shown in Pricing Settings.

## Verification

- Pricing, handler, forward-proxy, credit and database package suites passed; pricing race tests passed.
- Frontend tests, type checking and production build passed.
- A real catalogue fetch through the pricing handlers populated 446 catalogue models in an isolated SQLite database. Browser checks covered replacement of a manual price, search, context on/off, repeated refresh, database reload, error feedback and mobile controls. A 200,001-input/1,000-output Gemini 2.5 Pro quote was $0.5150025 with its context tier and $0.26000125 with base rates only.
- Injected metadata-save failure proved rollback of base prices and metadata together, and no change to live prices. Rapid switch changes were observed by another pricing manager through the revision counter.
- Live PostgreSQL execution and deployment were not performed. SQL goes through the existing dialect-aware `database.DB`/`database.Tx` wrappers; no runtime JSON state files or schema migration are added.
