# Fix security audit findings

## Background

A quick-profile security audit of `e2baf597` (2026-12-25) confirmed 27 findings: 1 high, 14 medium,
12 low. The full report, with traces and local reproductions, is kept outside the repository.

## Approach

Enforce each invariant once, at the last trusted decision point, and add a regression test that fails
on the old code. No unrelated refactoring. Findings that still need owner data are out of scope.

## Steps

- [x] Step 1: Portal and login: Report chart escaping, login body cap and content type, session/reset
  race, failure limiter per credential, log stream bound to its session, sample credentials
- [x] Step 2: Outbound and upstream trust: redirects, response size cap, sandbox CSP, cookies and
  `?key=`, error sanitizer gaps, current-channel owner role
- [x] Step 3: Key authorization: rate-limit bucket by key ID, ambiguous JSON keys, WebSocket read
  limit, WebSocket revalidation per turn
- [x] Step 4: Billing: converted streams, Chat `include_usage`, Gemini JSON-array framing,
  `response.incomplete`, early disconnect
- [x] Step 5: Forward proxy dial-time screen, Codeium decode budget
- [x] Step 6: Circuit breaker client faults, invoice self-issue limit
- [x] Step 7: Full test run, changelog

## Commits

- v1.5.163: Steps 1-7
