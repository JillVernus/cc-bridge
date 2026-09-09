package handlers

import (
	"net/http"
	"testing"
	"time"

	"github.com/JillVernus/cc-bridge/internal/config"
	"github.com/gin-gonic/gin"
	"github.com/gorilla/websocket"
	"github.com/tidwall/gjson"
)

// The ordinary Codex flow: a follow-up turn replays previous_response_id and encrypted
// reasoning, and must be forwarded normally to the channel its model is assigned to.
// Rejecting these would make multi-turn Codex over HTTP unusable.
func TestCompositeForwardsOrdinaryFollowUp(t *testing.T) {
	gin.SetMode(gin.TestMode)

	for _, mode := range []string{"single", "multi"} {
		for _, state := range []struct {
			name  string
			field string
		}{
			{"previous_response_id", `"previous_response_id":"resp_prev","input":[]`},
			{"encrypted_content", `"input":[{"type":"reasoning","encrypted_content":"blob"}]`},
			{"both", `"previous_response_id":"resp_prev","input":[{"type":"reasoning","encrypted_content":"blob"}]`},
		} {
			t.Run(mode+"/"+state.name, func(t *testing.T) {
				channelA := newResponsesUpstreamStub(t, "a")
				channelB := newResponsesUpstreamStub(t, "b")
				cfgManager := newTestConfigManagerWithConfig(t, aclCompositeConfig(channelA.server.URL, channelB.server.URL))

				rec, c, body, req := compositeContinuationRequest(t, "gpt-5.1", state.field)
				if mode == "single" {
					runSingleChannelComposite(t, cfgManager, c, body, req, nil, nil)
				} else {
					runMultiChannelComposite(t, cfgManager, c, body, req, nil, nil)
				}

				if rec.Code != http.StatusOK {
					t.Fatalf("follow-up was not forwarded: status = %d (body=%s)", rec.Code, rec.Body.String())
				}
				if channelA.hitCount() != 1 {
					t.Fatalf("assigned channel hits = %d, want 1", channelA.hitCount())
				}
				if channelB.hitCount() != 0 {
					t.Fatalf("the other rule's channel was contacted (%d hits)", channelB.hitCount())
				}
			})
		}
	}
}

// Two turns of the same conversation on the same model land on the same channel. This is
// the determinism the reduced scope relies on: routing is a pure function of
// (model, rule set), with no failover to perturb it.
func TestCompositeKeepsSameModelConversationOnOneChannel(t *testing.T) {
	gin.SetMode(gin.TestMode)

	channelA := newResponsesUpstreamStub(t, "a")
	channelB := newResponsesUpstreamStub(t, "b")
	cfgManager := newTestConfigManagerWithConfig(t, aclCompositeConfig(channelA.server.URL, channelB.server.URL))

	_, c, body, req := compositeRoutingRequest(t, "gpt-5.1", nil)
	runSingleChannelComposite(t, cfgManager, c, body, req, nil, nil)

	_, c2, body2, req2 := compositeContinuationRequest(t, "gpt-5.1", `"previous_response_id":"resp_a","input":[]`)
	runSingleChannelComposite(t, cfgManager, c2, body2, req2, nil, nil)

	if channelA.hitCount() != 2 {
		t.Fatalf("both turns should have gone to the same channel; A hits = %d, want 2", channelA.hitCount())
	}
	if channelB.hitCount() != 0 {
		t.Fatalf("the conversation moved to another channel (%d hits)", channelB.hitCount())
	}
}

