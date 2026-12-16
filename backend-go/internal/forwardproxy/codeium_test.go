package forwardproxy

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"math"
	"net"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/JillVernus/cc-bridge/internal/requestlog"
)

// Test fixtures are hand-built wire messages modelled on the confirmed field
// layout — they carry no real sample data or credentials.

func varintField(num int, v uint64) []byte {
	var out []byte
	out = appendTag(out, num, protoWireVarint)
	var buf [binary.MaxVarintLen64]byte
	n := binary.PutUvarint(buf[:], v)
	return append(out, buf[:n]...)
}

func bytesField(num int, b []byte) []byte {
	var out []byte
	out = appendTag(out, num, protoWireBytes)
	var buf [binary.MaxVarintLen64]byte
	n := binary.PutUvarint(buf[:], uint64(len(b)))
	out = append(out, buf[:n]...)
	return append(out, b...)
}

func stringField(num int, s string) []byte {
	return bytesField(num, []byte(s))
}

func fixed64Field(num int, v float64) []byte {
	var out []byte
	out = appendTag(out, num, protoWireFixed64)
	var buf [8]byte
	binary.LittleEndian.PutUint64(buf[:], math.Float64bits(v))
	return append(out, buf[:]...)
}

func appendTag(out []byte, num, wire int) []byte {
	var buf [binary.MaxVarintLen64]byte
	n := binary.PutUvarint(buf[:], uint64(num<<3|wire))
	return append(out, buf[:n]...)
}

func concatBytes(parts ...[]byte) []byte {
	return bytes.Join(parts, nil)
}

func testGzip(t *testing.T, b []byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	if _, err := zw.Write(b); err != nil {
		t.Fatalf("gzip: %v", err)
	}
	if err := zw.Close(); err != nil {
		t.Fatalf("gzip close: %v", err)
	}
	return buf.Bytes()
}

func envelope(t *testing.T, flags byte, payload []byte) []byte {
	t.Helper()
	var out []byte
	out = append(out, flags)
	var lenBuf [4]byte
	binary.BigEndian.PutUint32(lenBuf[:], uint32(len(payload)))
	out = append(out, lenBuf[:]...)
	return append(out, payload...)
}

// testCodeiumRequest builds a Connect-framed GetChatMessage request with the
// fields the capture path reads: metadata, system prompt, one message of each
// confirmed role, a tool def, model, session and account.
func testCodeiumRequest(t *testing.T) []byte {
	t.Helper()
	metadata := concatBytes(
		stringField(1, "devin-cli"),
		stringField(2, "3000.0.0"),
		stringField(3, "devin-session-token$SECRET"),
		stringField(4, "en"),
		stringField(5, "linux"),
		stringField(12, "chisel"),
		stringField(21, "USERJWT"),
	)
	userMsg := concatBytes(
		stringField(1, "uuid-user"),
		varintField(2, 1),
		stringField(3, "say hi"),
	)
	toolCall := concatBytes(
		stringField(1, "exec:0#abc"),
		stringField(2, "exec"),
		stringField(3, `{"command":"echo hi"}`),
	)
	assistantMsg := concatBytes(
		stringField(1, "uuid-assistant"),
		varintField(2, 2),
		bytesField(6, toolCall),
		stringField(11, "thinking about it"),
		stringField(22, "swe-2-high"),
	)
	toolMsg := concatBytes(
		stringField(1, "uuid-tool"),
		varintField(2, 4),
		stringField(3, "hi\n"),
		stringField(7, "exec:0#abc"),
	)
	toolDef := concatBytes(
		stringField(1, "exec"),
		stringField(2, "run a command"),
		stringField(3, `{"type":"object","properties":{"command":{"type":"string"}}}`),
	)
	msg := concatBytes(
		bytesField(1, metadata),
		stringField(2, "SYSTEM PROMPT"),
		bytesField(3, userMsg),
		bytesField(3, assistantMsg),
		bytesField(3, toolMsg),
		varintField(7, 5),
		bytesField(8, varintField(3, 400)),
		bytesField(10, toolDef),
		stringField(16, "session-abc"),
		varintField(20, 1),
		stringField(21, "swe-2-high"),
		stringField(22, "exec-id-1"),
		stringField(28, "github|123:test-workspace"),
	)
	return envelope(t, connectFlagCompressed, testGzip(t, msg))
}

// testCodeiumFrame builds a response frame.
func testCodeiumFrame(parts ...[]byte) []byte {
	return concatBytes(parts...)
}

func testUsageStats(in, out, cacheWrite, cacheRead uint64, model string) []byte {
	var stats []byte
	stats = append(stats, varintField(2, in)...)
	stats = append(stats, varintField(3, out)...)
	if cacheWrite > 0 {
		stats = append(stats, varintField(4, cacheWrite)...)
	}
	stats = append(stats, varintField(5, cacheRead)...)
	stats = append(stats, stringField(9, model)...)
	return stats
}

