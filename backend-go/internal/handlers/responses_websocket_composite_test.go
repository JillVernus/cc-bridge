package handlers

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/JillVernus/cc-bridge/internal/apikey"
	"github.com/JillVernus/cc-bridge/internal/config"
	"github.com/JillVernus/cc-bridge/internal/metrics"
	"github.com/JillVernus/cc-bridge/internal/middleware"
	"github.com/JillVernus/cc-bridge/internal/requestlog"
	"github.com/JillVernus/cc-bridge/internal/scheduler"
	"github.com/JillVernus/cc-bridge/internal/session"
	"github.com/gin-gonic/gin"
	"github.com/gorilla/websocket"
	"github.com/tidwall/gjson"
)

// compositeWSUpstream is a fake Codex WebSocket upstream that reports the frames it
// received and answers each request with a completion.
type compositeWSUpstream struct {
	server   *httptest.Server
	received chan string
}

func newCompositeWSUpstream(t *testing.T) *compositeWSUpstream {
	t.Helper()
	up := &compositeWSUpstream{received: make(chan string, 8)}
	upgrader := websocket.Upgrader{CheckOrigin: func(*http.Request) bool { return true }}
	up.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer conn.Close()
		for {
			_, payload, err := conn.ReadMessage()
			if err != nil {
				return
			}
			up.received <- string(payload)
			completed := `{"type":"response.completed","response":{"id":"resp_x","model":"m","output":[],"usage":{"input_tokens":1,"output_tokens":1,"total_tokens":2}}}`
			if err := conn.WriteMessage(websocket.TextMessage, []byte(completed)); err != nil {
				return
			}
		}
	}))
	t.Cleanup(up.server.Close)
	return up
}

// compositeWSTestBridge wires the real WebSocket handler in front of a composite channel
// whose rules route "gpt-5.1-a" to channel A and "gpt-5.1-b" to channel B.
// keyRef, when non-nil, is read on every request so a test can install permissions after
// the channel IDs are known.
func compositeWSTestBridge(t *testing.T, urlA, urlB string, keyRef **apikey.ValidatedKey) (*httptest.Server, *config.ConfigManager) {
	t.Helper()
	return compositeWSTestBridgeWithLog(t, urlA, urlB, keyRef, newTestRequestLogManager(t))
}

func compositeWSTestBridgeWithLog(t *testing.T, urlA, urlB string, keyRef **apikey.ValidatedKey, logs *requestlog.Manager) (*httptest.Server, *config.ConfigManager) {
	t.Helper()

	cfgManager := newResponsesWebSocketTestConfigManager(t)
	for _, ch := range []struct{ name, url string }{{"Codex A", urlA}, {"Codex B", urlB}} {
		if err := cfgManager.AddResponsesUpstream(config.UpstreamConfig{
			Name:                      ch.name,
			BaseURL:                   ch.url,
			ServiceType:               "responses",
			Status:                    "active",
			APIKeys:                   []string{"sk-" + ch.name},
			ResponsesWebSocketEnabled: true,
		}); err != nil {
			t.Fatalf("AddResponsesUpstream(%s) failed: %v", ch.name, err)
		}
	}

	cfg := cfgManager.GetConfig()
	idA := cfg.ResponsesUpstream[0].ID
	idB := cfg.ResponsesUpstream[1].ID
	if err := cfgManager.AddResponsesUpstream(config.UpstreamConfig{
		Name:                      "Codex Router",
		ServiceType:               "composite",
		Status:                    "active",
		ResponsesWebSocketEnabled: true,
		CompositeMappings: []config.CompositeMapping{
			{
				MatchType:       config.CompositeMatchTypeExact,
				Pattern:         "gpt-5.1-a",
				TargetModel:     "gpt-5.1-codex",
				TargetPool:      config.CompositeTargetPoolResponses,
				TargetChannelID: idA,
			},
			{
				MatchType:       config.CompositeMatchTypeExact,
				Pattern:         "gpt-5.1-b",
				TargetPool:      config.CompositeTargetPoolResponses,
				TargetChannelID: idB,
			},
		},
	}); err != nil {
		t.Fatalf("AddResponsesUpstream(composite) failed: %v", err)
	}

	// Only the composite is selectable, so the session must be routed through it.
	disabled := "disabled"
	for _, i := range []int{0, 1} {
		if _, err := cfgManager.UpdateResponsesUpstream(i, config.UpstreamUpdate{Status: &disabled}); err != nil {
			t.Fatalf("disable channel %d: %v", i, err)
		}
	}

	sch := scheduler.NewChannelScheduler(
		cfgManager,
		metrics.NewMetricsManager(),
		metrics.NewMetricsManager(),
		session.NewTraceAffinityManager(),
	)

	handler := ResponsesWebSocketHandler(nil, cfgManager, sch, logs, nil, nil, nil, nil, nil)
	router := gin.New()
	router.GET("/v1/responses", func(c *gin.Context) {
		if keyRef != nil && *keyRef != nil {
			c.Set(middleware.ContextKeyValidatedKey, *keyRef)
		}
		handler(c)
	})
	server := httptest.NewServer(router)
	t.Cleanup(server.Close)
	return server, cfgManager
}

