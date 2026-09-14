package forwardproxy

import (
	"bufio"
	"io"
	"net"
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestIsUpgradeRequest(t *testing.T) {
	tests := []struct {
		name       string
		connection string
		upgrade    string
		want       bool
	}{
		{name: "websocket", connection: "Upgrade", upgrade: "websocket", want: true},
		{name: "lowercase token", connection: "upgrade", upgrade: "websocket", want: true},
		{name: "token in a list", connection: "keep-alive, Upgrade", upgrade: "websocket", want: true},
		{name: "token in a padded list", connection: "keep-alive ,  UPGRADE ", upgrade: "websocket", want: true},
		{name: "h2c", connection: "Upgrade, HTTP2-Settings", upgrade: "h2c", want: true},
		{name: "upgrade without connection token", connection: "keep-alive", upgrade: "websocket", want: false},
		{name: "connection token without upgrade header", connection: "Upgrade", upgrade: "", want: false},
		{name: "blank upgrade header", connection: "Upgrade", upgrade: "   ", want: false},
		{name: "ordinary request", connection: "", upgrade: "", want: false},
		// "upgrade-insecure-requests" must not be mistaken for the upgrade token.
		{name: "substring is not a token", connection: "upgrade-insecure-requests", upgrade: "websocket", want: false},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			req, err := http.NewRequest(http.MethodGet, "https://example.test/v1/responses", nil)
			if err != nil {
				t.Fatalf("new request: %v", err)
			}
			if tc.connection != "" {
				req.Header.Set("Connection", tc.connection)
			}
			if tc.upgrade != "" {
				req.Header.Set("Upgrade", tc.upgrade)
			}

			if got := isUpgradeRequest(req); got != tc.want {
				t.Errorf("isUpgradeRequest() = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestIsUpgradeRequestNil(t *testing.T) {
	if isUpgradeRequest(nil) {
		t.Error("isUpgradeRequest(nil) = true, want false")
	}
}

// A WebSocket on GET /v1/responses matches isAIEndpoint, so without the upgrade check the
// capture path would forward the 101 and then strand every frame: http.ReadResponse
// reports no body for a 1xx status, and the request loop would choke on the client's first
// binary frame. This drives the real relay over socket pairs and asserts frames survive in
// both directions.
func TestRelayUpgradedConnectionPipesFramesBothWays(t *testing.T) {
	if !isAIEndpoint("/v1/responses") {
		t.Fatal("precondition: /v1/responses must be an AI endpoint for this to be the risky path")
	}

	clientSide, proxyClientSide := net.Pipe()
	proxyUpstreamSide, upstreamSide := net.Pipe()
	defer clientSide.Close()
	defer proxyClientSide.Close()
	defer proxyUpstreamSide.Close()
	defer upstreamSide.Close()

	handshake := "GET /v1/responses HTTP/1.1\r\nHost: example.test\r\n" +
		"Connection: Upgrade\r\nUpgrade: websocket\r\n" +
		"Sec-WebSocket-Key: dGhlIHNhbXBsZSBub25jZQ==\r\nSec-WebSocket-Version: 13\r\n\r\n"

	clientReader := bufio.NewReader(proxyClientSide)
	upstreamReader := bufio.NewReader(proxyUpstreamSide)

	// Feed the handshake in the way the request loop would have read it.
	go func() {
		_, _ = clientSide.Write([]byte(handshake))
	}()

	req, err := http.ReadRequest(clientReader)
	if err != nil {
		t.Fatalf("read handshake: %v", err)
	}
	if !isUpgradeRequest(req) {
		t.Fatal("handshake was not detected as an upgrade")
	}
	req.URL.Scheme = "https"
	req.URL.Host = "example.test:443"
	req.RequestURI = ""

	// A nil discoveryStore makes recordDiscovery a no-op, which keeps this test on the
	// relay itself.
	server := &Server{}

	relayDone := make(chan struct{})
	go func() {
		defer close(relayDone)
		server.relayUpgradedConnection(proxyClientSide, proxyUpstreamSide, clientReader, upstreamReader, req, "example.test")
	}()

	// The upstream must receive the handshake verbatim, Upgrade header intact.
	upstreamGot := make(chan string, 1)
	upstreamErr := make(chan error, 1)
	go func() {
		forwarded, err := http.ReadRequest(bufio.NewReader(upstreamSide))
		if err != nil {
			upstreamErr <- err
			return
		}
		if forwarded.Header.Get("Upgrade") != "websocket" {
			upstreamErr <- errUnexpected("upgrade header lost: " + forwarded.Header.Get("Upgrade"))
			return
		}
		if forwarded.Header.Get("Sec-WebSocket-Key") != "dGhlIHNhbXBsZSBub25jZQ==" {
			upstreamErr <- errUnexpected("websocket key lost")
			return
		}
		upstreamGot <- forwarded.URL.Path
	}()

	select {
	case err := <-upstreamErr:
		t.Fatalf("upstream did not receive a clean handshake: %v", err)
	case path := <-upstreamGot:
		if path != "/v1/responses" {
			t.Fatalf("upstream path = %q, want /v1/responses", path)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("handshake never reached the upstream")
	}

	// Upstream -> client: the 101 plus a frame the old capture path would have stranded.
	upstreamToClient := "HTTP/1.1 101 Switching Protocols\r\nUpgrade: websocket\r\nConnection: Upgrade\r\n\r\n\x81\x05hello"
	go func() {
		_, _ = upstreamSide.Write([]byte(upstreamToClient))
	}()

	relayed := readAtLeast(t, clientSide, len(upstreamToClient))
	if !strings.Contains(relayed, "101 Switching Protocols") {
		t.Errorf("client never saw the 101, got %q", relayed)
	}
	if !strings.HasSuffix(relayed, "\x81\x05hello") {
		t.Errorf("client never saw the post-handshake frame, got %q", relayed)
	}

	// Client -> upstream: frames after the handshake must keep flowing.
	go func() {
		_, _ = clientSide.Write([]byte("\x81\x03bye"))
	}()

	if got := readAtLeast(t, upstreamSide, 5); !strings.Contains(got, "bye") {
		t.Errorf("upstream never saw the client frame, got %q", got)
	}

	// Closing one side must let the relay return rather than leaking its goroutine.
	clientSide.Close()
	proxyClientSide.Close()
	select {
	case <-relayDone:
	case <-time.After(5 * time.Second):
		t.Fatal("relay did not return after the client hung up")
	}
}

type errUnexpected string

func (e errUnexpected) Error() string { return string(e) }

func readAtLeast(t *testing.T, conn net.Conn, want int) string {
	t.Helper()
	if err := conn.SetReadDeadline(time.Now().Add(5 * time.Second)); err != nil {
		t.Fatalf("set read deadline: %v", err)
	}
	var sb strings.Builder
	buf := make([]byte, 256)
	for sb.Len() < want {
		n, err := conn.Read(buf)
		if n > 0 {
			sb.Write(buf[:n])
		}
		if err != nil {
			if err == io.EOF {
				break
			}
			t.Fatalf("read after %q: %v", sb.String(), err)
		}
	}
	return sb.String()
}
