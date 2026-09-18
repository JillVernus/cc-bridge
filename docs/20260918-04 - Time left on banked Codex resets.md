# Time left on banked Codex resets

## Background

The usage tooltip lists banked rate-limit resets as a count and the date each one lapses —
`Banked resets: 3 of 3 · expires Sep 21, 6:20 AM`, then a row per remaining credit. A window row
directly above it states both the reset instant *and* how long until it arrives, because that is
the pairing that stops a reader doing arithmetic (v1.5.96 / v1.5.97). The expiry rows never got the
same treatment, even though a banked reset is the one reading here that is use-it-or-lose-it.

Live data from the deployment makes the gap concrete: both ChatGPT accounts are pegged at 100% of
their 5-hour window right now, each holds 3 banked resets, and the soonest lapses in about 2d 13h.
"Sep 21" alone does not say that.

## Approach

Every expiry gains the time left beside it, from `formatCodexResetCountdown` — the same helper the
window rows already use, rather than a second countdown implementation for credits.

The banked-resets line is also split into fields (count, lapse date, time left) instead of one
joined string, for the reason the window rows were split in v1.5.97: joined, all three arrive in
the same grey and none can be weighted.

### On colour

The tooltip weights text by brightness rather than hue, deliberately: hue already carries severity
in this feature, since the chip takes success/warning/error from how close a window is to its
limit. An expiry inside the urgency window is that same meaning — "act on this" — so it is the one
place a hue is earned, in the amber already used for the high reasoning-effort badge. The countdown
beside it says the same thing in words, so colour is emphasis and not the only carrier.

Urgency threshold: 3 days. Long enough not to nag, short enough to leave time to spend the credit.

The settings card renders the same expiries and gets the same treatment, so the two views cannot
state the same reading differently. It uses the `warning` theme token rather than the tooltip's
fixed amber, because that card also renders on a light surface.

## Steps

- [x] Step 1: `isCodexCreditExpiringSoon` + the threshold in `codexQuotaDisplay.ts`
- [x] Step 2: Tooltip — countdown on every expiry, banked-resets line split into weighted fields,
      amber for an expiry inside the window
- [x] Step 3: Settings card — same countdown and same urgency, via the theme token
- [x] Step 4: Tests + `bun run type-check`

## Commits

- `9353c10` - All steps complete (v1.5.102)
