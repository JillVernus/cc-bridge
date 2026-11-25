package forwardproxy

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"compress/zlib"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/andybalholm/brotli"
	"github.com/klauspost/compress/zstd"
)

const decodeTestPayload = "event: message_start\ndata: {\"usage\":{\"input_tokens\":11,\"output_tokens\":22}}\n\n"

func gzipBytes(t *testing.T, s string) []byte {
	t.Helper()
	var buf bytes.Buffer
	w := gzip.NewWriter(&buf)
	if _, err := w.Write([]byte(s)); err != nil {
		t.Fatalf("gzip write: %v", err)
	}
	if err := w.Close(); err != nil {
		t.Fatalf("gzip close: %v", err)
	}
	return buf.Bytes()
}

func zlibBytes(t *testing.T, s string) []byte {
	t.Helper()
	var buf bytes.Buffer
	w := zlib.NewWriter(&buf)
	if _, err := w.Write([]byte(s)); err != nil {
		t.Fatalf("zlib write: %v", err)
	}
	if err := w.Close(); err != nil {
		t.Fatalf("zlib close: %v", err)
	}
	return buf.Bytes()
}

func brotliBytes(t *testing.T, s string) []byte {
	t.Helper()
	var buf bytes.Buffer
	w := brotli.NewWriter(&buf)
	if _, err := w.Write([]byte(s)); err != nil {
		t.Fatalf("brotli write: %v", err)
	}
	if err := w.Close(); err != nil {
		t.Fatalf("brotli close: %v", err)
	}
	return buf.Bytes()
}

func zstdBytes(t *testing.T, s string) []byte {
	t.Helper()
	var buf bytes.Buffer
	w, err := zstd.NewWriter(&buf)
	if err != nil {
		t.Fatalf("zstd writer: %v", err)
	}
	if _, err := w.Write([]byte(s)); err != nil {
		t.Fatalf("zstd write: %v", err)
	}
	if err := w.Close(); err != nil {
		t.Fatalf("zstd close: %v", err)
	}
	return buf.Bytes()
}

func TestNewDecodingTeeDecodesSupportedEncodings(t *testing.T) {
	tests := []struct {
		name     string
		encoding string
		body     func(*testing.T, string) []byte
	}{
		{name: "identity", encoding: "", body: func(_ *testing.T, s string) []byte { return []byte(s) }},
		{name: "explicit identity", encoding: "identity", body: func(_ *testing.T, s string) []byte { return []byte(s) }},
		{name: "gzip", encoding: "gzip", body: gzipBytes},
		{name: "gzip mixed case", encoding: "GZip", body: gzipBytes},
		{name: "deflate", encoding: "deflate", body: zlibBytes},
		{name: "brotli", encoding: "br", body: brotliBytes},
		{name: "zstd", encoding: "zstd", body: zstdBytes},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var decoded bytes.Buffer
			tee := newDecodingTee(tc.encoding, &decoded)

			raw := tc.body(t, decodeTestPayload)
			// Drive it the way io.TeeReader does: many small writes off a reused buffer.
			buf := make([]byte, 8)
			reader := bytes.NewReader(raw)
			for {
				n, err := reader.Read(buf)
				if n > 0 {
					written, writeErr := tee.Write(buf[:n])
					if writeErr != nil {
						t.Fatalf("tee write returned an error: %v", writeErr)
					}
					if written != n {
						t.Fatalf("tee write consumed %d bytes, want %d", written, n)
					}
				}
				if err != nil {
					break
				}
			}
			if err := tee.Close(); err != nil {
				t.Fatalf("tee close: %v", err)
			}

			if got := decoded.String(); got != decodeTestPayload {
				t.Errorf("decoded body = %q, want %q", got, decodeTestPayload)
			}
		})
	}
}