func TestDetectInterceptedRequestKindCodeium(t *testing.T) {
	kind := detectInterceptedRequestKind("/exa.api_server_pb.ApiServerService/GetChatMessage")
	if kind.logType != codeiumLogType {
		t.Fatalf("expected codeium kind, got %q", kind.logType)
	}

	nonChat := []string{
		"/exa.api_server_pb.ApiServerService/GetCliModelConfigs",
		"/exa.api_server_pb.ApiServerService/AssignModel",
		"/exa.api_server_pb.ApiServerService/GetUserStatus",
		"/exa.seat_management_pb.SeatManagementService/GetUserStatus",
		"/exa.product_analytics_pb.ProductAnalyticsService/BatchRecordAnalyticsEvents",
	}
	for _, path := range nonChat {
		if kind := detectInterceptedRequestKind(path); kind.logType != forwardProxyLogType {
			t.Errorf("non-chat RPC %s must not be capturable, got %q", path, kind.logType)
		}
	}
}

func TestSplitConnectEnvelopes(t *testing.T) {
	t.Run("multiple envelopes", func(t *testing.T) {
		body := concatBytes(
			envelope(t, 0, []byte("aa")),
			envelope(t, connectFlagCompressed, []byte("bb")),
			envelope(t, connectFlagEndOfStream|connectFlagCompressed, []byte("{}")),
		)
		envs, rest, err := splitConnectEnvelopes(body)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if len(rest) != 0 {
			t.Fatalf("unexpected rest %d bytes", len(rest))
		}
		if len(envs) != 3 {
			t.Fatalf("expected 3 envelopes, got %d", len(envs))
		}
		if string(envs[2].payload) != "{}" {
			t.Fatalf("EOS payload = %q", envs[2].payload)
		}
	})

	t.Run("partial tail", func(t *testing.T) {
		full := envelope(t, 0, []byte("payload"))
		envs, rest, err := splitConnectEnvelopes(concatBytes(envelope(t, 0, []byte("x")), full[:7]))
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if len(envs) != 1 || len(rest) != 7 {
			t.Fatalf("envs=%d rest=%d", len(envs), len(rest))
		}
	})

	t.Run("invalid flags", func(t *testing.T) {
		_, _, err := splitConnectEnvelopes([]byte{0x40, 0, 0, 0, 0})
		if err == nil {
			t.Fatal("expected error for invalid flags")
		}
	})

	t.Run("garbage", func(t *testing.T) {
		_, _, err := splitConnectEnvelopes([]byte("not an envelope stream at all!!!"))
		if err == nil {
			t.Fatal("expected error for garbage input")
		}
	})
}

func TestDecodeCodeiumRequest(t *testing.T) {
	info := decodeCodeiumRequest(testCodeiumRequest(t), "")
	if info.err != nil {
		t.Fatalf("decode error: %v", info.err)
	}
	if info.model != "swe-2-high" {
		t.Errorf("model = %q", info.model)
	}
	if info.sessionID != "session-abc" {
		t.Errorf("sessionID = %q", info.sessionID)
	}
	if info.account != "github|123:test-workspace" {
		t.Errorf("account = %q", info.account)
	}
	if info.client != "devin-cli/3000.0.0" {
		t.Errorf("client = %q", info.client)
	}
}

func TestDecodeCodeiumRequestBareProto(t *testing.T) {
	// application/proto (unary) bodies are bare messages, not envelopes.
	bare := concatBytes(stringField(21, "swe-2-high"), stringField(16, "s1"))
	info := decodeCodeiumRequest(bare, "")
	if info.model != "swe-2-high" || info.sessionID != "s1" {
		t.Fatalf("bare decode: model=%q session=%q err=%v", info.model, info.sessionID, info.err)
	}
}

func TestDecodeCodeiumRequestHTTPEncoded(t *testing.T) {
	// Content-Encoding applies before Connect/protobuf decoding.
	body := testGzip(t, concatBytes(stringField(21, "swe-2-high"), stringField(16, "s1")))
	info := decodeCodeiumRequest(body, "gzip")
	if info.model != "swe-2-high" || info.sessionID != "s1" {
		t.Fatalf("encoded decode: model=%q session=%q err=%v", info.model, info.sessionID, info.err)
	}
}

func TestCodeiumClientSession(t *testing.T) {
	clientID, sessionID := codeiumClientSession(decodeCodeiumRequest(testCodeiumRequest(t), ""))
	if clientID != "github|123" {
		t.Errorf("clientID = %q", clientID)
	}
	if sessionID != "session-abc" {
		t.Errorf("sessionID = %q", sessionID)
	}
}

