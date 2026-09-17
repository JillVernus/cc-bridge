# Security review fixes

## Background

A Codex-run security review of the repo reported four high-priority findings. All four were
verified against the source before any change was made; none was a false positive, and one was
worse than reported.

| # | Finding | Verified at | Status |
| - | ------- | ----------- | ------ |
| 1 | Forward proxy accepts any destination with no authentication | `forwardproxy/server.go:207`, `config/env.go:101` | Destination screen + master switch done; authentication dropped by decision (internal use only) |
| 2 | WebSocket requests bypass the API key's model permissions | `apikey/permissions.go:26` has no WS call site | Done |
| 3 | Open WebSockets bypass later credit and rate-limit checks | `main.go:871`, `responses_websocket.go` relay loops | Done |
| 4 | Compose files silently supply a publicly known master key | `docker-compose.yml:25`, `main.go:64` | Done |

### What the review got right, and what it understated

**#1 is a full SSRF pivot**, not just "access to internal services": the CONNECT handler will
tunnel to `127.0.0.1:5432`, to `169.254.169.254` (cloud metadata, and with it IAM credentials), or
to any RFC1918 address the host can reach. A second consequence the review missed: with
interception on, decrypted request bodies are written to the request log, so a third party
routing traffic through the proxy would deposit *their* prompts and *their* upstream API keys in
this deployment's database.

"Turning the runtime enabled flag off still permits forwarding" is accurate but reads as a bug
when it is a naming problem: `s.enabled` gates MITM interception (`server.go:233`), while
`FORWARD_PROXY_ENABLED=false` is what stops the listener (`main.go:552`).

**#4 was exactly as described.** The startup check rejected only `your-proxy-access-key` while the
Compose files substituted `your-super-strong-secret-key` when the variable was unset — 27
characters, so it passed both the equality check and the 16-character floor. The review's
"administrative operations" is slightly inflated: API-key auth covers `/admin/config/reload`
(`main.go:636`) and, in development only, `/admin/dev/info`. The real loss is unlimited use of the
operator's upstream credentials.

**#2 and #3 share one root cause** that is worth stating once, because it is the reason the same
class of bug can come back: `POST /v1/responses` carries one billable request per authorised HTTP
call, so route middleware is sufficient. `GET /v1/responses` authorises once at the upgrade and
then carries an unbounded number of billable requests over a connection Codex holds open for its
whole session. **Anything enforced by route middleware alone is enforced once per connection, not
once per request.**

### Scope check against this deployment (2026-09-17)

Confirmed before implementing, so the fixes could be landed without an outage:

- `PROXY_ACCESS_KEY` is set explicitly and is not the placeholder, so #4 changes
  nothing at runtime here — `${VAR:-default}` only substitutes when the variable is unset.
- `modelAllowed` returns true for an empty list (`apikey/permissions.go:45`), and
  `CreditBalanceMiddleware` returns early without a validated key carrying an owner
  (`middleware/auth.go:276-291`). Master-key traffic therefore enforces neither check on the HTTP
  path today, so #2 and #3 are no-ops for it.
- #1 cannot take the recommended "loopback-only by default" shape: the Codex clients here reach
  the proxy across the Docker bridge, so that default would break them.

## Approach

One mechanism for #2 and #3 rather than two: a per-connection
`responsesWebSocketRequestAuthorizer` built from the upgrade request, then consulted for every
`response.create` frame. It runs *before* the composite route guard, because a request the key may
not make must be refused whether or not this connection could have carried it.

It returns `nil` when nothing is enforceable (no validated key and no rate limiter), and a nil
authorizer answers "allow" — so master-key deployments keep the relay's fast path and neither
relay loop needs its own nil check.

**Four client-frame paths had to be covered, not one.** The review named the raw relay; the WS
transport actually reads client frames in four places, and a fix applied to one would have left
the others open:

| Path | Where |
| ---- | ----- |
| Raw bidirectional relay | `proxyResponsesWebSocketFrames` (`responses_websocket.go:1249`) |
| Composite replay of buffered frames | `serveCompositeResponsesWebSocket` (`responses_websocket.go:~437`) |
| Composite steady-state relay | same relay, with the route guard |
| Continue-thinking fold | `foldResponsesWebSocketFrames` (`responses_websocket_continue_thinking.go:200`) |

## Steps

- [x] Step 1: Verify all four findings against the source rather than trusting the report
- [x] Step 2: #4 — `IsPlaceholderProxyAccessKey` denylist in `internal/config`, both Compose files
      switched to `${PROXY_ACCESS_KEY:?...}`
- [x] Step 3: #2 + #3 — the per-frame authorizer, wired into all four client-frame paths
- [x] Step 4: Tests — placeholder denylist, model permission (key and owner allowances), credit
      re-check across frames, rate-limit re-check, and the no-op/typed-nil fast paths
- [x] Step 5: `go build ./...`, `go vet`, `make test`
- [x] Step 6a: #1 part 1 — destination screen in front of both entry points, with an opt-out
- [x] Step 6b: #1 part 2 — decided against `Proxy-Authorization`; a runtime master switch that
      closes the listener instead
- [ ] Step 7: Version bookkeeping

### Step 2 notes

The denylist lives in `internal/config/env.go` rather than `main.go` (no business logic in
`main.go`) and is matched case-insensitively after trimming, since a value pasted into a
deployment UI picks up either. An empty key is treated as a placeholder too: it cannot
authenticate anything.

`ALLOW_INSECURE_DEFAULT_KEY=true` in development still bypasses the check, unchanged.

### Step 3 notes