// A decode failure must never surface to the caller, because io.TeeReader turns a tee
// write error into a read error and would abort forwarding to the client.
func TestNewDecodingTeeSwallowsCorruptStream(t *testing.T) {
	var decoded bytes.Buffer
	tee := newDecodingTee("gzip", &decoded)

	garbage := bytes.Repeat([]byte{0xff, 0x00, 0x13, 0x37}, 4096)
	for i := 0; i < len(garbage); i += 64 {
		end := min(i+64, len(garbage))
		if _, err := tee.Write(garbage[i:end]); err != nil {
			t.Fatalf("tee write on corrupt stream returned an error: %v", err)
		}
	}

	done := make(chan error, 1)
	go func() { done <- tee.Close() }()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("tee close: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("tee.Close blocked after a decode failure")
	}
}

// An unsupported encoding should pass bytes through rather than dropping them, so a
// debug log still captures something even if the parser cannot read it.
func TestNewDecodingTeeUnknownEncodingPassesThrough(t *testing.T) {
	var captured bytes.Buffer
	tee := newDecodingTee("snappy", &captured)

	if _, err := tee.Write([]byte("raw-bytes")); err != nil {
		t.Fatalf("tee write: %v", err)
	}
	if err := tee.Close(); err != nil {
		t.Fatalf("tee close: %v", err)
	}

	if got := captured.String(); got != "raw-bytes" {
		t.Errorf("captured = %q, want %q", got, "raw-bytes")
	}
}

func TestNewDecodingTeeNilDestination(t *testing.T) {
	tee := newDecodingTee("gzip", nil)
	if _, err := tee.Write([]byte("ignored")); err != nil {
		t.Fatalf("tee write: %v", err)
	}
	if err := tee.Close(); err != nil {
		t.Fatalf("tee close: %v", err)
	}
}

// Writes must not stall once the decoder has fallen behind or failed, even past the
// chunk buffer's capacity.
func TestNewDecodingTeeWritesDoNotBlockBeyondBuffer(t *testing.T) {
	tee := newDecodingTee("gzip", io.Discard)

	done := make(chan struct{})
	go func() {
		defer close(done)
		for i := 0; i < decodingTeeChunkBuffer*4; i++ {
			_, _ = tee.Write([]byte("not-gzip-at-all"))
		}
		_ = tee.Close()
	}()

	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("writes blocked once the decoder chunk buffer filled")
	}
}

func TestStripProxyOnlyHeadersKeepsClientHeaders(t *testing.T) {
	headers := http.Header{}
	headers.Set("Accept-Encoding", "gzip, deflate, br")
	headers.Set("Connection", "keep-alive")
	headers.Set("Keep-Alive", "timeout=5")
	headers.Set("Te", "trailers")
	headers.Set("Upgrade", "h2c")
	headers.Set("Cf-Ray", "abc123")
	headers.Set("X-Forwarded-For", "10.0.0.1")
	headers.Set("X-Initiator", "user")
	headers.Set("Authorization", "Bearer client-token")
	headers.Set("Proxy-Authorization", "Basic proxy-secret")
	headers.Set("Proxy-Connection", "keep-alive")

	stripProxyOnlyHeaders(headers)

	// Addressed to the proxy hop — forwarding these would leak the proxy credential.
	for _, removed := range []string{"Proxy-Authorization", "Proxy-Connection"} {
		if got := headers.Get(removed); got != "" {
			t.Errorf("header %s = %q, want it removed", removed, got)
		}
	}

	// Everything else is the client's and must reach the upstream untouched. Accept-Encoding
	// in particular used to be forced to "identity", and Cf-*/X-Forwarded-* used to be
	// stripped by the shared outbound header policy.
	want := map[string]string{
		"Accept-Encoding": "gzip, deflate, br",
		"Connection":      "keep-alive",
		"Keep-Alive":      "timeout=5",
		"Te":              "trailers",
		"Upgrade":         "h2c",
		"Cf-Ray":          "abc123",
		"X-Forwarded-For": "10.0.0.1",
		"X-Initiator":     "user",
		"Authorization":   "Bearer client-token",
	}
	for name, expected := range want {
		if got := headers.Get(name); got != expected {
			t.Errorf("header %s = %q, want %q", name, got, expected)
		}
	}
}