func TestCodeiumStreamParser(t *testing.T) {
	frames := [][]byte{
		testCodeiumFrame(stringField(1, "bot-1"), stringField(9, "reasoning")),
		testCodeiumFrame(stringField(3, "Hel"), bytesField(7, testUsageStats(89, 1, 0, 20224, "swe-2-high"))),
		testCodeiumFrame(stringField(3, "lo"), bytesField(7, testUsageStats(89, 2, 0, 20224, "swe-2-high"))),
		testCodeiumFrame(varintField(5, 2), bytesField(7, testUsageStats(89, 4, 0, 20224, "swe-2-high"))),
	}

	t.Run("whole body", func(t *testing.T) {
		var body []byte
		for _, f := range frames {
			body = append(body, envelope(t, connectFlagCompressed, testGzip(t, f))...)
		}
		body = append(body, envelope(t, connectFlagEndOfStream|connectFlagCompressed, testGzip(t, []byte("{}")))...)

		p := newCodeiumStreamParser("application/connect+proto")
		if _, err := p.Write(body); err != nil {
			t.Fatalf("write: %v", err)
		}
		usage := p.GetUsage()
		if usage.Model != "swe-2-high" || usage.InputTokens != 89 || usage.OutputTokens != 4 || usage.CacheReadInputTokens != 20224 {
			t.Fatalf("usage = %+v", usage)
		}
		if p.GetFirstTokenTime() == nil {
			t.Fatal("first token not recorded")
		}
		if p.EOSError() != "" {
			t.Fatalf("eos error = %q", p.EOSError())
		}
	})

	t.Run("chunked across envelope boundaries", func(t *testing.T) {
		var body []byte
		for _, f := range frames {
			body = append(body, envelope(t, 0, f)...)
		}
		p := newCodeiumStreamParser("application/connect+proto")
		// Feed one byte at a time — envelopes must assemble across chunks.
		for i := 0; i < len(body); i++ {
			_, _ = p.Write(body[i : i+1])
		}
		usage := p.GetUsage()
		if usage.OutputTokens != 4 || usage.InputTokens != 89 {
			t.Fatalf("usage = %+v", usage)
		}
	})

	t.Run("eos error trailer", func(t *testing.T) {
		p := newCodeiumStreamParser("application/connect+proto")
		_, _ = p.Write(envelope(t, connectFlagEndOfStream, []byte(`{"error":{"code":"resource_exhausted","message":"rate limited"}}`)))
		if got := p.EOSError(); got != "resource_exhausted: rate limited" {
			t.Fatalf("eos error = %q", got)
		}
	})

	t.Run("garbage tolerated, flags error recorded", func(t *testing.T) {
		p := newCodeiumStreamParser("application/connect+proto")
		in := []byte("total garbage, not connect at all")
		n, err := p.Write(in)
		if err != nil {
			t.Fatalf("Write must never fail forwarding: %v", err)
		}
		if n != len(in) {
			t.Fatalf("wrote %d", n)
		}
		// 't' = 0x74 has reserved flag bits set → decode error recorded.
		if p.DecodeError() == nil {
			t.Fatal("expected decode error")
		}
	})

	t.Run("unknown fields do not break parsing", func(t *testing.T) {
		frame := testCodeiumFrame(
			stringField(3, "x"),
			varintField(99, 12345),              // unknown varint
			stringField(100, "opaque"),          // unknown string
			bytesField(101, []byte{0xde, 0xad}), // unknown binary
			bytesField(7, testUsageStats(1, 2, 0, 3, "swe-2-high")),
		)
		p := newCodeiumStreamParser("application/connect+proto")
		_, _ = p.Write(envelope(t, 0, frame))
		if p.DecodeError() != nil {
			t.Fatalf("decode error: %v", p.DecodeError())
		}
		if p.GetUsage().OutputTokens != 2 {
			t.Fatalf("usage = %+v", p.GetUsage())
		}
	})

	t.Run("cache creation tokens", func(t *testing.T) {
		frame := testCodeiumFrame(bytesField(7, testUsageStats(2925, 5, 11219, 9762, "claude-sonnet-4-6")))
		p := newCodeiumStreamParser("application/connect+proto")
		_, _ = p.Write(envelope(t, connectFlagCompressed, testGzip(t, frame)))
		u := p.GetUsage()
		if u.CacheCreationInputTokens != 11219 || u.CacheReadInputTokens != 9762 {
			t.Fatalf("usage = %+v", u)
		}
	})

	t.Run("unary body", func(t *testing.T) {
		frame := testCodeiumFrame(bytesField(7, testUsageStats(10, 20, 0, 30, "swe-2-high")))
		p := newCodeiumStreamParser("application/proto")
		_, _ = p.Write(frame)
		p.finish()
		if p.GetUsage().OutputTokens != 20 {
			t.Fatalf("usage = %+v", p.GetUsage())
		}
	})
}

