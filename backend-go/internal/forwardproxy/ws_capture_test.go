package forwardproxy

import (
	"bufio"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/JillVernus/cc-bridge/internal/requestlog"
	"github.com/gorilla/websocket"
)

type stubConfigProvider struct {
	debugEnabled bool
	maxBodySize  int
}

func (p stubConfigProvider) IsDebugLogEnabled() bool     { return p.debugEnabled }
func (p stubConfigProvider) GetDebugLogMaxBodySize() int { return p.maxBodySize }

// codexResponsesEvents is the upstream half of one Codex turn: a couple of streamed deltas
// followed by the terminal event carrying usage under "response.usage".
var codexResponsesEvents = []string{
	`{"type":"response.created","response":{"id":"resp_abc","model":"gpt-5.6-luna"}}`,
	`{"type":"response.output_text.delta","delta":"Hel"}`,
	`{"type":"response.output_text.delta","delta":"lo"}`,
	`{"type":"response.completed","response":{"id":"resp_abc","model":"gpt-5.6-luna","usage":{"input_tokens":1200,"input_tokens_details":{"cached_tokens":200},"output_tokens":42,"total_tokens":1242}}}`,
}

// newCodexUpstream serves the upstream half of the WebSocket over real TCP, so the relay is
// driven by an actual RFC 6455 implementation rather than hand-rolled frames.
func newCodexUpstream(t *testing.T, received chan<- string) *httptest.Server {
	t.Helper()

	upgrader := websocket.Upgrader{}
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		received <- r.Header.Get("Sec-WebSocket-Extensions")

		conn, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			t.Errorf("upstream upgrade failed: %v", err)
			return
		}
		defer conn.Close()

		for {
			_, payload, err := conn.ReadMessage()
			if err != nil {
				return
			}
			received <- string(payload)
			for _, event := range codexResponsesEvents {
				if err := conn.WriteMessage(websocket.TextMessage, []byte(event)); err != nil {
					return
				}
			}
		}
	}))
}

// dialThroughRelay wires a gorilla client to the relay, and the relay to upstreamAddr, the
// way handleMITMConnect does after the tunnel's TLS handshake.
func dialThroughRelay(t *testing.T, s *Server, upstreamAddr string, path string) (*websocket.Conn, func()) {
	t.Helper()

	clientSide, proxyClientSide := net.Pipe()
	upstreamConn, err := net.Dial("tcp", upstreamAddr)
	if err != nil {
		t.Fatalf("dial upstream: %v", err)
	}

	type dialResult struct {
		conn *websocket.Conn
		err  error
	}
	dialed := make(chan dialResult, 1)
	go func() {
		// NetDial hands the dialer the pipe into the proxy, so the client's handshake and
		// frames travel the same route a real Codex process would take.
		// Compression is enabled so the handshake carries a real
		// "Sec-WebSocket-Extensions: permessage-deflate" offer, matching Codex: its
		// websocket_config() sets permessage_deflate unconditionally. Without this the
		// "extension stripped" assertion below passes vacuously, because there is nothing
		// for declinePermessageDeflate to strip.
		dialer := websocket.Dialer{
			NetDial:           func(_, _ string) (net.Conn, error) { return clientSide, nil },
			EnableCompression: true,
		}
		conn, _, err := dialer.Dial("ws://chatgpt.com"+path, http.Header{"Originator": []string{"codex-tui"}})
		dialed <- dialResult{conn: conn, err: err}
	}()

	// The request loop reads the handshake before handing the connection to the relay.
	clientReader := bufio.NewReader(proxyClientSide)
	req, err := http.ReadRequest(clientReader)
	if err != nil {
		t.Fatalf("read handshake: %v", err)
	}
	req.URL.Scheme = "https"
	req.URL.Host = "chatgpt.com:443"
	req.RequestURI = ""

	relayDone := make(chan struct{})
	go func() {
		defer close(relayDone)
		s.relayUpgradedConnection(proxyClientSide, upstreamConn, clientReader, bufio.NewReader(upstreamConn), req, "chatgpt.com")
	}()

	var client *websocket.Conn
	select {
	case res := <-dialed:
		if res.err != nil {
			t.Fatalf("client handshake through relay failed: %v", res.err)
		}
		client = res.conn
	case <-time.After(10 * time.Second):
		t.Fatal("client handshake never completed through the relay")
	}

	return client, func() {
		_ = client.Close()
		_ = clientSide.Close()
		_ = proxyClientSide.Close()
		_ = upstreamConn.Close()
		select {
		case <-relayDone:
		case <-time.After(5 * time.Second):
			t.Error("relay did not return after the connection closed")
		}
	}
}