// A client that sends no User-Agent must reach the upstream with no User-Agent. Without
// suppressDefaultUserAgent, net/http substitutes "Go-http-client/1.1" — a header the client
// never sent, announcing the proxy as a Go program.
func TestSuppressDefaultUserAgentOmitsHeaderOnTheWire(t *testing.T) {
	raw := "POST /v1/messages HTTP/1.1\r\nHost: api.anthropic.com\r\nContent-Length: 2\r\n\r\n{}"
	req, err := http.ReadRequest(bufio.NewReader(strings.NewReader(raw)))
	if err != nil {
		t.Fatalf("read request: %v", err)
	}
	req.URL.Scheme = "https"
	req.URL.Host = "api.anthropic.com:443"
	req.RequestURI = ""

	suppressDefaultUserAgent(req.Header)

	var wire bytes.Buffer
	if err := req.Write(&wire); err != nil {
		t.Fatalf("write request: %v", err)
	}
	if strings.Contains(wire.String(), "User-Agent") {
		t.Errorf("upstream wire carries a User-Agent the client never sent:\n%s", wire.String())
	}
}

// The suppression must not disturb a client that did send a User-Agent.
func TestSuppressDefaultUserAgentPreservesClientValue(t *testing.T) {
	raw := "POST /v1/messages HTTP/1.1\r\nHost: api.anthropic.com\r\n" +
		"User-Agent: claude-cli/1.0.128 (external, cli)\r\nContent-Length: 2\r\n\r\n{}"
	req, err := http.ReadRequest(bufio.NewReader(strings.NewReader(raw)))
	if err != nil {
		t.Fatalf("read request: %v", err)
	}
	req.URL.Scheme = "https"
	req.URL.Host = "api.anthropic.com:443"
	req.RequestURI = ""

	suppressDefaultUserAgent(req.Header)

	var wire bytes.Buffer
	if err := req.Write(&wire); err != nil {
		t.Fatalf("write request: %v", err)
	}
	if !strings.Contains(wire.String(), "User-Agent: claude-cli/1.0.128 (external, cli)") {
		t.Errorf("client User-Agent did not survive:\n%s", wire.String())
	}
}

// Codex opens its WebSocket on /backend-api/codex/responses — a path requiresPlaintextCapture
// matches. The upgrade must be detected before the Accept-Encoding override, or the handshake
// goes upstream carrying an "Accept-Encoding: identity" that Codex never sent, for no benefit:
// the relay copies bytes and never decodes a body.
func TestPrepareCapturedRequestHeadersLeavesUpgradesAlone(t *testing.T) {
	raw := "GET /backend-api/codex/responses HTTP/1.1\r\nHost: chatgpt.com\r\n" +
		"Connection: Upgrade\r\nUpgrade: websocket\r\n" +
		"Sec-WebSocket-Key: dGhlIHNhbXBsZSBub25jZQ==\r\nSec-WebSocket-Version: 13\r\n" +
		"Sec-WebSocket-Extensions: permessage-deflate; client_max_window_bits\r\n" +
		"User-Agent: codex-cli/1.0\r\n\r\n"
	req, err := http.ReadRequest(bufio.NewReader(strings.NewReader(raw)))
	if err != nil {
		t.Fatalf("read request: %v", err)
	}

	if !prepareCapturedRequestHeaders(req) {
		t.Fatal("prepareCapturedRequestHeaders() = false, want true for a websocket upgrade")
	}
	if got := req.Header.Get("Accept-Encoding"); got != "" {
		t.Errorf("Accept-Encoding = %q on an upgrade handshake, want it absent — the client sent none", got)
	}
	// The extension offer is still declined here; that happens later, in the relay.
	if got := req.Header.Get("Sec-WebSocket-Extensions"); got != "permessage-deflate; client_max_window_bits" {
		t.Errorf("Sec-WebSocket-Extensions = %q, want it untouched at this stage", got)
	}
}