// A failing assigned channel does not send the follow-up somewhere else — the request
// fails instead. That is what makes the determinism above hold under failure.
func TestCompositeFollowUpIsNotRedirectedWhenChannelFails(t *testing.T) {
	gin.SetMode(gin.TestMode)

	channelB := newResponsesUpstreamStub(t, "b")
	cfgManager := newTestConfigManagerWithConfig(t, aclCompositeConfig(newDeadUpstreamURL(t), channelB.server.URL))

	rec, c, body, req := compositeContinuationRequest(t, "gpt-5.1", `"previous_response_id":"resp_a","input":[]`)
	runSingleChannelComposite(t, cfgManager, c, body, req, nil, nil)

	if channelB.hitCount() != 0 {
		t.Fatalf("a follow-up was replayed on another channel (%d hits)", channelB.hitCount())
	}
	if rec.Code == http.StatusOK {
		t.Fatalf("expected an error status, got 200 body=%s", rec.Body.String())
	}
}

// newDeadUpstreamURL returns an address nothing is listening on, so every request to it
// fails to connect.
func newDeadUpstreamURL(t *testing.T) string {
	t.Helper()
	dead := newResponsesUpstreamStub(t, "dead")
	url := dead.server.URL
	dead.server.Close()
	return url
}

// Continuation within an established WebSocket session keeps working: the follow-up
// carries state minted by the upstream this connection is bound to.
func TestCompositeWebSocketAllowsContinuationOnBoundSession(t *testing.T) {
	gin.SetMode(gin.TestMode)

	upA := newCompositeWSUpstream(t)
	upB := newCompositeWSUpstream(t)
	bridge, _ := compositeWSTestBridge(t, upA.server.URL, upB.server.URL, nil)
	conn := dialCompositeWSBridge(t, bridge)

	// Turn 1: a stateless request binds the session to Codex A.
	if err := conn.WriteMessage(websocket.TextMessage, []byte(`{"type":"response.create","model":"gpt-5.1-a","input":[]}`)); err != nil {
		t.Fatalf("client write: %v", err)
	}
	if got := gjson.Get(expectUpstreamFrame(t, upA), "model").String(); got != "gpt-5.1-codex" {
		t.Fatalf("turn 1 model = %q, want gpt-5.1-codex", got)
	}
	if _, _, err := conn.ReadMessage(); err != nil {
		t.Fatalf("client read completion: %v", err)
	}

	// Turn 2: the follow-up carries state produced by Codex A on this very connection.
	followUp := `{"type":"response.create","model":"gpt-5.1-a","previous_response_id":"resp_x","input":[{"type":"reasoning","encrypted_content":"blob"}]}`
	if err := conn.WriteMessage(websocket.TextMessage, []byte(followUp)); err != nil {
		t.Fatalf("client write: %v", err)
	}

	relayed := expectUpstreamFrame(t, upA)
	if got := gjson.Get(relayed, "previous_response_id").String(); got != "resp_x" {
		t.Fatalf("bound-session continuation was not relayed intact: %s", relayed)
	}

	select {
	case sent := <-upB.received:
		t.Fatalf("the bound session leaked a request to the other channel: %s", sent)
	case <-time.After(300 * time.Millisecond):
	}
}

// The one transition the WebSocket *can* see: a later frame whose model routes to a
// different channel. The session is bound, so the frame is refused with a reconnect error
// rather than being relayed to an upstream that never produced this conversation's state.
func TestCompositeWebSocketRefusesModelSwitchOnBoundSession(t *testing.T) {
	gin.SetMode(gin.TestMode)

	upA := newCompositeWSUpstream(t)
	upB := newCompositeWSUpstream(t)
	bridge, _ := compositeWSTestBridge(t, upA.server.URL, upB.server.URL, nil)
	conn := dialCompositeWSBridge(t, bridge)

	if err := conn.WriteMessage(websocket.TextMessage, []byte(`{"type":"response.create","model":"gpt-5.1-a","input":[]}`)); err != nil {
		t.Fatalf("client write: %v", err)
	}
	expectUpstreamFrame(t, upA)
	if _, _, err := conn.ReadMessage(); err != nil {
		t.Fatalf("client read completion: %v", err)
	}

	// Same connection, different model, carrying state minted by Codex A.
	switchFrame := `{"type":"response.create","model":"gpt-5.1-b","previous_response_id":"resp_x","input":[]}`
	if err := conn.WriteMessage(websocket.TextMessage, []byte(switchFrame)); err != nil {
		t.Fatalf("client write: %v", err)
	}

	_, payload, err := conn.ReadMessage()
	if err != nil {
		t.Fatalf("client read: %v", err)
	}
	if got := gjson.GetBytes(payload, "error.code").String(); got != "composite_reconnect_required" {
		t.Fatalf("error.code = %q, want composite_reconnect_required (frame=%s)", got, payload)
	}

	select {
	case sent := <-upB.received:
		t.Fatalf("a model switch was relayed to the other channel instead of being refused: %s", sent)
	case <-time.After(300 * time.Millisecond):
	}
}

