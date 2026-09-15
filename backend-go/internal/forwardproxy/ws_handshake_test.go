package forwardproxy

import (
	"bufio"
	"io"
	"net/http"
	"strings"
	"testing"
)

func TestIsCapturableWebSocketUpgrade(t *testing.T) {
	tests := []struct {
		name    string
		path    string
		upgrade string
		want    bool
	}{
		{name: "codex chatgpt websocket", path: "/backend-api/codex/responses", upgrade: "websocket", want: true},
		{name: "openai responses websocket", path: "/v1/responses", upgrade: "websocket", want: true},
		{name: "case insensitive upgrade token", path: "/v1/responses", upgrade: "WebSocket", want: true},
		{name: "websocket on an unrelated path", path: "/graphql", upgrade: "websocket", want: false},
		{name: "non-websocket upgrade", path: "/v1/responses", upgrade: "h2c", want: false},
		{name: "no upgrade header", path: "/v1/responses", upgrade: "", want: false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req, err := http.NewRequest(http.MethodGet, "https://chatgpt.com"+tt.path, nil)
			if err != nil {
				t.Fatalf("new request: %v", err)
			}
			if tt.upgrade != "" {
				req.Header.Set("Upgrade", tt.upgrade)
			}
			if got := isCapturableWebSocketUpgrade(req); got != tt.want {
				t.Errorf("isCapturableWebSocketUpgrade() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestIsCapturableWebSocketUpgradeNil(t *testing.T) {
	if isCapturableWebSocketUpgrade(nil) {
		t.Error("isCapturableWebSocketUpgrade(nil) = true, want false")
	}
}

// Codex offers "permessage-deflate; client_max_window_bits". Left in place the upstream
// accepts it and every frame arrives DEFLATE-compressed against a window carried across
// messages, which the verbatim relay cannot decode.
func TestDeclinePermessageDeflate(t *testing.T) {
	h := http.Header{}
	h.Set("Sec-WebSocket-Extensions", "permessage-deflate; client_max_window_bits")
	h.Set("Sec-WebSocket-Key", "Fk7orJ78Beeiy4Pjuw1X5Q==")

	declinePermessageDeflate(h)

	if got := h.Get("Sec-WebSocket-Extensions"); got != "" {
		t.Errorf("Sec-WebSocket-Extensions = %q, want it removed", got)
	}
	if h.Get("Sec-WebSocket-Key") != "Fk7orJ78Beeiy4Pjuw1X5Q==" {
		t.Error("declinePermessageDeflate disturbed an unrelated handshake header")
	}
}

// The relay must hand the response head to the client byte-for-byte and leave the frames
// that follow untouched in the reader. Consuming one byte too many would corrupt the stream.
func TestReadHandshakeResponseStopsAtHeaderEnd(t *testing.T) {
	head := "HTTP/1.1 101 Switching Protocols\r\nUpgrade: websocket\r\nConnection: Upgrade\r\n" +
		"Sec-WebSocket-Accept: s3pPLMBiTxaQ9kYGzzhZRbK+xOo=\r\n\r\n"
	frames := "\x81\x05hello\x81\x03bye"

	reader := bufio.NewReader(strings.NewReader(head + frames))
	req, err := http.NewRequest(http.MethodGet, "https://chatgpt.com/backend-api/codex/responses", nil)
	if err != nil {
		t.Fatalf("new request: %v", err)
	}

	raw, resp, err := readHandshakeResponse(reader, req)
	if err != nil {
		t.Fatalf("readHandshakeResponse: %v", err)
	}
	if string(raw) != head {
		t.Errorf("raw = %q, want the head verbatim %q", raw, head)
	}
	if resp.StatusCode != http.StatusSwitchingProtocols {
		t.Errorf("StatusCode = %d, want 101", resp.StatusCode)
	}

	rest, err := io.ReadAll(reader)
	if err != nil {
		t.Fatalf("read remaining frames: %v", err)
	}
	if string(rest) != frames {
		t.Errorf("frames left in reader = %q, want %q", rest, frames)
	}
}

// Whatever arrived still belongs to the client even when we cannot parse it.
func TestReadHandshakeResponseReturnsRawOnError(t *testing.T) {
	truncated := "HTTP/1.1 101 Switching Protocols\r\nUpgrade: websocket\r\n"
	reader := bufio.NewReader(strings.NewReader(truncated))
	req, err := http.NewRequest(http.MethodGet, "https://chatgpt.com/backend-api/codex/responses", nil)
	if err != nil {
		t.Fatalf("new request: %v", err)
	}

	raw, resp, err := readHandshakeResponse(reader, req)
	if err == nil {
		t.Fatal("readHandshakeResponse() error = nil, want an error on a truncated head")
	}
	if resp != nil {
		t.Error("resp should be nil when the head could not be parsed")
	}
	if string(raw) != truncated {
		t.Errorf("raw = %q, want the bytes read so far %q", raw, truncated)
	}
}

func TestWebSocketCaptureBlocker(t *testing.T) {
	tests := []struct {
		name       string
		resp       *http.Response
		wantBlock  bool
		wantSubstr string
	}{
		{
			name:      "clean 101",
			resp:      &http.Response{StatusCode: http.StatusSwitchingProtocols, Header: http.Header{}},
			wantBlock: false,
		},
		{
			name:       "upgrade refused",
			resp:       &http.Response{StatusCode: http.StatusUnauthorized, Header: http.Header{}},
			wantBlock:  true,
			wantSubstr: "401",
		},
		{
			name: "extension negotiated anyway",
			resp: &http.Response{
				StatusCode: http.StatusSwitchingProtocols,
				Header:     http.Header{"Sec-Websocket-Extensions": []string{"permessage-deflate"}},
			},
			wantBlock:  true,
			wantSubstr: "permessage-deflate",
		},
		{
			name:      "missing response",
			resp:      nil,
			wantBlock: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := webSocketCaptureBlocker(tt.resp)
			if tt.wantBlock && got == "" {
				t.Fatal("webSocketCaptureBlocker() = \"\", want a blocking reason")
			}
			if !tt.wantBlock && got != "" {
				t.Fatalf("webSocketCaptureBlocker() = %q, want \"\"", got)
			}
			if tt.wantSubstr != "" && !strings.Contains(got, tt.wantSubstr) {
				t.Errorf("reason = %q, want it to mention %q", got, tt.wantSubstr)
			}
		})
	}
}