func TestProxyCodeiumResponseFinalizesStream(t *testing.T) {
	data := envelope(t, 0, bytesField(7, testUsageStats(10, 3, 0, 5, "swe-2-high")))
	for _, tc := range []struct {
		name       string
		body       []byte
		output     int
		decodeNote string
		rpcError   string
	}{
		{name: "valid EOS", body: concatBytes(data, envelope(t, connectFlagEndOfStream, []byte("{}"))), output: 3},
		{name: "RPC failure", body: concatBytes(data, envelope(t, connectFlagEndOfStream, []byte(`{"error":{"code":"canceled"}}`))), output: 3, rpcError: "canceled"},
		{name: "valid prefix before bad flags", body: concatBytes(data, []byte{0x40, 0, 0, 0, 0}), output: 3, decodeNote: "invalid envelope flags"},
		{name: "partial envelope", body: concatBytes(data, []byte{1, 0, 0}), output: 3, decodeNote: "truncated envelope"},
		{name: "malformed EOS", body: concatBytes(data, envelope(t, connectFlagEndOfStream, []byte("{"))), output: 3, decodeNote: "invalid end-of-stream JSON"},
		{name: "missing EOS in truncated fixture", body: readCodeiumFixture(t, "getchatmessage_truncated.resp.bin"), output: 1026, decodeNote: "missing end-of-stream envelope"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			manager := newForwardProxyTestRequestLogManager(t)
			s := &Server{requestLogManager: manager}
			req := httptest.NewRequest(http.MethodPost, "https://server.codeium.com"+codeiumChatRPCPath, nil)
			reqBody := testCodeiumRequest(t)
			start := time.Now()
			pending, info := createInterceptedPendingLog(req, start, "Devin", reqBody, "", "", "server.codeium.com")
			if err := manager.Add(pending); err != nil {
				t.Fatal(err)
			}

			resp := &http.Response{
				StatusCode: http.StatusOK, ProtoMajor: 1, ProtoMinor: 1,
				Header: http.Header{"Content-Type": {"application/connect+proto"}},
				Body:   io.NopCloser(bytes.NewReader(tc.body)), ContentLength: int64(len(tc.body)),
			}
			var client bytes.Buffer
			s.proxyCodeiumResponse(&client, resp, req, "server.codeium.com", xInitiatorCostWindowRef{}, start, reqBody, pending.ID, info)
			forwarded, err := http.ReadResponse(bufio.NewReader(&client), req)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = forwarded.Body.Close() })
			forwardedBody, err := io.ReadAll(forwarded.Body)
			if err != nil || !bytes.Equal(tc.body, forwardedBody) {
				t.Fatalf("forwarded body differs, read error: %v", err)
			}

			recent, err := manager.GetRecent(&requestlog.RequestLogFilter{Limit: 1})
			if err != nil {
				t.Fatal(err)
			}
			if len(recent.Requests) != 1 || recent.Requests[0].ID != pending.ID {
				t.Fatal("expected the completed request in the log")
			}
			got := recent.Requests[0]
			if got.OutputTokens != tc.output {
				t.Errorf("output tokens = %d, want %d", got.OutputTokens, tc.output)
			}
			if tc.decodeNote == "" && got.UpstreamError != "" ||
				tc.decodeNote != "" && !strings.Contains(got.UpstreamError, "codeium decode: response decode failed: connect: "+tc.decodeNote) {
				t.Errorf("upstream error = %q, want decode note %q", got.UpstreamError, tc.decodeNote)
			}
			wantStatus := requestlog.StatusCompleted
			if tc.rpcError != "" {
				wantStatus = requestlog.StatusError
			}
			if got.Status != wantStatus || got.Error != tc.rpcError {
				t.Errorf("status/error = %q/%q, want %q/%q", got.Status, got.Error, wantStatus, tc.rpcError)
			}
		})
	}
}

func TestProxyRequestCodeiumNonConnectWithoutLogging(t *testing.T) {
	conn, peer := net.Pipe()
	t.Cleanup(func() { _ = conn.Close() })
	t.Cleanup(func() { _ = peer.Close() })
	if err := conn.SetDeadline(time.Now().Add(5 * time.Second)); err != nil {
		t.Fatal(err)
	}
	const body = `{"error":"unavailable"}`
	go func() {
		req, err := http.ReadRequest(bufio.NewReader(peer))
		if err != nil {
			return
		}
		if _, err := io.Copy(io.Discard, req.Body); err != nil {
			return
		}
		_, _ = io.WriteString(peer, "HTTP/1.1 503 Service Unavailable\r\nContent-Type: application/json\r\nContent-Length: "+strconv.Itoa(len(body))+"\r\n\r\n"+body)
	}()
	req := httptest.NewRequest(http.MethodPost, "https://server.codeium.com"+codeiumChatRPCPath, bytes.NewReader(testCodeiumRequest(t)))
	var client bytes.Buffer
	s := &Server{enabled: true}
	if err := s.proxyRequest(&client, conn, bufio.NewReader(conn), req, "server.codeium.com", nil); err != nil {
		t.Fatal(err)
	}
	resp, err := http.ReadResponse(bufio.NewReader(&client), req)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = resp.Body.Close() })
	got, err := io.ReadAll(resp.Body)
	if err != nil || resp.StatusCode != http.StatusServiceUnavailable || string(got) != body {
		t.Fatalf("forwarded status/body = %d/%q, read error: %v", resp.StatusCode, got, err)
	}
}