// The non-upgrade responses path still forces plaintext, so the terminal-SSE cut keeps working.
func TestPrepareCapturedRequestHeadersForcesPlaintextOnResponsesPost(t *testing.T) {
	raw := "POST /backend-api/codex/responses HTTP/1.1\r\nHost: chatgpt.com\r\n" +
		"Accept-Encoding: gzip, br\r\nContent-Length: 2\r\n\r\n{}"
	req, err := http.ReadRequest(bufio.NewReader(strings.NewReader(raw)))
	if err != nil {
		t.Fatalf("read request: %v", err)
	}

	if prepareCapturedRequestHeaders(req) {
		t.Fatal("prepareCapturedRequestHeaders() = true for a plain POST, want false")
	}
	if got := req.Header.Get("Accept-Encoding"); got != "identity" {
		t.Errorf("Accept-Encoding = %q, want identity so the terminal-SSE cut sees plaintext", got)
	}
}

// Claude Code shares this capture path with Codex, so the Codex-driven ordering fix must be a
// no-op for it: /v1/messages is not the responses family, and Claude Code does not upgrade. Its
// request must come out of prepareCapturedRequestHeaders byte-identical.
func TestPrepareCapturedRequestHeadersLeavesClaudeCodeUntouched(t *testing.T) {
	raw := "POST /v1/messages HTTP/1.1\r\nHost: api.anthropic.com\r\n" +
		"User-Agent: claude-cli/1.0.128 (external, cli)\r\n" +
		"Accept-Encoding: gzip, deflate, br\r\n" +
		"X-Initiator: user\r\n" +
		"Anthropic-Version: 2023-06-01\r\n" +
		"Anthropic-Beta: fine-grained-tool-streaming-2025-05-14\r\n" +
		"X-Api-Key: sk-ant-client\r\n" +
		"Content-Length: 2\r\n\r\n{}"
	req, err := http.ReadRequest(bufio.NewReader(strings.NewReader(raw)))
	if err != nil {
		t.Fatalf("read request: %v", err)
	}
	before := req.Header.Clone()

	if prepareCapturedRequestHeaders(req) {
		t.Fatal("prepareCapturedRequestHeaders() = true for a Claude Code POST, want false")
	}

	if len(req.Header) != len(before) {
		t.Errorf("header count changed from %d to %d", len(before), len(req.Header))
	}
	for name, want := range before {
		got := req.Header.Values(name)
		if len(got) != len(want) {
			t.Errorf("header %s = %v, want %v", name, got, want)
			continue
		}
		for i := range want {
			if got[i] != want[i] {
				t.Errorf("header %s = %q, want %q", name, got[i], want[i])
			}
		}
	}
	// The two that would bite: neither may appear or change.
	if got := req.Header.Get("Accept-Encoding"); got != "gzip, deflate, br" {
		t.Errorf("Accept-Encoding = %q, want the client's value — /v1/messages is not the responses family", got)
	}
	if got := req.Header.Get("X-Initiator"); got != "user" {
		t.Errorf("X-Initiator = %q, want user — the override is a separate, config-gated step", got)
	}
}

// The suppression has to hold on the absolute-URL path too, which reaches the upstream through
// http.Transport rather than Request.Write. Same underlying logic, but it is worth proving
// end to end rather than assuming the two paths agree.
func TestHandleHTTPForwardSendsNoDefaultUserAgent(t *testing.T) {
	tests := []struct {
		name string
		path string // capturable vs the raw-forward branch
	}{
		{name: "capturable path", path: "/v1/messages"},
		{name: "non-capturable path", path: "/health"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			gotUA := make(chan string, 1)
			upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				// Read from the raw map: r.Header.Get would not distinguish absent from empty.
				values, ok := r.Header["User-Agent"]
				if !ok {
					gotUA <- "<absent>"
				} else {
					gotUA <- strings.Join(values, ",")
				}
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(`{}`))
			}))
			defer upstream.Close()

			upstreamURL, err := url.Parse(upstream.URL)
			if err != nil {
				t.Fatalf("parse upstream URL: %v", err)
			}

			s := &Server{
				allowPrivateDestinations: true,
				httpClient:               upstream.Client(),
				enabled:                  true,
				interceptDomains:         map[string]bool{strings.ToLower(upstreamURL.Hostname()): true},
				configProvider:           stubConfigProvider{},
			}

			req := httptest.NewRequest(http.MethodPost, upstream.URL+tt.path, strings.NewReader("{}"))
			req.Header.Del("User-Agent") // httptest may not set one, but be explicit
			s.handleHTTPForward(httptest.NewRecorder(), req)

			select {
			case ua := <-gotUA:
				if ua != "<absent>" {
					t.Errorf("upstream saw User-Agent %q, want it absent — the client sent none", ua)
				}
			case <-time.After(5 * time.Second):
				t.Fatal("upstream never received the request")
			}
		})
	}
}

