package forwardproxy

import (
	"bufio"
	"bytes"
	"fmt"
	"net/http"
	"strings"
)

// maxWebSocketHandshakeBytes caps the upgrade response head we buffer before giving up.
// Real handshakes are a few hundred bytes; anything near this is a malformed stream.
const maxWebSocketHandshakeBytes = 64 * 1024

// isCapturableWebSocketUpgrade reports whether an upgrade request is a WebSocket carrying an
// AI protocol the capture path knows how to parse. Non-WebSocket upgrades and WebSockets on
// unrelated paths stay on the untouched blind relay.
func isCapturableWebSocketUpgrade(req *http.Request) bool {
	if req == nil || req.URL == nil {
		return false
	}
	if !strings.EqualFold(strings.TrimSpace(req.Header.Get("Upgrade")), "websocket") {
		return false
	}
	return isAIEndpoint(req.URL.Path)
}

// declinePermessageDeflate drops the client's compression offer so the upstream cannot
// negotiate permessage-deflate.
//
// We relay frames verbatim, so a compressed stream would need a stateful DEFLATE decoder
// carrying an LZ77 window across messages (context takeover) just to read payloads, and a
// single desync would be unrecoverable. Declining the extension is explicitly allowed —
// RFC 7692 makes it optional and servers routinely refuse it — and keeps frames plaintext for
// the capture tee at the cost of more bytes on the wire.
//
// This is the one header the capture path rewrites that is not addressed to the proxy hop, so
// it gets re-examined periodically. Do not remove it: Codex offers permessage-deflate on every
// Responses WebSocket and the upstream accepts, so dropping this call disables capture on
// essentially every real connection (webSocketCaptureBlocker would refuse them all). Verified
// against openai/codex — codex-rs/codex-api/src/endpoint/responses_websocket.rs sets
// `extensions.permessage_deflate = Some(DeflateConfig::default())` in websocket_config(), with
// Cargo.toml building tungstenite with features = ["deflate"] and a unit test
// (websocket_config_enables_permessage_deflate) pinning the behaviour.
func declinePermessageDeflate(h http.Header) {
	h.Del("Sec-WebSocket-Extensions")
}

// readHandshakeResponse reads the upgrade response head off r, stopping at the blank line
// that terminates the headers so no frame bytes are consumed.
//
// The raw bytes are returned exactly as received, for verbatim forwarding, alongside the
// parsed form. Raw bytes are returned on error too: whatever arrived still belongs to the
// client, and transparency outranks our ability to parse it.
func readHandshakeResponse(r *bufio.Reader, req *http.Request) ([]byte, *http.Response, error) {
	var raw bytes.Buffer
	for {
		line, err := r.ReadString('\n')
		raw.WriteString(line)
		if err != nil {
			return raw.Bytes(), nil, fmt.Errorf("read websocket handshake response: %w", err)
		}
		if raw.Len() > maxWebSocketHandshakeBytes {
			return raw.Bytes(), nil, fmt.Errorf("websocket handshake response exceeds %d bytes", maxWebSocketHandshakeBytes)
		}
		if line == "\r\n" || line == "\n" {
			break
		}
	}

	resp, err := http.ReadResponse(bufio.NewReader(bytes.NewReader(raw.Bytes())), req)
	if err != nil {
		return raw.Bytes(), nil, fmt.Errorf("parse websocket handshake response: %w", err)
	}
	return raw.Bytes(), resp, nil
}

// webSocketCaptureBlocker returns a human-readable reason the negotiated connection cannot be
// captured, or "" when frame parsing is safe to attempt.
func webSocketCaptureBlocker(resp *http.Response) string {
	if resp == nil {
		return "missing handshake response"
	}
	if resp.StatusCode != http.StatusSwitchingProtocols {
		return fmt.Sprintf("upstream declined the upgrade with status %d", resp.StatusCode)
	}
	// We asked for no extensions. If one came back anyway the frames may be compressed or
	// otherwise transformed, and parsing them as plain RFC 6455 would misread the stream.
	if ext := strings.TrimSpace(resp.Header.Get("Sec-WebSocket-Extensions")); ext != "" {
		return fmt.Sprintf("upstream negotiated extension %q despite none being offered", ext)
	}
	return ""
}
