package handlers

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/JillVernus/cc-bridge/internal/config"
	"github.com/gorilla/websocket"
	"github.com/tidwall/gjson"
)

var relayTestUpgrader = websocket.Upgrader{
	CheckOrigin: func(r *http.Request) bool { return true },
}

func dialTestWebSocket(t *testing.T, server *httptest.Server) *websocket.Conn {
	t.Helper()
	url := "ws" + strings.TrimPrefix(server.URL, "http")
	conn, _, err := websocket.DefaultDialer.Dial(url, nil)
	if err != nil {
		t.Fatalf("dial %s: %v", url, err)
	}
	return conn
}

// TestProxyResponsesWebSocketFramesSerializesClientWrites drives the relay with an
// upstream that streams continuously while the client sends frames the route guard
// rejects. Both directions therefore write to the client connection at the same time.
// Gorilla permits only one concurrent writer, so without a shared lock this panics or
// corrupts the stream; run with -race to also catch the data race.
func TestProxyResponsesWebSocketFramesSerializesClientWrites(t *testing.T) {
	const upstreamFrames = 300
	const rejectedFrames = 300

	// Upstream: floods the relay with response.output_text.delta frames.
	upstreamServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := relayTestUpgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer conn.Close()
		go func() {
			for {
				if _, _, err := conn.ReadMessage(); err != nil {
					return
				}
			}
		}()
		for i := 0; i < upstreamFrames; i++ {
			if err := conn.WriteMessage(websocket.TextMessage, []byte(`{"type":"response.output_text.delta","delta":"x"}`)); err != nil {
				return
			}
		}
		time.Sleep(200 * time.Millisecond)
	}))
	defer upstreamServer.Close()

	// The guard is bound to "resp-a"; the model below routes only to "resp-b", so every
	// client frame is rejected and answered on the client connection.
	guard := &responsesWebSocketRouteGuard{
		composite: &config.UpstreamConfig{
			Name:        "Router",
			ServiceType: "composite",
			CompositeMappings: []config.CompositeMapping{{
				MatchType:       config.CompositeMatchTypeExact,
				Pattern:         "gpt-5.1-elsewhere",
				TargetPool:      config.CompositeTargetPoolResponses,
				TargetChannelID: "resp-b",
			}},
		},
		targetChannelID: "resp-a",
	}

	relayDone := make(chan struct{})
	relayServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		clientConn, err := relayTestUpgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer clientConn.Close()
		upstreamConn := dialTestWebSocket(t, upstreamServer)
		defer upstreamConn.Close()
		_ = proxyResponsesWebSocketFrames(clientConn, upstreamConn, nil, guard, nil)
		close(relayDone)
	}))
	defer relayServer.Close()

	clientConn := dialTestWebSocket(t, relayServer)
	defer clientConn.Close()

	var wg sync.WaitGroup
	rejections := 0
	deltas := 0

	wg.Add(1)
	go func() {
		defer wg.Done()
		_ = clientConn.SetReadDeadline(time.Now().Add(20 * time.Second))
		for {
			_, payload, err := clientConn.ReadMessage()
			if err != nil {
				return
			}
			switch gjson.GetBytes(payload, "type").String() {
			case "error":
				if gjson.GetBytes(payload, "error.code").String() == "composite_reconnect_required" {
					rejections++
				}
			case "response.output_text.delta":
				deltas++
			}
			if rejections >= rejectedFrames && deltas >= upstreamFrames {
				return
			}
		}
	}()

	for i := 0; i < rejectedFrames; i++ {
		if err := clientConn.WriteMessage(websocket.TextMessage, []byte(`{"type":"response.create","model":"gpt-5.1-elsewhere"}`)); err != nil {
			t.Fatalf("client write %d: %v", i, err)
		}
	}

	wg.Wait()

	if rejections != rejectedFrames {
		t.Fatalf("guard rejections = %d, want %d", rejections, rejectedFrames)
	}
	if deltas != upstreamFrames {
		t.Fatalf("relayed upstream frames = %d, want %d", deltas, upstreamFrames)
	}

	_ = clientConn.Close()
	select {
	case <-relayDone:
	case <-time.After(5 * time.Second):
		t.Fatal("relay did not shut down after the client disconnected")
	}
}

// A rejected frame must not reach the upstream: the connection owns its target and must
// not carry a request that belongs to another channel.
func TestProxyResponsesWebSocketFramesDoesNotForwardRejectedFrames(t *testing.T) {
	forwarded := make(chan string, 8)

	upstreamServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := relayTestUpgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer conn.Close()
		for {
			_, payload, err := conn.ReadMessage()
			if err != nil {
				return
			}
			forwarded <- gjson.GetBytes(payload, "model").String()
		}
	}))
	defer upstreamServer.Close()

	guard := &responsesWebSocketRouteGuard{
		composite: &config.UpstreamConfig{
			Name:        "Router",
			ServiceType: "composite",
			CompositeMappings: []config.CompositeMapping{
				{
					MatchType:       config.CompositeMatchTypeExact,
					Pattern:         "gpt-5.1-here",
					TargetPool:      config.CompositeTargetPoolResponses,
					TargetChannelID: "resp-a",
				},
				{
					MatchType:       config.CompositeMatchTypeExact,
					Pattern:         "gpt-5.1-elsewhere",
					TargetPool:      config.CompositeTargetPoolResponses,
					TargetChannelID: "resp-b",
				},
			},
		},
		targetChannelID: "resp-a",
	}

	relayServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		clientConn, err := relayTestUpgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer clientConn.Close()
		upstreamConn := dialTestWebSocket(t, upstreamServer)
		defer upstreamConn.Close()
		_ = proxyResponsesWebSocketFrames(clientConn, upstreamConn, nil, guard, nil)
	}))
	defer relayServer.Close()

	clientConn := dialTestWebSocket(t, relayServer)
	defer clientConn.Close()

	if err := clientConn.WriteMessage(websocket.TextMessage, []byte(`{"type":"response.create","model":"gpt-5.1-elsewhere"}`)); err != nil {
		t.Fatalf("client write: %v", err)
	}
	if err := clientConn.WriteMessage(websocket.TextMessage, []byte(`{"type":"response.create","model":"gpt-5.1-here"}`)); err != nil {
		t.Fatalf("client write: %v", err)
	}

	select {
	case model := <-forwarded:
		if model != "gpt-5.1-here" {
			t.Fatalf("upstream received model %q; the rejected frame must not be forwarded", model)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for the allowed frame to reach the upstream")
	}

	select {
	case model := <-forwarded:
		t.Fatalf("upstream received an extra frame for model %q", model)
	case <-time.After(300 * time.Millisecond):
	}
}
