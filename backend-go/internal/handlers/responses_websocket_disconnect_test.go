package handlers

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/JillVernus/cc-bridge/internal/config"
	"github.com/JillVernus/cc-bridge/internal/requestlog"
	"github.com/gorilla/websocket"
)

func TestResponsesWebSocketDisconnectDirection(t *testing.T) {
	for _, side := range []string{"client", "upstream"} {
		for _, graceful := range []bool{false, true} {
			name := side + "/abrupt"
			if graceful {
				name = side + "/graceful"
			}
			t.Run(name, func(t *testing.T) {
				upstreamReady := make(chan *websocket.Conn, 1)
				release := make(chan struct{})
				upstreamServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					conn, err := relayTestUpgrader.Upgrade(w, r, nil)
					if err != nil {
						return
					}
					defer conn.Close()
					upstreamReady <- conn
					<-release
				}))
				defer upstreamServer.Close()
				defer close(release)
				result := make(chan error, 1)
				relayReady := make(chan struct{})
				relayServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					client, err := relayTestUpgrader.Upgrade(w, r, nil)
					if err != nil {
						return
					}
					defer client.Close()
					upstream, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(upstreamServer.URL, "http"), nil)
					if err != nil {
						result <- err
						return
					}
					defer upstream.Close()
					close(relayReady)
					result <- proxyResponsesWebSocketFrames(client, upstream, nil, nil, nil)
				}))
				defer relayServer.Close()
				client := dialTestWebSocket(t, relayServer)
				defer client.Close()
				upstream := <-upstreamReady
				<-relayReady
				closing := client
				if side == "upstream" {
					closing = upstream
				}
				if graceful {
					if err := closing.WriteControl(websocket.CloseMessage, websocket.FormatCloseMessage(websocket.CloseNormalClosure, "done"), time.Now().Add(time.Second)); err != nil {
						t.Fatal(err)
					}
				} else if err := closing.Close(); err != nil {
					t.Fatal(err)
				}
				var err error
				select {
				case err = <-result:
				case <-time.After(3 * time.Second):
					t.Fatal("relay did not stop")
				}
				// A close handshake ends the session from either side and must not be
				// reported as a relay failure; only an abrupt loss is classified.
				var relayErr *responsesWebSocketRelayError
				if graceful {
					if err != nil {
						t.Fatalf("graceful %s close reported as failure: %v", side, err)
					}
				} else if !errors.As(err, &relayErr) || relayErr.side != side || relayErr.operation != "read" {
					t.Fatalf("unexpected direction: %v", err)
				}
				manager := newTestRequestLogManager(t)
				tracker := &responsesWebSocketLogTracker{manager: manager, upstream: &config.UpstreamConfig{Name: "target", ServiceType: "responses"}, header: http.Header{}}
				tracker.observeClientMessage([]byte(`{"type":"response.create","model":"test","input":[]}`), "test", false)
				tracker.finish(err)
				logs, readErr := manager.GetRecent(&requestlog.RequestLogFilter{Limit: 1})
				if readErr != nil {
					t.Fatal(readErr)
				}
				if len(logs.Requests) != 1 {
					t.Fatal("missing log")
				}
				log := logs.Requests[0]
				if graceful {
					// The peer said goodbye before the response finished: the request is
					// unfinished, but no channel is at fault.
					if log.HTTPStatus != 499 || log.UpstreamError != "" {
						t.Fatalf("graceful close blamed on a channel: status=%d upstream=%s", log.HTTPStatus, log.UpstreamError)
					}
					return
				}
				want := 502
				if side == "client" {
					want = 499
				}
				if log.HTTPStatus != want || !strings.Contains(log.Error, "websocket "+side+" read") {
					t.Fatalf("unexpected log: status=%d error=%s", log.HTTPStatus, log.Error)
				}
				if side == "client" && log.UpstreamError != "" {
					t.Fatalf("client disconnect marked as upstream: %s", log.UpstreamError)
				}
			})
		}
	}
}