func TestCodeiumToolCallDeltas(t *testing.T) {
	delta := func(id, args string) []byte {
		return envelope(t, 0, bytesField(6, concatBytes(stringField(1, id), stringField(3, args))))
	}
	aStart, aEnd := delta("a", `{"argument":`), delta("a", `"first"}`)
	b := delta("b", `{"argument":"second"}`)
	for _, tc := range []struct {
		name string
		body []byte
	}{
		{name: "sequential", body: concatBytes(aStart, aEnd, b)},
		{name: "interleaved", body: concatBytes(aStart, b, aEnd)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			type call struct {
				ID        string            `json:"call_id"`
				Arguments map[string]string `json:"arguments"`
			}
			var doc struct{ Output []call }
			if err := json.Unmarshal(codeiumResponseDebugJSON(tc.body, "application/connect+proto"), &doc); err != nil {
				t.Fatal(err)
			}
			want := []call{
				{ID: "a", Arguments: map[string]string{"argument": "first"}},
				{ID: "b", Arguments: map[string]string{"argument": "second"}},
			}
			if !reflect.DeepEqual(doc.Output, want) {
				t.Errorf("tool calls = %+v, want %+v", doc.Output, want)
			}
		})
	}
}

func TestCodeiumRequestDebugJSON(t *testing.T) {
	out := codeiumRequestDebugJSON(testCodeiumRequest(t), "")
	if out == nil {
		t.Fatal("nil debug output")
	}
	var doc map[string]any
	if err := json.Unmarshal(out, &doc); err != nil {
		t.Fatalf("output not JSON: %v", err)
	}
	if doc["model"] != "swe-2-high" {
		t.Errorf("model = %v", doc["model"])
	}
	if doc["system"] != "SYSTEM PROMPT" {
		t.Errorf("system = %v", doc["system"])
	}
	// History renders as Responses-style input items so ParsedBody.vue shows
	// tool calls and reasoning without any frontend change.
	input, ok := doc["input"].([]any)
	if !ok || len(input) == 0 {
		t.Fatalf("input = %v", doc["input"])
	}
	var types []string
	var sawUser, sawAssistant, sawReasoning, sawCall, sawCallOutput bool
	for _, raw := range input {
		m := raw.(map[string]any)
		typ := m["type"].(string)
		types = append(types, typ)
		switch typ {
		case "message":
			if m["role"] == "user" {
				sawUser = true
			}
			if m["role"] == "assistant" {
				sawAssistant = true
			}
		case "reasoning":
			sawReasoning = true
		case "function_call":
			sawCall = true
			if m["name"] != "exec" || m["call_id"] != "exec:0#abc" {
				t.Fatalf("function_call = %v", m)
			}
		case "function_call_output":
			sawCallOutput = true
			if m["call_id"] != "exec:0#abc" || m["output"] != "hi\n" {
				t.Fatalf("function_call_output = %v", m)
			}
		}
	}
	if !sawUser || !sawAssistant || !sawReasoning || !sawCall || !sawCallOutput {
		t.Fatalf("input item types = %v", types)
	}
	tools := doc["tools"].([]any)
	if len(tools) != 1 || tools[0].(map[string]any)["name"] != "exec" {
		t.Fatalf("tools = %v", tools)
	}
	if doc["account"] != "github|123:test-workspace" {
		t.Errorf("account = %v", doc["account"])
	}
	// Credentials inside Metadata must never reach the debug document.
	if strings.Contains(string(out), "SECRET") || strings.Contains(string(out), "USERJWT") {
		t.Fatal("credential material leaked into debug output")
	}
	// Unmapped fields render as field_N, e.g. request_type #7 and config #8.
	if _, ok := doc["field_7"]; !ok {
		t.Error("expected field_7 in output")
	}
}

func TestCodeiumResponseDebugJSON(t *testing.T) {
	toolDelta := concatBytes(
		stringField(1, "exec:0#abc"),
		stringField(2, "exec"),
		stringField(3, `{"command":"ls`),
	)
	toolDelta2 := concatBytes(
		stringField(1, "exec:0#abc"),
		stringField(3, `"}`),
	)
	var body []byte
	body = append(body, envelope(t, connectFlagCompressed, testGzip(t, testCodeiumFrame(
		stringField(1, "bot-1"),
		stringField(9, "let me check"),
	)))...)
	body = append(body, envelope(t, connectFlagCompressed, testGzip(t, testCodeiumFrame(
		stringField(3, "pong"),
		bytesField(6, toolDelta),
		bytesField(7, testUsageStats(89, 51, 0, 20224, "swe-2-high")),
	)))...)
	body = append(body, envelope(t, 0, testCodeiumFrame(
		bytesField(6, toolDelta2),
		varintField(5, 2),
	))...)
	body = append(body, envelope(t, connectFlagEndOfStream, []byte("{}"))...)

	out := codeiumResponseDebugJSON(body, "application/connect+proto")
	if out == nil {
		t.Fatal("nil debug output")
	}
	var doc map[string]any
	if err := json.Unmarshal(out, &doc); err != nil {
		t.Fatalf("output not JSON: %v", err)
	}
	if doc["model"] != "swe-2-high" {
		t.Errorf("model = %v", doc["model"])
	}
	usage := doc["usage"].(map[string]any)
	if usage["input_tokens"] != float64(89) || usage["output_tokens"] != float64(51) || usage["cache_read_input_tokens"] != float64(20224) {
		t.Fatalf("usage = %v", usage)
	}
	output := doc["output"].([]any)
	var sawReasoning, sawText, sawCall bool
	for _, item := range output {
		m := item.(map[string]any)
		switch m["type"] {
		case "reasoning":
			sawReasoning = true
		case "message":
			sawText = true
		case "function_call":
			sawCall = true
			args := m["arguments"].(map[string]any)
			if args["command"] != "ls" {
				t.Fatalf("arguments = %v", args)
			}
		}
	}
	if !sawReasoning || !sawText || !sawCall {
		t.Fatalf("output items = %v", output)
	}
	if doc["finish_reason"] != "stop" {
		t.Errorf("finish_reason = %v", doc["finish_reason"])
	}
	if doc["end_of_stream"].(map[string]any) == nil {
		t.Error("end_of_stream missing")
	}
	events := doc["events"].([]any)
	if len(events) != 3 {
		t.Fatalf("events = %d", len(events))
	}
}

