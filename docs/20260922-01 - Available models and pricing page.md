# Available models and pricing page

## Background

Model prices already live in the pricing manager (`internal/pricing`), and `/v1/models` already exports
the subset flagged `exportToModels`. But the only way to *see* those prices in the portal is
`PricingSettings.vue`, an admin-only dialog behind the gear menu, served by `GET /api/pricing` on the
`RequireAdminWebAuth` group. A normal portal user — the person whose API key is being billed — has no way
to find out which models they can call or what each one costs.

Two further gaps in the existing view:

- When `cacheCreationPrice` / `cacheReadPrice` are null the admin table prints `-`, yet billing falls back
  to `input × 1.25` and `input × 0.1` (`pricing.go` `CalculateCostWithBreakdown`). The displayed table is
  therefore silent about prices that are actually charged.
- List price is not the billed price: channel-level multipliers and Codex fast mode (`ApplyFastModeMultiplier`,
  ×2 for `service_tier: priority`) scale it. A user-facing page has to say so rather than imply a final amount.

## Approach

A read-only catalog endpoint plus a new top-level tab, visible to every logged-in portal user.

- `GET /api/models/catalog` on the `webGroup` (portal session auth only, no CSRF — it is a GET). It reuses
  `pricing.GetManager().GetConfig()`; the pricing package and the admin `/api/pricing` routes stay untouched.
- The handler resolves the effective cache prices so the page can show what is really charged, and reports
  whether each model is exported to `/v1/models`.
- `ModelCatalog.vue` renders the table, defaults to the models exported to `/v1/models`, and carries a note
  about multipliers and fast mode. `PricingSettings.vue` remains the admin editor, unchanged.

## Steps

- [x] Step 1: Plan file (this document)
- [x] Step 2: `handlers.GetModelCatalog()` in `internal/handlers/pricing.go` — sorted models, effective cache
      prices, export flag, 500 when the manager is missing. The effective cache prices are read back out of
      `CalculateCostWithBreakdown` (1M cache tokens costed) instead of restating the ×1.25 / ×0.1 factors,
      then rounded to 6 decimals to drop float noise such as `3 × 0.1 = 0.30000000000000004`.
- [x] Step 3: Table-driven test `internal/handlers/pricing_catalog_test.go` — sort order, configured cache
      prices, derived fallbacks, `exportToModels: false`, currency default
- [x] Step 4: Register `GET /api/models/catalog` on the `webGroup` in `main.go` (one line, no logic)
- [x] Step 5: `api.ts` — `getModelCatalog()`, `ModelCatalogEntry`, `ModelCatalogResponse`
- [x] Step 6: `locales/en.ts` — `modelCatalog` copy block
- [x] Step 7: `ModelCatalog.vue` — table, search, exported-only toggle, derived markers, prefix and
      multiplier notes, loading/error/empty states
- [x] Step 8: Navigation — `models` added to `NavTab`, `adminTabs` and `userTabs` in `authNavigation.ts`, tab
      button and mount in `App.vue` (plus the `channelTypeForComponents` narrowing guard), and the tab-order,
      button-count and role assertions in `App.navigation.test.ts`
- [x] Step 9: Verify — see below

## Verification

| Command | Result |
| --- | --- |
| `cd backend-go && go test ./internal/handlers` | pass, including the two new catalog tests |
| `cd backend-go && gofmt -l …` | clean |
| `cd frontend && bun run type-check` | pass |
| `cd frontend && bun test` | 131 pass, 0 fail (was 130) |
| `cd backend-go && go test ./...` | one failure, **pre-existing**: see below |

`TestGetActiveSessions_UsesAPIKeyScope` in `internal/requestlog` fails (`manager_stats_test.go:494`,
empty session set). It fails identically in a clean `git worktree` at HEAD `fd81928` with none of this
change applied, so it is not caused by this work and was left alone. (Note for anyone repeating that check:
`backend-go/go.sum` is gitignored, so a fresh worktree needs it copied in before it will build.)

## Review findings and fixes

A self review plus an independent `/code-review` pass turned up three items.

**Fixed — the admin write path raced every lockless reader.** `GetConfig` copies the config struct but hands
back the manager's *live* `Models` map, and it returns with the lock released. All four admin mutation
handlers then mutated that shared map in place (`config.Models[...] = ...`, `delete(config.Models, ...)`),
so an admin saving a price while anything read the map meant `fatal error: concurrent map read and map
write` — a runtime throw, not a recoverable panic, taking the process and every in-flight stream with it.
The readers include `GetPricing`'s serialisation, the new `GetModelCatalog`, and `GetExportableModels`
behind `/v1/models`, which every proxy client polls: the hazard predates this change, and the catalog
endpoint widened the read side from admins to every portal session. Fix: `cloneModels` copies the map
before each mutation, so the shared map is never mutated in place and `UpdateConfig` swaps in the new one
under the write lock. `internal/pricing` needed no change. `TestModelPricingMutationsDoNotTouchTheSharedMap`
pins the invariant across all four handlers, and was negatively verified — reinstating the in-place
mutation makes it fail, restoring the fix makes it pass.

**Fixed — the page over-promised how prefix pricing resolves.** `prefixNote` said a longer name "falls back
to the closest entry above", but `findPricing` returns the *first* prefix match while ranging over a map,
whose iteration order is randomised per call. Reworded to "any listed entry whose name is a prefix of it".

**Left as-is by decision — non-exported models are visible to normal users.** The endpoint returns every
priced model, including those with `exportToModels: false`, and the page's exported-only switch is a
client-side convenience; any user can flip it or read the endpoint directly. Filtering server-side by role
was offered and declined: `exportToModels` controls the `/v1/models` list length here, it is not a
confidentiality flag.

**Reported, not fixed — prefix pricing is nondeterministic.** The same random-order first-match in
`findPricing` means a request for `gpt-5.1-codex-mini` is priced by either `gpt-5.1` or `gpt-5.1-codex` at
random between calls, with the shipped defaults. Making it prefer the longest match would change actual
billed amounts, so it is left for a separate decision.

## Known limits

- Per-key `AllowedModels` globs and owner-level model permissions (`internal/apikey`, `internal/webauth`)
  are **not** reflected on the page: a user whose key is restricted still sees the full priced catalog.
  Narrowing the list per viewer would be a follow-up.
- The 500-when-manager-missing branch is untested. The pricing manager is a `sync.Once` singleton shared by
  the package's tests, so that path is unreachable once any test initialises it, and a skip-if-initialised
  test would assert nothing.

Out of scope: `VERSION`, `frontend/package.json` and `CHANGELOG.md` are left alone; the working tree already
carries uncommitted edits to them and the release version is the user's call at commit time.

## Commits

- `017e4bd` — v1.5.111, the unrelated returned-model setting that was already finished in the working tree,
  committed separately so it did not ride along with this page
- `ae25b65` — v1.5.112, steps 1-9 plus the two review fixes (shared-map copy-on-write, reworded prefix note)