// suppressDefaultUserAgent writes a blank User-Agent into the live header map, and that map is
// what the observability layer clones. The sentinel is never sent, so it must not surface in
// Discovery either — otherwise the injected header simply moves from the wire to the audit
// trail, which is the same defect in a different place.
func TestDiscoveryOmitsBlankUserAgentSentinel(t *testing.T) {
	headers := http.Header{}
	headers.Set("X-Api-Key", "sk-client")
	suppressDefaultUserAgent(headers)
	if _, ok := headers["User-Agent"]; !ok {
		t.Fatal("suppressDefaultUserAgent did not insert the sentinel; test would be vacuous")
	}

	store, err := NewDiscoveryStore(filepath.Join(t.TempDir(), "forward-proxy-discovery.json"))
	if err != nil {
		t.Fatalf("new discovery store: %v", err)
	}
	s := &Server{allowPrivateDestinations: true, discoveryStore: store, discoveryEnabled: true, enabled: true}
	s.recordDiscovery(DiscoveryEvent{
		Host:           "api.anthropic.com",
		Port:           "443",
		Transport:      DiscoveryTransportMITM,
		Intercepted:    true,
		Method:         http.MethodPost,
		Path:           "/v1/messages",
		RequestHeaders: headers.Clone(),
		SeenAt:         time.Now(),
	})

	entries := store.List()
	if len(entries) != 1 {
		t.Fatalf("recorded %d entries, want 1", len(entries))
	}
	if got, ok := entries[0].LastRequestHeadersRaw["User-Agent"]; ok {
		t.Errorf("discovery recorded User-Agent %q; the client sent none", got)
	}
	// The rest of the client's headers must still be recorded.
	if len(entries[0].LastRequestHeadersRaw) == 0 {
		t.Error("discovery dropped every header, want the client's real ones kept")
	}
}

// The caller's request is still in flight when saveDebugLog runs, so filtering the sentinel
// must not mutate it.
func TestHeadersWithoutBlankUserAgentDoesNotMutateInput(t *testing.T) {
	headers := http.Header{}
	suppressDefaultUserAgent(headers)

	cleaned, changed := headersWithoutBlankUserAgent(headers)
	if !changed {
		t.Fatal("headersWithoutBlankUserAgent reported no change, want the sentinel removed")
	}
	if _, ok := cleaned["User-Agent"]; ok {
		t.Error("returned headers still carry the sentinel")
	}
	if _, ok := headers["User-Agent"]; !ok {
		t.Error("input was mutated; the request is still being written upstream")
	}

	// A real client User-Agent must survive untouched, and avoid a needless clone.
	real := http.Header{}
	real.Set("User-Agent", "claude-cli/1.0")
	if _, changed := headersWithoutBlankUserAgent(real); changed {
		t.Error("a real User-Agent was treated as the sentinel")
	}
}

func TestDecoderForReturnsNilForPlaintext(t *testing.T) {
	for _, encoding := range []string{"", "  ", "identity", "IDENTITY", "unknown-codec"} {
		if decoderFor(encoding) != nil {
			t.Errorf("decoderFor(%q) returned a decoder, want nil so the tee stays synchronous", encoding)
		}
	}
	for _, encoding := range []string{"gzip", "x-gzip", "deflate", "br", "zstd", " GZIP "} {
		if decoderFor(encoding) == nil {
			t.Errorf("decoderFor(%q) = nil, want a decoder", encoding)
		}
	}
}