func TestCodeiumResponseDebugJSONGarbage(t *testing.T) {
	// A corrupt body still renders a document describing what is known.
	out := codeiumResponseDebugJSON([]byte{0x40, 0x00, 0x00, 0x00, 0x01, 0xde, 0xad}, "application/connect+proto")
	if out == nil {
		t.Fatal("expected fallback document")
	}
	var doc map[string]any
	if err := json.Unmarshal(out, &doc); err != nil {
		t.Fatalf("not JSON: %v", err)
	}
	if doc["decode_error"] == nil {
		t.Fatal("expected decode_error")
	}
}

func TestCodeiumResponseDebugJSONLeavesJSON(t *testing.T) {
	// A JSON body (upstream error) stays untouched for the normal parser.
	if got := codeiumResponseDebugJSON([]byte(`{"error":"x"}`), "application/json"); got != nil {
		t.Fatalf("expected nil for JSON body, got %s", got)
	}
}

// A chat turn's model/stream/session/account all come from the single
// reqInfo decode inside createInterceptedPendingLog — the generic body
// extractors must not re-parse it (review round 2, item C).
func TestCreateInterceptedPendingLogCodeium(t *testing.T) {
	req := httptest.NewRequest(http.MethodPost,
		"https://server.codeium.com"+codeiumChatRPCPath, bytes.NewReader(testCodeiumRequest(t)))
	req.Header.Set("Content-Type", "application/connect+proto")

	pending, reqInfo := createInterceptedPendingLog(req, time.Now(), "server.codeium.com",
		testCodeiumRequest(t), "", "", "server.codeium.com")
	if reqInfo == nil || reqInfo.err != nil {
		t.Fatalf("reqInfo = %+v", reqInfo)
	}
	if pending.Model != "swe-2-high" || !pending.Stream {
		t.Fatalf("model=%q stream=%v", pending.Model, pending.Stream)
	}
	if pending.SubscriptionAccountKey != "devin:github|123" {
		t.Fatalf("subscriptionAccountKey = %q", pending.SubscriptionAccountKey)
	}
	if pending.ClientID != "github|123" {
		t.Fatalf("clientID = %q", pending.ClientID)
	}
	// The effort badge comes from the model-uid suffix; the stored model keeps
	// the full uid so pricing, filters and stats are unchanged.
	if pending.ReasoningEffort != "high" {
		t.Fatalf("reasoningEffort = %q, want high", pending.ReasoningEffort)
	}
}

func TestCodeiumModelEffort(t *testing.T) {
	tests := []struct {
		model string
		want  string
	}{
		{"swe-2-high", "high"},
		{"claude-fable-5-2-max", "max"},
		{"gpt-6-2-astra-low", "low"},
		{"gpt-6-luna-medium", "medium"},
		{"some-model-xhigh", "xhigh"},
		{"some-model-persistent", "persistent"},
		{"SWE-2-HIGH", "high"},
		{"session-titler", ""}, // a non-effort suffix is part of the name
		{"swe-2", ""},
		{"high", ""}, // no base model before the suffix
		{"-high", ""},
		{"", ""},
	}
	for _, tc := range tests {
		t.Run(tc.model, func(t *testing.T) {
			if got := codeiumModelEffort(tc.model); got != tc.want {
				t.Fatalf("codeiumModelEffort(%q) = %q, want %q", tc.model, got, tc.want)
			}
		})
	}
}

func TestSubscriptionAccountKeyCodeium(t *testing.T) {
	key := decodeCodeiumRequest(testCodeiumRequest(t), "").subscriptionKey()
	if key != "devin:github|123" {
		t.Fatalf("key = %q", key)
	}
}

