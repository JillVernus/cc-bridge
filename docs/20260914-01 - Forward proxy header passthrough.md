# Forward proxy header passthrough

## Background

The forward proxy (`internal/forwardproxy/`) is meant to be a capture/observe path: the
client's own credentials go upstream and cc-bridge only tees the traffic for request
logging and token-usage metrics. In practice it rewrote the client's request headers
before forwarding:

1. **Global outbound strip policy applied to captured traffic** — `interceptor.go:138,182`
   and `server.go:323,402` ran `utils.ApplyHeaderStripRules` with the shared
   `outboundHeaderPolicy` (default rules `Cf-*`, `X-Forwarded-*`). That policy exists to
   scrub headers cc-bridge's *own* Gin server picks up when it sits behind Cloudflare or a
   reverse proxy. On MITM-captured traffic cc-bridge is not the origin, so the rules can
   only ever delete genuine client headers.
2. **`Accept-Encoding: identity` forced** — `interceptor.go:92` (every request on an
   intercepted tunnel, including non-AI paths otherwise forwarded raw) and `server.go:367`.
   This existed so the tee'd copy was plaintext for the usage parsers. `identity` is an
   unusual value that no real client sends, making it the most visible divergence.
3. **All hop-by-hop headers stripped** — `interceptor.go:89,136`, `server.go:314,372`.
   `Connection`, `Keep-Alive`, `Te`, `Upgrade` are real client headers; dropping them is
   not required for a MITM tunnel that owns one upstream connection per client connection.

## Approach

Make the capture path forward the client's headers verbatim, and move decompression to the
tee'd copy so metrics and debug logs keep working on compressed responses.

- Drop the global strip-policy calls from the forward proxy entirely (no config knob — the
  policy was never applicable here).
- Strip only `Proxy-Authorization` / `Proxy-Connection`: those are addressed to the proxy
  itself, and forwarding them upstream would leak a credential. `Transfer-Encoding` and
  `Trailer` need no handling because `http.ReadRequest` moves them out of the header map
  into `req.TransferEncoding` and `req.Write` re-derives framing.
- Forward `Accept-Encoding` as the client sent it, and wrap the tee with a transparent
  decoder (gzip / deflate / br / zstd) feeding both the usage parser and the debug-log
  capture buffer. The client keeps receiving the raw upstream bytes untouched.

Decoder constraints: a decode failure must never break the client's request, and must never
block the forwarding goroutine. The decoder therefore runs on its own goroutine behind a
buffered chunk channel, swallows all errors, and goes inert (draining) once it fails.

### Known limits (not addressed here)

Byte-exact request fidelity is out of scope and not reachable in the current design:
`http.ReadRequest` + `req.Write` canonicalize header names and emit them alphabetically
sorted, so client header casing and ordering are already normalized. Neither `tls.Config`
sets `NextProtos` (`interceptor.go:47,61`), so the tunnel is HTTP/1.1 even when the client
would have negotiated h2 upstream. Request *fingerprint* fidelity would need raw byte relay
of the request head.

`wrapTerminalSSEResponseBody` observes the plaintext bytes flowing to the client to cut
`/v1/responses` streams early at a terminal event. On a compressed response it no longer
matches, so the stream ends naturally instead of early — a graceful degradation, and the
usage parser still gets decoded bytes via the tee.

## Steps

- [x] Step 1: Add `andybalholm/brotli` + `klauspost/compress` deps
- [x] Step 2: Add `internal/forwardproxy/decompress.go` — non-blocking, error-swallowing decoding tee
- [x] Step 3: MITM path (`interceptor.go`) — verbatim headers, decode the tee
- [x] Step 4: HTTP-forward path (`server.go`) — same treatment, plus `DisableCompression`
- [x] Step 5: Tests for the decoder and for header passthrough
- [x] Step 6: `make test` + `make lint`
- [x] Step 7: Review pass — WebSocket upgrade regression, terminal-SSE regression, and the
  `/code-review` findings below

## Review finding: protocol upgrades

Forwarding `Upgrade`/`Connection: upgrade` verbatim regressed WebSocket traffic on
captured domains. `isAIEndpoint` matches `/v1/responses`, which is exactly where Codex
opens its WebSocket, so an upgrade handshake landed in the capture path. Verified against
Go's behaviour: `http.ReadResponse` reports `http.noBody` for a 1xx status, so
`resp.Write(clientConn)` forwarded the bare 101 and left every frame unread on
`upstreamReader`; the request loop then hit the client's first binary frame and tore the
tunnel down. The client saw a *successful* handshake followed by silence — worse than the
pre-change behaviour, where the stripped `Upgrade` header made upstream reject the
handshake cleanly.

Fixed by detecting upgrades before capture (`isUpgradeRequest`) and handing the connection
to `relayUpgradedConnection`, a blind bidirectional relay: no parsing, no capture, no
rewriting. Reads come off the existing `bufio.Reader`s so bytes the request loop already
buffered are not lost. This is both more faithful and repairs the pre-existing breakage.