func TestChanReaderReassemblesChunks(t *testing.T) {
	chunks := make(chan []byte, 3)
	chunks <- []byte("hello ")
	chunks <- []byte("chunked ")
	chunks <- []byte("world")
	close(chunks)

	got, err := io.ReadAll(&chanReader{chunks: chunks})
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	if string(got) != "hello chunked world" {
		t.Errorf("got %q, want %q", got, "hello chunked world")
	}
}

func TestChanReaderZeroLengthRead(t *testing.T) {
	chunks := make(chan []byte, 1)
	chunks <- []byte("data")
	r := &chanReader{chunks: chunks}

	n, err := r.Read(nil)
	if n != 0 || err != nil {
		t.Fatalf("Read(nil) = (%d, %v), want (0, nil) without consuming a chunk", n, err)
	}

	buf := make([]byte, 4)
	if n, err := r.Read(buf); err != nil || string(buf[:n]) != "data" {
		t.Fatalf("Read = (%q, %v), want (\"data\", nil)", buf[:n], err)
	}
}

func TestIsAIEndpointUnaffectedByPassthrough(t *testing.T) {
	// Guard the path list the capture path keys off of, since non-AI paths are now
	// forwarded with no header rewriting at all.
	for _, path := range []string{"/v1/messages", "/v1/chat/completions", "/v1/responses", "/v1beta/models/gemini-2.5-pro:generateContent"} {
		if !isAIEndpoint(strings.ToLower(path)) {
			t.Errorf("isAIEndpoint(%q) = false, want true", path)
		}
	}
	if isAIEndpoint("/health") {
		t.Error("isAIEndpoint(\"/health\") = true, want false")
	}
}

func TestSaveDebugLogDecompressesNonCodeiumRequestBodies(t *testing.T) {
	const jsonReq = `{"model":"gpt-5.6-luna","input":[{"role":"user","content":"hello"}],"stream":true}`

	tests := []struct {
		name          string
		encoding      string
		body          []byte
		wantDecoded   bool
		wantEncoding  string
		wantDebugBody string
	}{
		{
			name:          "zstd compressed request",
			encoding:      "zstd",
			body:          zstdBytes(t, jsonReq),
			wantDecoded:   true,
			wantDebugBody: jsonReq,
		},
		{
			name:          "gzip compressed request",
			encoding:      "gzip",
			body:          gzipBytes(t, jsonReq),
			wantDecoded:   true,
			wantDebugBody: jsonReq,
		},
		{
			name:          "stacked encoding left untouched",
			encoding:      "gzip, br",
			body:          []byte("raw-stacked-bytes"),
			wantDecoded:   false,
			wantEncoding:  "gzip, br",
			wantDebugBody: "raw-stacked-bytes",
		},
		{
			name:          "corrupt compressed body falls back to raw",
			encoding:      "zstd",
			body:          []byte("not-actually-zstd"),
			wantDecoded:   false,
			wantEncoding:  "zstd",
			wantDebugBody: "not-actually-zstd",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			manager := newForwardProxyTestRequestLogManager(t)
			s := &Server{
				requestLogManager: manager,
				enabled:           true,
				configProvider:    stubConfigProvider{debugEnabled: true, maxBodySize: 1 << 20},
			}

			req := httptest.NewRequest(http.MethodPost, "https://api.openai.com/v1/responses", nil)
			req.Header.Set("Content-Encoding", tc.encoding)
			req.Header.Set("Content-Length", "999")

			pendingLog, _ := createInterceptedPendingLog(req, time.Now(), "api.openai.com", decodedNonCodeiumRequestBody(req, tc.body), "", "", "api.openai.com")
			if err := manager.Add(pendingLog); err != nil {
				t.Fatalf("manager.Add: %v", err)
			}
			pending := pendingLog.ID

			if tc.wantDecoded && pendingLog.Model != "gpt-5.6-luna" {
				t.Errorf("pending Model = %q, want gpt-5.6-luna extracted from decoded body", pendingLog.Model)
			}

			s.saveDebugLog(pending, req, tc.body, http.StatusOK, http.Header{"Content-Type": []string{"application/json"}}, []byte(`{"ok":true}`), nil)

			// Caller's request headers must not be mutated.
			if got := req.Header.Get("Content-Encoding"); got != tc.encoding {
				t.Fatalf("caller Content-Encoding mutated to %q, want %q", got, tc.encoding)
			}
			if got := req.Header.Get("Content-Length"); got != "999" {
				t.Fatalf("caller Content-Length mutated to %q, want 999", got)
			}

			entry, err := manager.GetDebugLog(pending)
			if err != nil {
				t.Fatalf("GetDebugLog: %v", err)
			}
			if entry == nil {
				t.Fatal("GetDebugLog returned nil")
			}
			if entry.RequestBody != tc.wantDebugBody {
				t.Errorf("RequestBody = %q, want %q", entry.RequestBody, tc.wantDebugBody)
			}
			if tc.wantDecoded {
				if _, ok := entry.RequestHeaders["Content-Encoding"]; ok {
					t.Errorf("Content-Encoding should be stripped from stored debug headers, got %q", entry.RequestHeaders["Content-Encoding"])
				}
				if _, ok := entry.RequestHeaders["Content-Length"]; ok {
					t.Errorf("Content-Length should be stripped from stored debug headers, got %q", entry.RequestHeaders["Content-Length"])
				}
			} else if got := entry.RequestHeaders["Content-Encoding"]; got != tc.wantEncoding {
				t.Errorf("stored Content-Encoding = %q, want %q", got, tc.wantEncoding)
			}
		})
	}
}