// fetchLogByID reads a row back through GetRecent rather than GetByID, because GetByID does
// not select the status column and always reports an empty Status.
func fetchLogByID(t *testing.T, manager *requestlog.Manager, id string) *requestlog.RequestLog {
	t.Helper()

	listed, err := manager.GetRecent(&requestlog.RequestLogFilter{})
	if err != nil {
		t.Fatalf("GetRecent: %v", err)
	}
	for i := range listed.Requests {
		if listed.Requests[i].ID == id {
			return &listed.Requests[i]
		}
	}
	return nil
}

func waitForLog(t *testing.T, manager *requestlog.Manager, want func(*requestlog.RequestLog) bool) *requestlog.RequestLog {
	t.Helper()

	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		listed, err := manager.GetRecent(&requestlog.RequestLogFilter{})
		if err != nil {
			t.Fatalf("GetRecent: %v", err)
		}
		for i := range listed.Requests {
			if want(&listed.Requests[i]) {
				return &listed.Requests[i]
			}
		}
		time.Sleep(25 * time.Millisecond)
	}
	return nil
}

// The end-to-end case this whole feature exists for: Codex opens a WebSocket to
// chatgpt.com/backend-api/codex/responses, and the turn has to land in the request log with
// usage, while the client still receives every byte the upstream sent.
func TestRelayUpgradedConnectionCapturesCodexWebSocketTurn(t *testing.T) {
	received := make(chan string, 16)
	upstream := newCodexUpstream(t, received)
	defer upstream.Close()

	manager := newForwardProxyTestRequestLogManager(t)
	s := &Server{
		requestLogManager: manager,
		enabled:           true,
		configProvider:    stubConfigProvider{debugEnabled: true, maxBodySize: 1 << 20},
	}

	client, cleanup := dialThroughRelay(t, s, upstream.Listener.Addr().String(), "/backend-api/codex/responses")
	defer cleanup()

	// The relay must have declined compression on the client's behalf.
	select {
	case ext := <-received:
		if ext != "" {
			t.Errorf("upstream saw Sec-WebSocket-Extensions %q, want it stripped", ext)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("upstream never reported the handshake extensions")
	}

	create := `{"type":"response.create","model":"gpt-5.6-luna","prompt_cache_key":"sess-9f2","reasoning":{"effort":"medium"},"service_tier":"priority"}`
	if err := client.WriteMessage(websocket.TextMessage, []byte(create)); err != nil {
		t.Fatalf("client write: %v", err)
	}

	select {
	case got := <-received:
		if got != create {
			t.Errorf("upstream received %q, want the client frame verbatim %q", got, create)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("client frame never reached the upstream")
	}

	// Every upstream event must reach the client unchanged.
	if err := client.SetReadDeadline(time.Now().Add(10 * time.Second)); err != nil {
		t.Fatalf("set read deadline: %v", err)
	}
	for i, want := range codexResponsesEvents {
		_, payload, err := client.ReadMessage()
		if err != nil {
			t.Fatalf("client read event %d: %v", i, err)
		}
		if string(payload) != want {
			t.Errorf("client event %d = %q, want %q", i, payload, want)
		}
	}

	record := waitForLog(t, manager, func(r *requestlog.RequestLog) bool {
		return r.Endpoint == "/backend-api/codex/responses" && r.Status == requestlog.StatusCompleted
	})
	if record == nil {
		t.Fatal("no completed request log row was written for the captured WebSocket turn")
	}

	if record.Type != "responses" {
		t.Errorf("Type = %q, want responses", record.Type)
	}
	if record.Transport != "ws" {
		t.Errorf("Transport = %q, want ws", record.Transport)
	}
	if record.ChannelUID != forwardProxyChannelUID {
		t.Errorf("ChannelUID = %q, want %q", record.ChannelUID, forwardProxyChannelUID)
	}
	// This handshake carries no credential, so there is no subscription to name.
	if record.ChannelName != forwardProxyChannelName {
		t.Errorf("ChannelName = %q, want %q", record.ChannelName, forwardProxyChannelName)
	}
	if record.Model != "gpt-5.6-luna" {
		t.Errorf("Model = %q, want gpt-5.6-luna", record.Model)
	}
	if record.SessionID != "sess-9f2" {
		t.Errorf("SessionID = %q, want sess-9f2 from prompt_cache_key", record.SessionID)
	}
	if record.ReasoningEffort != "medium" {
		t.Errorf("ReasoningEffort = %q, want medium", record.ReasoningEffort)
	}
	if record.ServiceTier != "priority" {
		t.Errorf("ServiceTier = %q, want priority", record.ServiceTier)
	}
	// 1200 reported input tokens, 200 of them cached.
	if record.InputTokens != 1000 {
		t.Errorf("InputTokens = %d, want 1000", record.InputTokens)
	}
	if record.CacheReadInputTokens != 200 {
		t.Errorf("CacheReadInputTokens = %d, want 200", record.CacheReadInputTokens)
	}
	if record.OutputTokens != 42 {
		t.Errorf("OutputTokens = %d, want 42", record.OutputTokens)
	}
	if record.FirstTokenTime == nil {
		t.Error("FirstTokenTime was not captured")
	}

	// The audit trail: the create frame and every upstream event.
	debug, err := manager.GetDebugLog(record.ID)
	if err != nil {
		t.Fatalf("GetDebugLog: %v", err)
	}
	if debug == nil {
		t.Fatal("no debug log entry was stored for the captured turn")
	}
	if debug.RequestBody != create {
		t.Errorf("debug RequestBody = %q, want the response.create frame", debug.RequestBody)
	}
	for _, event := range codexResponsesEvents {
		if !strings.Contains(debug.ResponseBody, event) {
			t.Errorf("debug ResponseBody is missing event %q", event)
		}
	}
}

// A single connection carries many turns; each must get its own row.
func TestRelayUpgradedConnectionCapturesEachTurnSeparately(t *testing.T) {
	received := make(chan string, 32)
	upstream := newCodexUpstream(t, received)
	defer upstream.Close()

	manager := newForwardProxyTestRequestLogManager(t)
	s := &Server{requestLogManager: manager, enabled: true}

	client, cleanup := dialThroughRelay(t, s, upstream.Listener.Addr().String(), "/backend-api/codex/responses")
	defer cleanup()
	<-received // handshake extensions

	if err := client.SetReadDeadline(time.Now().Add(10 * time.Second)); err != nil {
		t.Fatalf("set read deadline: %v", err)
	}
	for turn := range 3 {
		create := `{"type":"response.create","model":"gpt-5.6-luna","prompt_cache_key":"sess-multi"}`
		if err := client.WriteMessage(websocket.TextMessage, []byte(create)); err != nil {
			t.Fatalf("turn %d write: %v", turn, err)
		}
		<-received
		for range codexResponsesEvents {
			if _, _, err := client.ReadMessage(); err != nil {
				t.Fatalf("turn %d read: %v", turn, err)
			}
		}
	}

	deadline := time.Now().Add(10 * time.Second)
	var completed int
	for time.Now().Before(deadline) {
		listed, err := manager.GetRecent(&requestlog.RequestLogFilter{})
		if err != nil {
			t.Fatalf("GetRecent: %v", err)
		}
		completed = 0
		for _, r := range listed.Requests {
			if r.Endpoint == "/backend-api/codex/responses" && r.Status == requestlog.StatusCompleted {
				completed++
			}
		}
		if completed >= 3 {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	if completed != 3 {
		t.Errorf("logged %d completed turns, want 3", completed)
	}
}

// A WebSocket on a path we do not understand stays on the untouched blind relay.
func TestRelayUpgradedConnectionSkipsUnknownPaths(t *testing.T) {
	received := make(chan string, 16)
	upstream := newCodexUpstream(t, received)
	defer upstream.Close()

	manager := newForwardProxyTestRequestLogManager(t)
	s := &Server{requestLogManager: manager, enabled: true}

	client, cleanup := dialThroughRelay(t, s, upstream.Listener.Addr().String(), "/graphql")
	defer cleanup()

	// A blind relay forwards the client's handshake untouched, compression offer included.
	select {
	case <-received:
	case <-time.After(5 * time.Second):
		t.Fatal("upstream never reported the handshake")
	}

	if err := client.WriteMessage(websocket.TextMessage, []byte(`{"type":"response.create","model":"x"}`)); err != nil {
		t.Fatalf("client write: %v", err)
	}
	<-received

	if err := client.SetReadDeadline(time.Now().Add(5 * time.Second)); err != nil {
		t.Fatalf("set read deadline: %v", err)
	}
	if _, _, err := client.ReadMessage(); err != nil {
		t.Fatalf("client read: %v", err)
	}

	listed, err := manager.GetRecent(&requestlog.RequestLogFilter{})
	if err != nil {
		t.Fatalf("GetRecent: %v", err)
	}
	if len(listed.Requests) != 0 {
		t.Errorf("logged %d rows for an unknown WebSocket path, want 0", len(listed.Requests))
	}
}

// An upstream error event must close the row out as an error rather than leave it pending.
func TestWSCaptureTrackerRecordsUpstreamError(t *testing.T) {
	manager := newForwardProxyTestRequestLogManager(t)
	s := &Server{requestLogManager: manager, enabled: true}

	req, err := http.NewRequest(http.MethodGet, "https://chatgpt.com/backend-api/codex/responses", nil)
	if err != nil {
		t.Fatalf("new request: %v", err)
	}
	tracker := newWSCaptureTracker(s, req, "chatgpt.com", xInitiatorCostWindowRef{})

	tracker.observeClientMessage([]byte(`{"type":"response.create","model":"gpt-5.6-luna"}`))
	tracker.observeUpstreamMessage([]byte(`{"type":"error","error":{"message":"rate limited"}}`))

	record := fetchLogByID(t, manager, tracker.requestLogID)
	if record == nil {
		t.Fatal("no row was written")
	}
	if record.Status != requestlog.StatusError {
		t.Errorf("Status = %q, want error", record.Status)
	}
	if !strings.Contains(record.Error, "rate limited") {
		t.Errorf("Error = %q, want it to carry the upstream message", record.Error)
	}
	if record.HTTPStatus != http.StatusBadGateway {
		t.Errorf("HTTPStatus = %d, want 502", record.HTTPStatus)
	}
}

// A socket that drops mid-response must not strand the row as pending forever.
func TestWSCaptureTrackerFinishesAbandonedRow(t *testing.T) {
	manager := newForwardProxyTestRequestLogManager(t)
	s := &Server{requestLogManager: manager, enabled: true}

	req, err := http.NewRequest(http.MethodGet, "https://chatgpt.com/backend-api/codex/responses", nil)
	if err != nil {
		t.Fatalf("new request: %v", err)
	}
	tracker := newWSCaptureTracker(s, req, "chatgpt.com", xInitiatorCostWindowRef{})

	tracker.observeClientMessage([]byte(`{"type":"response.create","model":"gpt-5.6-luna"}`))
	tracker.observeUpstreamMessage([]byte(`{"type":"response.output_text.delta","delta":"partial"}`))
	tracker.finish()

	record := fetchLogByID(t, manager, tracker.requestLogID)
	if record == nil {
		t.Fatal("no row was written")
	}
	if record.Status != requestlog.StatusError {
		t.Errorf("Status = %q, want error after an abandoned response", record.Status)
	}
	if record.HTTPStatus != 499 {
		t.Errorf("HTTPStatus = %d, want 499", record.HTTPStatus)
	}

	// A completion arriving after finish must not resurrect the row.
	tracker.observeUpstreamMessage([]byte(`{"type":"response.completed","response":{"usage":{"output_tokens":9}}}`))
	after := fetchLogByID(t, manager, tracker.requestLogID)
	if after == nil {
		t.Fatal("row disappeared after a late completion")
	}
	if after.Status != requestlog.StatusError {
		t.Errorf("Status = %q after a late completion, want it to stay error", after.Status)
	}
}

func TestParseResponsesJSONUsageReadsStreamedCompletionShape(t *testing.T) {
	event := `{"type":"response.completed","response":{"model":"gpt-5.6-luna","usage":{"input_tokens":900,"input_tokens_details":{"cached_tokens":150,"cache_write_tokens":50},"output_tokens":31,"total_tokens":931}}}`

	usage := parseResponsesJSONUsage([]byte(event), "gpt-5.6-luna")
	if usage == nil {
		t.Fatal("parseResponsesJSONUsage returned nil")
	}
	if usage.Model != "gpt-5.6-luna" {
		t.Errorf("Model = %q, want gpt-5.6-luna", usage.Model)
	}
	if usage.OutputTokens != 31 {
		t.Errorf("OutputTokens = %d, want 31", usage.OutputTokens)
	}
	if usage.CacheReadInputTokens != 150 {
		t.Errorf("CacheReadInputTokens = %d, want 150", usage.CacheReadInputTokens)
	}
	if usage.TotalTokens != 931 {
		t.Errorf("TotalTokens = %d, want 931", usage.TotalTokens)
	}
	// 900 reported, 150 cached and 50 written are carved out of it.
	if usage.InputTokens != 700 {
		t.Errorf("InputTokens = %d, want 700", usage.InputTokens)
	}
	if usage.CacheCreationInputTokens != 50 {
		t.Errorf("CacheCreationInputTokens = %d, want 50", usage.CacheCreationInputTokens)
	}
}

// Guard the assumption the tracker leans on: the create frame carries the fields the row is
// built from, in the shape Codex actually sends.
func TestCodexCreateFrameShape(t *testing.T) {
	create := `{"type":"response.create","model":"gpt-5.6-luna","prompt_cache_key":"sess-9f2","reasoning":{"effort":"medium"}}`
	var probe map[string]any
	if err := json.Unmarshal([]byte(create), &probe); err != nil {
		t.Fatalf("create frame is not valid JSON: %v", err)
	}

	clientID, sessionID := extractInterceptedClientSession("responses", []byte(create))
	if sessionID != "sess-9f2" {
		t.Errorf("sessionID = %q, want sess-9f2", sessionID)
	}
	if clientID != "" {
		t.Errorf("clientID = %q, want empty: Codex sends no user field", clientID)
	}
}

// When the upstream refuses the upgrade there are no frames to parse. The relay must forward
// the refusal verbatim and fall back to a blind copy rather than logging a phantom row.
func TestRelayUpgradedConnectionDegradesWhenUpgradeRefused(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	defer listener.Close()

	const refusal = "HTTP/1.1 401 Unauthorized\r\nContent-Length: 0\r\n\r\n"
	go func() {
		conn, err := listener.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		if _, err := http.ReadRequest(bufio.NewReader(conn)); err != nil {
			return
		}
		_, _ = conn.Write([]byte(refusal))
	}()

	manager := newForwardProxyTestRequestLogManager(t)
	s := &Server{requestLogManager: manager, enabled: true}

	clientSide, proxyClientSide := net.Pipe()
	defer clientSide.Close()
	defer proxyClientSide.Close()

	upstreamConn, err := net.Dial("tcp", listener.Addr().String())
	if err != nil {
		t.Fatalf("dial upstream: %v", err)
	}
	defer upstreamConn.Close()

	handshake := "GET /backend-api/codex/responses HTTP/1.1\r\nHost: chatgpt.com\r\n" +
		"Connection: Upgrade\r\nUpgrade: websocket\r\n" +
		"Sec-WebSocket-Key: dGhlIHNhbXBsZSBub25jZQ==\r\nSec-WebSocket-Version: 13\r\n" +
		"Sec-WebSocket-Extensions: permessage-deflate; client_max_window_bits\r\n\r\n"
	go func() { _, _ = clientSide.Write([]byte(handshake)) }()

	clientReader := bufio.NewReader(proxyClientSide)
	req, err := http.ReadRequest(clientReader)
	if err != nil {
		t.Fatalf("read handshake: %v", err)
	}
	req.URL.Scheme = "https"
	req.URL.Host = "chatgpt.com:443"
	req.RequestURI = ""

	relayDone := make(chan struct{})
	go func() {
		defer close(relayDone)
		s.relayUpgradedConnection(proxyClientSide, upstreamConn, clientReader, bufio.NewReader(upstreamConn), req, "chatgpt.com")
	}()

	// The client must still receive the refusal byte-for-byte.
	if got := readAtLeast(t, clientSide, len(refusal)); got != refusal {
		t.Errorf("client received %q, want the refusal verbatim %q", got, refusal)
	}

	clientSide.Close()
	proxyClientSide.Close()
	select {
	case <-relayDone:
	case <-time.After(5 * time.Second):
		t.Fatal("relay did not return after the refused upgrade")
	}

	listed, err := manager.GetRecent(&requestlog.RequestLogFilter{})
	if err != nil {
		t.Fatalf("GetRecent: %v", err)
	}
	if len(listed.Requests) != 0 {
		t.Errorf("logged %d rows for a refused upgrade, want 0", len(listed.Requests))
	}
}

// The WebSocket transport is where the two subscriptions actually show up — Codex uses it for
// every turn — and its frames carry no credentials, so the label has to come from the account the
// tracker resolved once from the handshake.
func TestWSCaptureTrackerNamesTheAccountOnBothRows(t *testing.T) {
	manager := newForwardProxyTestRequestLogManager(t)
	server := &Server{requestLogManager: manager}

	handshake := httptest.NewRequest(http.MethodGet, "https://chatgpt.com/backend-api/codex/responses", nil)
	handshake.Header.Set("Authorization", "Bearer "+testJWT(testCodexAccessTokenClaims))

	tracker := newWSCaptureTracker(server, handshake, "chatgpt.com", xInitiatorCostWindowRef{})
	tracker.observeClientMessage([]byte(`{"type":"response.create","model":"gpt-5.6-luna"}`))

	// The handshake carries the Codex bearer, so every row on this socket names that plan.
	const want = "ChatGPT (team)"
	pending := waitForLog(t, manager, func(r *requestlog.RequestLog) bool {
		return r.Status == requestlog.StatusPending
	})
	if pending == nil {
		t.Fatal("no pending row was written for the WebSocket turn")
	}
	if pending.ChannelName != want {
		t.Errorf("pending ChannelName = %q, want %q", pending.ChannelName, want)
	}

	tracker.observeUpstreamMessage([]byte(`{"type":"response.completed","response":{"model":"gpt-5.6-luna","usage":{"input_tokens":10,"output_tokens":2}}}`))

	completed := waitForLog(t, manager, func(r *requestlog.RequestLog) bool {
		return r.Status == requestlog.StatusCompleted
	})
	if completed == nil {
		t.Fatal("no completed row was written for the WebSocket turn")
	}
	if completed.ChannelName != want {
		t.Errorf("completed ChannelName = %q, want %q", completed.ChannelName, want)
	}
}

func TestWSCaptureTrackerCodexPersistentAndConfigUpdateEfforts(t *testing.T) {
	tests := []struct {
		name  string
		frame string
		want  string
	}{
		{
			name:  "persistent mode via per-frame client_metadata",
			frame: `{"type":"response.create","model":"gpt-6.3-astra","reasoning":{"effort":"disabled","context":"all_turns"},"client_metadata":{"x-codex-turn-metadata":"{\"reasoning_effort\":\"persistent\",\"request_kind\":\"turn\"}"}}`,
			want:  "persistent",
		},
		{
			name:  "mid-conversation configuration_update switch",
			frame: `{"type":"response.create","model":"gpt-6.3-astra","reasoning":{"effort":"low"},"input":[{"type":"configuration_update","reasoning":{"effort":"medium"}}]}`,
			want:  "medium",
		},
		{
			name:  "stale prewarm handshake header does not leak into frame without client_metadata",
			frame: `{"type":"response.create","model":"gpt-6.3-astra","reasoning":{"effort":"disabled"}}`,
			want:  "disabled",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			manager := newForwardProxyTestRequestLogManager(t)
			server := &Server{requestLogManager: manager}

			handshake := httptest.NewRequest(http.MethodGet, "https://chatgpt.com/backend-api/codex/responses", nil)
			handshake.Header.Set("X-Codex-Turn-Metadata", `{"reasoning_effort":"persistent","request_kind":"prewarm"}`)

			tracker := newWSCaptureTracker(server, handshake, "chatgpt.com", xInitiatorCostWindowRef{})
			tracker.observeClientMessage([]byte(tc.frame))

			pending := waitForLog(t, manager, func(r *requestlog.RequestLog) bool {
				return r.Status == requestlog.StatusPending
			})
			if pending == nil {
				t.Fatal("no pending row was written for the WebSocket turn")
			}
			if pending.ReasoningEffort != tc.want {
				t.Fatalf("pending ReasoningEffort = %q, want %q", pending.ReasoningEffort, tc.want)
			}
		})
	}
}
