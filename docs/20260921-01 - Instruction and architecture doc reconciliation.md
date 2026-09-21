# Instruction and architecture doc reconciliation

## Background

A Birdview pass over the repo (map + reviewed constraint catalog in `.birdview/`) surfaced no code
defects but a consistent drift between the agent instruction files and the current tree. The
instruction files are what every AI assistant reads before touching this project, so a stale fact
there costs a wrong decision on every future task.

Four clusters, all verified against the working tree at `a878c91`:

1. **`frontend/AGENTS.md` is materially wrong.** It states there is no test framework, names
   `locales/en.json` + `zh.json`, and lists a `useLocale.ts` composable. Reality: `package.json`
   has `"test": "bun test"` with 20 `*.test.ts` files under `frontend/src`, the only locale file is
   `locales/en.ts` (CLAUDE.md mandates English-only UI), and `composables/` holds exactly
   `useLogStream.ts` and `useTheme.ts`. Its structure block also undercounts: `App.vue` is 2937
   lines (documented as "1400+") and `components/` holds 25 `.vue` files (documented as 19).

2. **`main.go` is quoted as "927 lines" in eight places across six files.** It is 1221 lines. The
   number is cited as the "do not add more here" threshold, so an out-of-date figure both misleads
   and demonstrates the block is unmaintained.

3. **Three load-bearing architecture facts are written down nowhere.** `ARCHITECTURE.md` is 23
   lines and omits them entirely:
   - `internal/forwardproxy` (42 files) is a second ingress — its own listener, HTTP CONNECT, and a
     self-signed CA doing TLS interception. It is the second-largest subsystem and `ARCHITECTURE.md`
     does not mention it; CLAUDE.md only refers to "forward proxy state" in a persistence bullet.
   - Channel config has two sources. CLAUDE.md frames it as "static JSON config / DB runtime state",
     but `config.go:1311` (`RefreshFromDBIfNewer`) shows the DB copy is authoritative and
     `.config/config.json` is a revision-reconciled mirror. Taking the doc literally leads to wrong
     conclusions about where channel edits land.
   - `main.go:426` wires `channelScheduler.SetSuspensionChecker(reqLogManager)`, so the request-log
     manager feeds channel suspension back into scheduling. A logging component steering traffic
     routing is not guessable from the package layout.

4. **Two instruction tiers are drifting.** `.agent.md` (tracked, but a filename no standard
   collector discovers) points at `.github/instructions/` — six guides plus `README.md`, ~73 KB,
   last touched 2026-07, overlapping heavily with the September-updated `AGENTS.md`. The older tier
   is the one `.agent.md` references, and nothing marks it as subordinate.

Explicitly out of scope: splitting the large files (`responses.go` 2892, `proxy.go` 2689,
`App.vue` 2937, `api.ts` 2383). Nothing is currently failing because of their size, and refactoring
them without a driving defect contradicts the minimal-changes rule in CLAUDE.md.

## Decisions

Settled with the user on 2026-09-21, before implementation started:

- **Second instruction tier** — deprecate but keep. The guides carry real detail `AGENTS.md` does
  not (migration file format and rollback commands in `database.md`, the provider walkthrough in
  `provider-integration.md`), so deleting them loses material. The problem is that they read as
  equally authoritative; a banner fixes that without losing the content.
- **Two stray `CLAUDE.md` files** — delete both. They hold only a "Recent Activity" note, carry no
  rules or design information, and contradict `AGENTS.md:164`.
- **Dialect regression guard** — add it. The rule holds today, but `backend-go/AGENTS.md` records
  that this bug class "keeps shipping broken" and its failure mode is invisible under the SQLite
  test suite, so a cheap pin on the raw-DB surface is worth the maintenance.

## Approach

Documentation plus one guard test — no behaviour change.

Correct the current-tier instruction files against freshly derived counts, add the three missing
architecture facts to `ARCHITECTURE.md`, demote the second tier with an explicit precedence banner,
remove the two stray files, and pin the raw-`*sql.DB` surface with a source-scanning test.

"Current tier" means the files standard tooling discovers: `CLAUDE.md`, the four `AGENTS.md`, and
`.github/copilot-instructions.md`. Stale figures inside the deprecated tier are left as-is — the
banner is what tells a reader not to trust its details, and editing content there would undercut
the demotion.

Every number written in must be re-derived at edit time rather than copied from this plan, since the
tree keeps moving.

## Steps

- [x] Step 1: Fix the three factual errors in `frontend/AGENTS.md` — test framework (`bun test`, 20
      `*.test.ts` files), locales (`en.ts` only, English-only per CLAUDE.md), and composables
      (`useLogStream.ts`, `useTheme.ts`; drop `useLocale.ts` from the table and the structure block).
      Also added `bun test` to its COMMANDS block, which had omitted it.