func TestDecodeBodyWithEncodingEnforcesMaxDecodedBytes(t *testing.T) {
	// Build a highly compressible payload just above maxDecodedBytes.
	oversized := bytes.Repeat([]byte("a"), maxDecodedBytes+1024)
	var buf bytes.Buffer
	w, err := zstd.NewWriter(&buf)
	if err != nil {
		t.Fatalf("zstd writer: %v", err)
	}
	if _, err := w.Write(oversized); err != nil {
		t.Fatalf("zstd write: %v", err)
	}
	if err := w.Close(); err != nil {
		t.Fatalf("zstd close: %v", err)
	}

	if got := decodeBodyWithEncoding(buf.Bytes(), "zstd"); got != nil {
		t.Errorf("decodeBodyWithEncoding returned %d bytes for oversized payload, want nil", len(got))
	}
}

func TestSaveDebugLogHeaderOnlyPreservesWireRequestHeaders(t *testing.T) {
	manager := newForwardProxyTestRequestLogManager(t)
	s := &Server{
		requestLogManager: manager,
		enabled:           true,
		configProvider:    stubConfigProvider{debugEnabled: false, maxBodySize: 1 << 20},
	}

	compressed := zstdBytes(t, `{"model":"gpt-5.6-luna","stream":true}`)
	req := httptest.NewRequest(http.MethodPost, "https://api.openai.com/v1/responses", nil)
	req.Header.Set("Content-Encoding", "zstd")
	req.Header.Set("Content-Length", "123")

	pendingLog, _ := createInterceptedPendingLog(req, time.Now(), "api.openai.com", decodedNonCodeiumRequestBody(req, compressed), "", "", "api.openai.com")
	if err := manager.Add(pendingLog); err != nil {
		t.Fatalf("manager.Add: %v", err)
	}

	s.saveDebugLog(pendingLog.ID, req, compressed, http.StatusOK, http.Header{"Content-Type": []string{"application/json"}}, []byte(`{"ok":true}`), nil)

	entry, err := manager.GetDebugLog(pendingLog.ID)
	if err != nil {
		t.Fatalf("GetDebugLog: %v", err)
	}
	if entry == nil {
		t.Fatal("GetDebugLog returned nil")
	}
	if entry.RequestBody != "" {
		t.Errorf("RequestBody = %q, want empty in header-only mode", entry.RequestBody)
	}
	if got := entry.RequestHeaders["Content-Encoding"]; got != "zstd" {
		t.Errorf("stored Content-Encoding = %q, want zstd in header-only mode", got)
	}
	if got := entry.RequestHeaders["Content-Length"]; got != "123" {
		t.Errorf("stored Content-Length = %q, want 123 in header-only mode", got)
	}
}