## Review findings

A `/code-review high` pass raised 11 items. Dispositions:

| # | Finding | Disposition |
|---|---------|-------------|
| 1 | Passthrough re-breaks the v1.5.60 terminal-frame fix | **Fixed** — `requiresPlaintextCapture`, above (also found independently) |
| 2 | Unbounded decompression; `Close` waits on it | **Fixed** — `maxDecodedBytes` ceiling (64 MB) via `io.LimitReader` |
| 3 | Forwarded `Upgrade` breaks the HTTP-forward path | **Fixed, narrower than reported** — see below |
| 4 | `GetOutboundHeaderPolicy` left dead on `ConfigProvider` | **Fixed** — removed from the interface |
| 5 | No `recover()` on the decoder goroutine | **Fixed** — parser panics no longer kill the process |
| 6 | Debug-log headers contradict the decoded body | **Fixed** — `debugLogResponseHeaders` |
| 7 | `decoderFor` cannot read a `Content-Encoding` list | **Fixed** — `soleContentCoding` + joined repeated headers |
| 8 | `deflate` decoded as zlib only | **Fixed** — zlib header sniff with raw-DEFLATE fallback |
| 9 | First-token timing measured on the decoder goroutine | **Accepted** — see below |
| 10 | `DisableCompression` also affects passthrough branches | **Deliberate** — see below |
| 11 | New deps still marked `// indirect` | **Fixed** — `go mod tidy` |

### On #3 — verified narrower than reported

The report claimed any `Connection: Upgrade` / `Upgrade: websocket` request would 502 on
the absolute-URL path. Measured against Go's own transport instead: a *well-formed*
upgrade request succeeds, because a non-trivial `Connection` value makes the transport
fall back to HTTP/1.1 rather than h2, so `checkConnHeaders` never runs.

```
no conn headers                           -> OK 200 via HTTP/2.0
Connection: Upgrade + Upgrade: websocket  -> OK 200 via HTTP/1.1
Connection: keep-alive, Upgrade + Upgrade -> OK 200 via HTTP/1.1
Upgrade only (no Connection)              -> ERROR http2: invalid Upgrade request header
```

The real failure is a *stray* `Upgrade` with no `Connection: upgrade` token — which
`isUpgradeRequest` deliberately does not classify as an upgrade, so the MITM relay would
not have caught it either. Fixed with `stripUpgradeHeadersForTransport` on the
absolute-URL path only: net/http cannot relay an upgrade in any case (same stranded-frames
problem as the MITM path), so dropping the negotiation there restores the pre-change
clean rejection. The MITM path keeps forwarding it verbatim and relays it properly.

### On #9 — accepted, largely mitigated

`StreamParserWriter` stamps `firstTokenTime` while parsing, so on a compressed stream that
timestamp now picks up decoder scheduling lag. Fixing #1 removes most of the exposure:
`/v1/responses` — the path `memory/ws-failure-mode-diagnostics.md` reads
`firstTokenDurationMs` off — now forces `identity` and so parses synchronously. Compressed
`/v1/messages` streams remain marginally pessimistic. Making the parser synchronous again
would put decode work back in the client's write path, which is a worse trade.

### On #10 — deliberate, with a caveat

`DisableCompression` does apply to the two passthrough branches, which no longer get
transport-injected gzip when the client sent no `Accept-Encoding`. That is the intended
behavior for a transparent proxy: injecting a request header the client never sent, then
silently decoding the reply, is exactly the modification this change set out to remove.
The cost is real though — non-captured traffic from clients that send no `Accept-Encoding`
now transfers uncompressed. If that bandwidth matters more than fidelity on those paths,
the fix is a second `http.Client` for passthrough rather than reverting this flag.

### Not addressed

The admin UI for `outboundHeaderPolicy` still does not say the setting is proxy-path-only
now that the forward proxy ignores it (part of #4). That is a frontend copy change,
outside this change set.

## Result

`stripProxyOnlyHeaders` replaced `removeHopByHopHeaders`; the four
`utils.ApplyHeaderStripRules` calls and both `Accept-Encoding: identity` assignments are
gone. `newDecodingTee` sits between `io.TeeReader` and the usage parser / debug capture
buffer in all four response paths (`interceptor.go` SSE + JSON, `server.go` SSE + JSON),
and each call site `Close()`s it before reading usage so the decoder has drained.

`http.Transport.DisableCompression` is now set on the forward proxy's client: otherwise the
transport injected its own `Accept-Encoding: gzip` on the HTTP-forward path whenever the
client sent none, and silently decoded the response.

Verification: `go test ./...` clean; `make lint` produces byte-identical forwardproxy
findings before and after (only line numbers shift), and `decompress.go` adds none. The
suite's 205 pre-existing lint lines in `internal/handlers/` and `main.go` are untouched.

## Commits

- `0030cc4` - Header passthrough, tee'd decoding, WebSocket upgrade relay, and the review fixes (v1.5.83)