- [x] Step 2: Refresh the counts in the same file's structure block (`App.vue` 2937 lines,
      `components/` 25 SFCs) and drop `useLocale.ts` from `AGENTS.md`'s naming example and fix its
      `19 Vue SFCs` note.
- [x] Step 3: Replace the "927 lines" figure in the current tier — `AGENTS.md:162`,
      `backend-go/AGENTS.md:9` and `:94`, `.github/copilot-instructions.md:54` and `:204`, all now
      1221. The three occurrences inside the deprecated tier (`.agent.md:48`,
      `.github/instructions/handler-development.md:252`, `.github/instructions/backend.md:24`) stay
      untouched by design, covered by Step 5's banner.
- [x] Step 4: Extend `ARCHITECTURE.md` with the forward-proxy subsystem (new `## Forward Proxy`
      section), the dual-source channel config (DB authoritative, JSON mirror) under Runtime State,
      and the request-log → scheduler suspension coupling under Backend. 23 → 34 lines.
- [x] Step 5: Demote the second tier. Precedence banner added to all seven files under
      `.github/instructions/`, each carrying that file's own last-verified date from git, plus a
      legacy note at the top of `.agent.md`'s body that also records the discoverability problem.
      No rename.
- [x] Step 6: Delete `backend-go/internal/requestlog/CLAUDE.md` and
      `frontend/src/components/CLAUDE.md`. Both were untracked, so this was a working-tree removal
      with nothing to revert in git history.
- [x] Step 7: Add the dialect guard as `backend-go/sql_dialect_guard_test.go` — an AST-based scan
      that finds queries issued against the raw handle from `requestLogManager.GetDB()` and fails
      unless the query expression is dialect-aware. Covers both the direct
      `GetDB().Query(...)` form and the `db := ...GetDB()` local-handle form. Confirmed to fail on
      an injected violation of each shape, then confirmed green again after removing them.
- [x] Step 8: Verify — backend `go test ./...`: 19 packages pass, 1 pre-existing failure (see
      Notes). Frontend `bun run type-check` clean, `bun test` 129/129 across 20 files.
- [x] Step 9: No version bump. Decided at commit time that `VERSION`, `frontend/package.json` and
      `CHANGELOG.md` stay untouched: v1.5.111 was already claimed in the working tree by unrelated
      in-flight work whose code is not committed, so opening v1.5.112 here would have published a
      CHANGELOG entry for a feature that had not landed. This change has no behaviour to announce.
      Committed straight to `main` at the user's direction.

## Commits

- `8124dd4` - Steps 1-8: instruction reconciliation, ARCHITECTURE.md additions, tier demotion,
  stray file removal, and the SQL dialect guard test

## Notes

- Source artifacts for this plan: `.birdview/architecture.json` (mapId `cc-bridge`, revision 2) and
  `.birdview/constraints.reviewed.json` (44 reviewed rules over 9 instruction sources). The rendered
  page is `.birdview/architecture.html`. `.birdview/` is currently untracked; whether it gets
  committed is a separate decision.
- The constraint review covered the current tier in full. `.github/instructions/`, `.agent.md` and
  the 37 plan files under `docs/` were only skimmed at heading level — see `ruleReview.scope` in the
  compiled catalog.
- **Pre-existing test failure, not caused by this plan.**
  `internal/requestlog.TestGetActiveSessions_UsesAPIKeyScope` fails
  ("expected scoped sessions s-one and s-master, got map[string]bool{}"). It belongs to the
  uncommitted `ShowResponseModel` work already in the working tree at session start
  (`requestlog/manager.go`, `events.go`, `types.go`, `handlers/requestlog_handler.go`). The only Go
  file this plan added is `sql_dialect_guard_test.go` in package `main`, which neither imports nor
  compiles into `internal/requestlog`. Left alone as someone else's in-flight change.
- The `.github/instructions/` tier turned out to be older than first estimated: git dates six of the
  seven files at 2026-04-10, with only `backend.md` at 2026-07-05. Each banner carries its own
  file's date rather than one figure for the tier.
- The two deleted `CLAUDE.md` files were `<claude-mem-context>` output from the `claude-mem` tool.
  That tool has since been retired, so they will not regenerate and the deletion is permanent. A
  sweep of the tree confirms no other `claude-mem` artifacts remain — no generated files, no hook
  or settings references, nothing under `.worktrees/`. The `AGENTS.md:164` rule and the tree now
  agree, with nothing left to clean up.
- Dialect baseline for Step 7, verified at `a878c91`: the only raw `*sql.DB` surface is
  `requestLogManager.GetDB()` (`internal/requestlog/manager.go:2540`), used at
  `internal/forwardproxy/settings_store.go:41`, `claude_quota.go:155`, `codex_quota.go:231` and
  `server.go:936`. All four route through `loadSettingsRowQuery(dialect)` or
  `forwardProxySettingUpsertQuery(dialect)`. Everything else goes through `database.DB`, which calls
  `ConvertPlaceholders` in every method (`database.go:120-204`).