// A fresh WebSocket connection carrying state is routed normally — there is no blanket
// rejection. It reaches the channel its model is assigned to, and no other.
func TestCompositeWebSocketRoutesFreshConnectionCarryingState(t *testing.T) {
	gin.SetMode(gin.TestMode)

	upA := newCompositeWSUpstream(t)
	upB := newCompositeWSUpstream(t)
	bridge, _ := compositeWSTestBridge(t, upA.server.URL, upB.server.URL, nil)
	conn := dialCompositeWSBridge(t, bridge)

	frame := `{"type":"response.create","model":"gpt-5.1-a","previous_response_id":"resp_prev","input":[{"type":"reasoning","encrypted_content":"blob"}]}`
	if err := conn.WriteMessage(websocket.TextMessage, []byte(frame)); err != nil {
		t.Fatalf("client write: %v", err)
	}

	relayed := expectUpstreamFrame(t, upA)
	if got := gjson.Get(relayed, "previous_response_id").String(); got != "resp_prev" {
		t.Fatalf("state was not relayed intact: %s", relayed)
	}

	select {
	case sent := <-upB.received:
		t.Fatalf("the request reached the wrong channel: %s", sent)
	case <-time.After(300 * time.Millisecond):
	}
}

// Direct (non-composite) channels and legacy composites are untouched by any of this.
func TestContinuationUnaffectedOutsideExplicitComposites(t *testing.T) {
	gin.SetMode(gin.TestMode)

	t.Run("direct channel", func(t *testing.T) {
		target := newResponsesUpstreamStub(t, "direct")
		cfgManager := newTestConfigManagerWithConfig(t, config.Config{
			ResponsesUpstream:    []config.UpstreamConfig{keyedResponsesChannel("resp-direct", "Direct", target.server.URL, 0)},
			ResponsesLoadBalance: "failover",
		})
		rec, c, body, req := compositeContinuationRequest(t, "gpt-5.1", `"previous_response_id":"resp_abc","input":[]`)
		runSingleChannelComposite(t, cfgManager, c, body, req, nil, nil)
		if target.hitCount() != 1 {
			t.Fatalf("direct channel continuation hits = %d, want 1 (status=%d body=%s)", target.hitCount(), rec.Code, rec.Body.String())
		}
	})

	t.Run("legacy composite", func(t *testing.T) {
		target := newResponsesUpstreamStub(t, "legacy")
		cfg := aclCompositeConfig(target.server.URL, "http://unused.invalid")
		cfg.ResponsesUpstream[0].CompositeMappings = []config.CompositeMapping{{
			Pattern:         "gpt-5",
			TargetPool:      config.CompositeTargetPoolResponses,
			TargetChannelID: "resp-a",
		}}
		cfgManager := newTestConfigManagerWithConfig(t, cfg)

		rec, c, body, req := compositeContinuationRequest(t, "gpt-5.1", `"previous_response_id":"resp_abc","input":[]`)
		runSingleChannelComposite(t, cfgManager, c, body, req, nil, nil)
		if target.hitCount() != 1 {
			t.Fatalf("legacy composite continuation hits = %d, want 1 (status=%d body=%s)", target.hitCount(), rec.Code, rec.Body.String())
		}
	})
}