func TestCodeiumParserNeverBlocks(t *testing.T) {
	// Whatever upstream sends, Write must consume everything so forwarding is
	// never back-pressured by the parser.
	p := newCodeiumStreamParser("application/connect+proto")
	inputs := [][]byte{
		{0xff, 0xff, 0xff},
		[]byte("random text"),
		bytes.Repeat([]byte{0x01}, 10000),
		{0x00, 0x00, 0x00, 0x00, 0x10},
	}
	for _, in := range inputs {
		if n, err := p.Write(in); err != nil || n != len(in) {
			t.Fatalf("Write(%d bytes) = %d, %v", len(in), n, err)
		}
	}
}

func TestCodeiumCreditsInDebug(t *testing.T) {
	frame := testCodeiumFrame(
		varintField(14, 42),
		varintField(18, 40),
		fixed64Field(22, 1.5),
	)
	body := envelope(t, 0, frame)
	out := codeiumResponseDebugJSON(body, "application/connect+proto")
	var doc map[string]any
	if err := json.Unmarshal(out, &doc); err != nil {
		t.Fatalf("not JSON: %v", err)
	}
	credits := doc["credits"].(map[string]any)
	if credits["credit_cost"] != float64(42) || credits["committed_credit_cost"] != float64(40) || credits["committed_acu_cost"] != 1.5 {
		t.Fatalf("credits = %v", credits)
	}
}

func TestCodeiumFirstTokenOnReasoning(t *testing.T) {
	p := newCodeiumStreamParser("application/connect+proto")
	before := time.Now()
	_, _ = p.Write(envelope(t, 0, testCodeiumFrame(stringField(9, "thinking"))))
	ft := p.GetFirstTokenTime()
	if ft == nil || ft.Before(before) {
		t.Fatalf("first token = %v", ft)
	}
}

func TestProxyRequestAbortedPendingLogScope(t *testing.T) {
	for _, provider := range []struct {
		name   string
		path   string
		status string
	}{
		{name: "Codeium", path: codeiumChatRPCPath, status: requestlog.StatusError},
		{name: "Claude", path: "/v1/messages", status: requestlog.StatusPending},
	} {
		for _, failure := range []struct {
			name string
			err  error
		}{
			{name: "request write", err: io.ErrClosedPipe},
			{name: "response read", err: io.ErrUnexpectedEOF},
		} {
			t.Run(provider.name+"/"+failure.name, func(t *testing.T) {
				manager := newForwardProxyTestRequestLogManager(t)
				s := &Server{enabled: true, requestLogManager: manager}
				upstream, peer := net.Pipe()
				t.Cleanup(func() { _ = upstream.Close() })
				t.Cleanup(func() { _ = peer.Close() })
				if err := upstream.SetDeadline(time.Now().Add(5 * time.Second)); err != nil {
					t.Fatal(err)
				}

				req := httptest.NewRequest(http.MethodPost, "https://example.test"+provider.path, nil)
				if failure.err == io.ErrClosedPipe {
					if err := peer.Close(); err != nil {
						t.Fatal(err)
					}
				} else {
					go func() {
						defer func() { _ = peer.Close() }()
						if _, err := http.ReadRequest(bufio.NewReader(peer)); err != nil {
							t.Error(err)
						}
					}()
				}

				err := s.proxyRequest(io.Discard, upstream, bufio.NewReader(upstream), req, "example.test", nil)
				if !errors.Is(err, failure.err) {
					t.Fatalf("proxyRequest error = %v, want %v", err, failure.err)
				}
				recent, err := manager.GetRecent(&requestlog.RequestLogFilter{Limit: 10})
				if err != nil {
					t.Fatal(err)
				}
				if len(recent.Requests) != 1 {
					t.Fatalf("got %d request logs, want one", len(recent.Requests))
				}
				if got := recent.Requests[0].Status; got != provider.status {
					t.Errorf("log status = %q, want %q", got, provider.status)
				}
			})
		}
	}
}