Enforcement mirrors the HTTP path deliberately, including re-resolving the user per request
instead of caching the role from the upgrade. That costs one lookup per request and is what makes
a disabled account or a revoked role take effect on an open connection rather than at the next
reconnect.

The credit lookup is bound to the upgrade request's context, which lives exactly as long as the
relay, so a closed connection cannot leave a query running.

`compositeWebSocketErrorFrame` was renamed `responsesWebSocketErrorFrame`: it is no longer
composite-specific now that the authorizer returns errors through it. Two small exported helpers
were added so the relay counts against the same buckets the middleware uses rather than inventing
its own — `middleware.RateLimitClientKey` and `middleware.IsNilCreditChecker` (the latter because
a typed-nil `*credit.Service` in the interface is not a nil interface, a trap the middleware
already had to handle).

### Step 6 notes

#1 splits into three parts with very different blast radii for this deployment, so they are being
landed separately rather than as one change:

1. **Destination restrictions** (deny RFC1918, link-local, loopback unless opted out) — no impact
   here: the targets are `chatgpt.com` and `api.anthropic.com`, and `NO_PROXY` already keeps
   internal traffic away from the proxy. **Done, see below.**
2. **Proxy authentication** (`Proxy-Authorization`) — would require configuring credentials in
   each proxy client to avoid HTTP 407 responses.
   **Dropped by decision; a runtime master switch was built instead, see below.**
3. **Bind default** — must stay configurable; `127.0.0.1` as a default would cut off the clients
   that reach the proxy across the Docker bridge. Documented in `ENVIRONMENT.md` rather than
   changed, which is now backed by a switch that closes the port outright.

#### Step 6a — the destination screen

`internal/forwardproxy/destination_policy.go` holds a denylist of networks rather than a
destination allowlist, because reaching arbitrary public API hosts is the proxy's job and naming
them in advance is not possible. Blocked: loopback, the three RFC1918 ranges, IPv6 unique-local,
link-local (which is what covers the cloud metadata address `169.254.169.254`), CGNAT
`100.64.0.0/10` (where Tailscale lives), `0.0.0.0/8`, and multicast/broadcast.

Two details that decide whether the screen is real:

- **Hostnames are resolved, not just literal IPs.** Otherwise the screen is bypassed by naming a
  host that resolves to `127.0.0.1` — attacker-controlled names that do exactly that are already
  hosted on public resolvers. Every address a name resolves to must be acceptable, since the dialer
  may pick any of them. A name that cannot be resolved is let through: the dial fails on its own,
  and refusing would turn a transient DNS failure into what looks like a policy misconfiguration.
- **It runs before the dial.** `handleConnect` and `handleHTTPForward` both screen as their first
  action and answer `403 Destination not allowed`; a screen that connected first and then closed
  would already have reached the internal service. `TestRefusedCONNECTNeverDials` pins this with a
  real listener that records whether it was ever accepted.

`FORWARD_PROXY_ALLOW_PRIVATE_DESTINATIONS=true` lifts the screen for a deployment that genuinely
proxies to an internal host, and logs a startup warning when set. The existing
`TestHandleHTTPForward*` fixtures serve from `httptest` on loopback, so they set
`allowPrivateDestinations: true` on their `&Server{}` literals — the fixtures opt out the same way
an operator would, rather than the policy being weakened to accommodate them.

#### Step 6b — a master switch instead of proxy authentication

`Proxy-Authorization` was dropped by decision: the proxy is reachable only from this deployment's
own clients, and the credential would have to sit in plaintext in every client's environment and
go over the wire before the tunnel's TLS starts. It was also the wrong credential domain — the
portal login is bcrypt-verified (`webauth/service.go:43`), so checking it on every CONNECT would
cost ~50-100ms per connection and make the proxy port a CPU-exhaustion target.

What the deployment actually wanted was a reliable off switch, which it did not have: the existing
UI toggle is interception only (its label is `forwardProxy.interceptEnabled`), and turning it off
leaves the proxy blind-tunnelling everything. The only way to stop forwarding was
`FORWARD_PROXY_ENABLED=false` plus a container restart.

So `Config.ForwardingEnabled` is a second, separate switch, and **off closes the listener**
(`internal/forwardproxy/listener.go`). Three things made that the right shape rather than a
per-request 403:

- With no authentication, a bound port that answers is still a service to probe. Closing it means
  there is nothing to connect to, which is what "disabled" has to mean here.
- A per-request check is one more thing to forget on a new code path — the same failure mode as
  #2 and #3 above. There is no request-path check at all: the closed listener is the enforcement.
- `srv.Close()`, not `Shutdown()`: `Shutdown` waits for in-flight requests, and here those are
  CONNECT tunnels a Codex session holds open for hours, so the switch would appear not to work.

Details that decide whether it behaves: the listener is opened under `listenerMu` so two enables
cannot race into two binds (the loser would fail with "address already in use" and read as a port
conflict); `ListenAndServe` returns `nil` for a deliberate close, so the master switch never looks
like a startup failure; and an absent `forwardingEnabled` key reads as **true**, because configs
written before this switch existed belong to deployments that were forwarding, and an upgrade is
not the place to cut them off.

The API now also returns `available`, which is `false` only when `FORWARD_PROXY_ENABLED=false`.
Without it the UI cannot tell "switched off here, flip it back" from "no proxy exists, change the
environment and restart" — both report `running: false`.

## Commits

- `e085604` - Steps 1-5 and 6a complete: #4, #2, #3, and #1's destination screen (v1.5.94)
- `c703831` - Step 6b: the forward proxy master switch, in place of proxy authentication (v1.5.95)
