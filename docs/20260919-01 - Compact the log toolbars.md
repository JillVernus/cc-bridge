# Compact the log toolbars

## Background

Three UI complaints about the admin header and the request-log action bar:

1. The X-Initiator override indicator chip surfaces a forbidden feature and must not be shown.
2. The auto-refresh control is a full icon+text button and eats action-bar width; it should read like
   the neighbouring Live/Polling indicator — one small clickable chip.
3. The header nav (`v-btn-toggle` with nine tabs) renders icon+text for every tab, so the toolbar is
   wide. It should render icon-only and unfurl the label on hover.

## Approach

All three are frontend-only.

- Drop the override chip from `RequestLogTable.vue`'s action bar together with the computeds that fed
  only that chip. `forwardProxyConfig` itself stays — domain aliases still read from it.
- Replace the auto-refresh `v-btn` with a tooltip-wrapped `v-chip` matching the SSE indicator's
  markup, so the state label lives in the tooltip instead of the bar.
- Collapse `.nav-btn` labels with CSS (`max-width: 0` → hover), keeping the text in the DOM for
  screen readers, and shrink the per-theme `min-width` overrides that assumed a label.

## Steps

- [x] Step 1: Remove the X-Initiator chip and its dead support code from `RequestLogTable.vue`; fix
      the action-bar order test that anchors on it, and drop the locale strings only it used.
- [x] Step 2: Turn the auto-refresh button into a small toggle chip beside the live indicator.
- [x] Step 3: Make the header nav tabs icon-only, expanding the label on hover.
- [x] Step 4: Regression tests for all three (`RequestLogTable action bar`, `App navigation tabs`),
      `bun run type-check`, `bun test`, `bun run build`.
- [x] Step 5: Version/CHANGELOG bump at commit time.

## Commits

- `abc944c` - All three steps, VERSION → v1.5.105 and CHANGELOG

## Notes

- The nav collapse cannot select on `span`. The custom vendor icon set (`plugins/vuetify.ts`)
  renders each icon as a `<span>`, and `VIcon` uses that span as its own root element, so it
  inherits `App.vue`'s scoped-style attribute just as the labels do — a bare `span` selector blanked
  the Codex, Claude, Gemini and Chat tabs until hover while the mdi tabs looked correct. The labels
  carry `.nav-label` for this reason, and `App.navigation.test.ts` guards against the bare selector
  coming back.