// A client that dies mid-request must not strand the pending request-log row:
// the liveness watch aborts the stuck upstream read and the row finalizes as
// an error instead of staying pending forever (review R3).
func TestProxyRequestClientDisconnectFinalizesPendingRow(t *testing.T) {
	reqLogManager := newForwardProxyTestRequestLogManager(t)
	s := &Server{
		allowPrivateDestinations: true,
		requestLogManager:        reqLogManager,
		enabled:                  true,
	}

	upstreamConn, upstreamPeer := net.Pipe()
	defer func() { _ = upstreamConn.Close() }()
	defer func() { _ = upstreamPeer.Close() }()

	// Upstream accepts the request then stalls: it never sends response
	// headers, exactly like the observed cancelled Devin turn.
	upstreamSawRequest := make(chan struct{})
	go func() {
		reader := bufio.NewReader(upstreamPeer)
		req, err := http.ReadRequest(reader)
		if err == nil {
			_, _ = io.Copy(io.Discard, req.Body)
			close(upstreamSawRequest)
		}
	}()

	clientConn, clientPeer := net.Pipe()
	defer func() { _ = clientPeer.Close() }()

	req := httptest.NewRequest(http.MethodPost,
		"https://server.codeium.com/exa.api_server_pb.ApiServerService/GetChatMessage",
		bytes.NewReader(concatBytes(envelope(t, 0, []byte{}))))
	req.Header.Set("Content-Type", "application/connect+proto")

	watch := newClientLivenessWatch(bufio.NewReader(clientConn), clientConn, upstreamConn)
	var clientSink bytes.Buffer
	done := make(chan error, 1)
	go func() {
		done <- s.proxyRequest(&clientSink, upstreamConn, bufio.NewReader(upstreamConn), req, "server.codeium.com", watch)
	}()

	select {
	case <-upstreamSawRequest:
	case <-time.After(5 * time.Second):
		t.Fatal("upstream never received the request")
	}
	_ = clientPeer.Close()

	select {
	case err := <-done:
		if err == nil {
			t.Fatal("proxyRequest should fail once the client is gone")
		}
	case <-time.After(10 * time.Second):
		t.Fatal("client disconnect did not unblock the upstream read")
	}
	if !watch.finish() {
		t.Fatal("watcher did not observe the client disconnect")
	}

	recent, err := reqLogManager.GetRecent(&requestlog.RequestLogFilter{Limit: 10})
	if err != nil {
		t.Fatalf("GetRecent failed: %v", err)
	}
	if len(recent.Requests) != 1 {
		t.Fatalf("expected exactly one request log, got %d", len(recent.Requests))
	}
	got := recent.Requests[0]
	if got.Status != requestlog.StatusError {
		t.Fatalf("expected error status, got %q", got.Status)
	}
	if !strings.Contains(got.Error, "client disconnected") {
		t.Fatalf("expected client-disconnect error, got %q", got.Error)
	}
}

// A request body arriving slower than the watcher poll interval must neither
// race the watcher's clientReader access nor be killed by its read deadline:
// the watcher stays inert until req.Write has consumed the body (review round
// 2, item A). Run under -race.
func TestProxyRequestSlowBodyWhileWatchArms(t *testing.T) {
	reqLogManager := newForwardProxyTestRequestLogManager(t)
	s := &Server{
		allowPrivateDestinations: true,
		requestLogManager:        reqLogManager,
		enabled:                  true,
	}

	upstreamConn, upstreamPeer := net.Pipe()
	defer func() { _ = upstreamConn.Close() }()
	defer func() { _ = upstreamPeer.Close() }()

	// Upstream reads the full (slow) request, then holds the response long
	// enough that the armed watcher completes at least one poll cycle before
	// answering with a normal Connect stream.
	upstreamBody := make(chan []byte, 1)
	go func() {
		reader := bufio.NewReader(upstreamPeer)
		req, err := http.ReadRequest(reader)
		if err != nil {
			close(upstreamBody)
			return
		}
		b, _ := io.ReadAll(req.Body)
		upstreamBody <- b
		time.Sleep(clientLivenessPoll + 500*time.Millisecond)
		respBody := envelope(t, 0, testCodeiumFrame(stringField(3, "slow-ok")))
		_, _ = io.WriteString(upstreamPeer,
			"HTTP/1.1 200 OK\r\nContent-Type: application/connect+proto\r\nContent-Length: "+
				strconv.Itoa(len(respBody))+"\r\n\r\n")
		_, _ = upstreamPeer.Write(respBody)
	}()

	clientConn, clientPeer := net.Pipe()
	defer func() { _ = clientPeer.Close() }()

	// The client sends its headers and half the body, stalls longer than the
	// watcher poll interval, then sends the rest.
	bodyText := "0123456789abcdef"
	go func() {
		_, _ = io.WriteString(clientPeer,
			"POST /exa.api_server_pb.ApiServerService/GetChatMessage HTTP/1.1\r\n"+
				"Host: server.codeium.com\r\n"+
				"Content-Type: application/connect+proto\r\n"+
				"Content-Length: "+strconv.Itoa(len(bodyText))+"\r\n\r\n"+bodyText[:8])
		time.Sleep(clientLivenessPoll + 500*time.Millisecond)
		_, _ = io.WriteString(clientPeer, bodyText[8:])
	}()

	clientReader := bufio.NewReader(clientConn)
	req, err := http.ReadRequest(clientReader)
	if err != nil {
		t.Fatalf("ReadRequest: %v", err)
	}

	watch := newClientLivenessWatch(clientReader, clientConn, upstreamConn)
	var clientSink bytes.Buffer
	done := make(chan error, 1)
	go func() {
		done <- s.proxyRequest(&clientSink, upstreamConn, bufio.NewReader(upstreamConn), req, "server.codeium.com", watch)
	}()

	select {
	case got := <-upstreamBody:
		if string(got) != bodyText {
			t.Fatalf("upstream body = %q, want %q", got, bodyText)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("upstream never saw the slow body")
	}

	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("proxyRequest failed on a live client: %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("proxyRequest did not finish")
	}
	if !strings.Contains(clientSink.String(), "slow-ok") {
		t.Fatalf("response not forwarded verbatim: %q", clientSink.String())
	}
	if watch.finish() {
		t.Fatal("watcher marked a live client dead")
	}
}