func dialCompositeWSBridge(t *testing.T, bridge *httptest.Server) *websocket.Conn {
	t.Helper()
	parsed, err := url.Parse("ws" + strings.TrimPrefix(bridge.URL, "http"))
	if err != nil {
		t.Fatalf("parse bridge url: %v", err)
	}
	parsed.Path = "/v1/responses"
	conn, resp, err := websocket.DefaultDialer.Dial(parsed.String(), nil)
	if err != nil {
		if resp != nil {
			t.Fatalf("dial failed status=%d err=%v", resp.StatusCode, err)
		}
		t.Fatalf("dial failed: %v", err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	return conn
}

func expectUpstreamFrame(t *testing.T, up *compositeWSUpstream) string {
	t.Helper()
	select {
	case frame := <-up.received:
		return frame
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for the upstream to receive a frame")
		return ""
	}
}

// End-to-end: a composite WebSocket session routes from the first model-bearing request,
// applies the rule's target model, then stays pinned to that upstream. A later request
// that belongs to another channel is answered with a reconnect error and never forwarded.
func TestCompositeResponsesWebSocketRoutesAndPinsSession(t *testing.T) {
	gin.SetMode(gin.TestMode)

	upA := newCompositeWSUpstream(t)
	upB := newCompositeWSUpstream(t)
	bridge, _ := compositeWSTestBridge(t, upA.server.URL, upB.server.URL, nil)
	conn := dialCompositeWSBridge(t, bridge)

	if err := conn.WriteMessage(websocket.TextMessage, []byte(`{"type":"response.create","model":"gpt-5.1-a","input":[]}`)); err != nil {
		t.Fatalf("client write: %v", err)
	}

	frame := expectUpstreamFrame(t, upA)
	if got := gjson.Get(frame, "model").String(); got != "gpt-5.1-codex" {
		t.Fatalf("upstream received model %q, want the rule's target model gpt-5.1-codex", got)
	}
	if _, _, err := conn.ReadMessage(); err != nil {
		t.Fatalf("client read completion: %v", err)
	}

	// A request that routes to Codex B must not be moved onto this connection.
	if err := conn.WriteMessage(websocket.TextMessage, []byte(`{"type":"response.create","model":"gpt-5.1-b","input":[]}`)); err != nil {
		t.Fatalf("client write: %v", err)
	}
	_, payload, err := conn.ReadMessage()
	if err != nil {
		t.Fatalf("client read guard response: %v", err)
	}
	if got := gjson.GetBytes(payload, "error.code").String(); got != "composite_reconnect_required" {
		t.Fatalf("error.code = %q, want composite_reconnect_required (frame=%s)", got, payload)
	}
	if got := gjson.GetBytes(payload, "status").Int(); got != http.StatusConflict {
		t.Fatalf("status = %d, want 409", got)
	}

	select {
	case frame := <-upB.received:
		t.Fatalf("the rejected request was forwarded to Codex B: %s", frame)
	case <-time.After(300 * time.Millisecond):
	}

	// The session still works for models that belong to the bound target.
	if err := conn.WriteMessage(websocket.TextMessage, []byte(`{"type":"response.create","model":"gpt-5.1-a","input":[]}`)); err != nil {
		t.Fatalf("client write: %v", err)
	}
	if got := gjson.Get(expectUpstreamFrame(t, upA), "model").String(); got != "gpt-5.1-codex" {
		t.Fatalf("second request model = %q, want gpt-5.1-codex", got)
	}
}

// A model with no matching rule is rejected on the connection rather than routed
// somewhere arbitrary.
func TestCompositeResponsesWebSocketRejectsUnroutableModel(t *testing.T) {
	gin.SetMode(gin.TestMode)

	upA := newCompositeWSUpstream(t)
	upB := newCompositeWSUpstream(t)
	bridge, _ := compositeWSTestBridge(t, upA.server.URL, upB.server.URL, nil)
	conn := dialCompositeWSBridge(t, bridge)

	if err := conn.WriteMessage(websocket.TextMessage, []byte(`{"type":"response.create","model":"claude-opus-4","input":[]}`)); err != nil {
		t.Fatalf("client write: %v", err)
	}
	_, payload, err := conn.ReadMessage()
	if err != nil {
		t.Fatalf("client read: %v", err)
	}
	if got := gjson.GetBytes(payload, "error.code").String(); got != "composite_no_route" {
		t.Fatalf("error.code = %q, want composite_no_route (frame=%s)", got, payload)
	}
	select {
	case frame := <-upA.received:
		t.Fatalf("unroutable model reached an upstream: %s", frame)
	case frame := <-upB.received:
		t.Fatalf("unroutable model reached an upstream: %s", frame)
	case <-time.After(300 * time.Millisecond):
	}
}

// A key allowed only the composite must not be able to open a session against a target it
// is not permitted to use: the connection is refused instead of dialing Codex A.
func TestCompositeResponsesWebSocketEnforcesTargetACL(t *testing.T) {
	gin.SetMode(gin.TestMode)

	upA := newCompositeWSUpstream(t)
	upB := newCompositeWSUpstream(t)

	var key *apikey.ValidatedKey
	bridge, cfgManager := compositeWSTestBridge(t, upA.server.URL, upB.server.URL, &key)

	// Grant the composite only. Its targets stay outside the allow-list.
	compositeID := cfgManager.GetConfig().ResponsesUpstream[2].ID
	key = &apikey.ValidatedKey{AllowedChannelsResp: []string{compositeID}}

	conn := dialCompositeWSBridge(t, bridge)
	if err := conn.WriteMessage(websocket.TextMessage, []byte(`{"type":"response.create","model":"gpt-5.1-a","input":[]}`)); err != nil {
		t.Fatalf("client write: %v", err)
	}

	_, payload, err := conn.ReadMessage()
	if err != nil {
		t.Fatalf("client read: %v", err)
	}
	if gjson.GetBytes(payload, "type").String() != "error" {
		t.Fatalf("expected an error frame, got %s", payload)
	}

	select {
	case frame := <-upA.received:
		t.Fatalf("a denied target was dialed and sent %s", frame)
	case frame := <-upB.received:
		t.Fatalf("a denied target was dialed and sent %s", frame)
	case <-time.After(300 * time.Millisecond):
	}

	// Granting the target makes the same session work, proving the refusal came from the
	// permission check rather than from a broken route.
	targetID := cfgManager.GetConfig().ResponsesUpstream[0].ID
	key = &apikey.ValidatedKey{AllowedChannelsResp: []string{compositeID, targetID}}

	allowedConn := dialCompositeWSBridge(t, bridge)
	if err := allowedConn.WriteMessage(websocket.TextMessage, []byte(`{"type":"response.create","model":"gpt-5.1-a","input":[]}`)); err != nil {
		t.Fatalf("client write: %v", err)
	}
	if got := gjson.Get(expectUpstreamFrame(t, upA), "model").String(); got != "gpt-5.1-codex" {
		t.Fatalf("allowed target routing failed, model = %q", got)
	}
}
