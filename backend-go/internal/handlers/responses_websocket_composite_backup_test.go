package handlers

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/JillVernus/cc-bridge/internal/apikey"
	"github.com/JillVernus/cc-bridge/internal/config"
	"github.com/JillVernus/cc-bridge/internal/requestlog"
	"github.com/gin-gonic/gin"
	"github.com/gorilla/websocket"
	"github.com/tidwall/gjson"
)

// useCompositeWSBackup gives the composite one rule: channel A first, channel B as its backup.
func useCompositeWSBackup(t *testing.T, cfgManager *config.ConfigManager, accepted ...string) {
	t.Helper()
	channels := cfgManager.GetConfig().ResponsesUpstream
	if _, err := cfgManager.UpdateResponsesUpstream(2, config.UpstreamUpdate{CompositeMappings: []config.CompositeMapping{{
		MatchType:              config.CompositeMatchTypeExact,
		Pattern:                "gpt-5.1-a",
		TargetPool:             config.CompositeTargetPoolResponses,
		TargetChannelID:        channels[0].ID,
		FailoverTargets:        []config.CompositeTargetRef{{Pool: config.CompositeTargetPoolResponses, ChannelID: channels[1].ID}},
		AcceptedResponseModels: accepted,
	}}}); err != nil {
		t.Fatalf("set composite rule: %v", err)
	}
}

// askCompositeWS opens a connection, sends one request and returns the first answer.
func askCompositeWS(t *testing.T, conn *websocket.Conn) []byte {
	t.Helper()
	if err := conn.WriteMessage(websocket.TextMessage, []byte(`{"type":"response.create","model":"gpt-5.1-a","input":[]}`)); err != nil {
		t.Fatalf("client write: %v", err)
	}
	_ = conn.SetReadDeadline(time.Now().Add(5 * time.Second))
	_, payload, err := conn.ReadMessage()
	if err != nil {
		t.Fatalf("client read: %v", err)
	}
	return payload
}

func expectNoUpstreamFrame(t *testing.T, up *compositeWSUpstream, why string) {
	t.Helper()
	select {
	case frame := <-up.received:
		t.Fatalf("%s, but it received %s", why, frame)
	case <-time.After(200 * time.Millisecond):
	}
}

func TestCompositeResponsesWebSocketUsesBackupWhenChannelIsUnreachable(t *testing.T) {
	gin.SetMode(gin.TestMode)

	t.Run("backup answers", func(t *testing.T) {
		upB := newCompositeWSUpstream(t)
		bridge, cfgManager := compositeWSTestBridge(t, newDeadUpstreamURL(t), upB.server.URL, nil)
		useCompositeWSBackup(t, cfgManager)

		conn := dialCompositeWSBridge(t, bridge)
		for turn := 1; turn <= 2; turn++ {
			if got := gjson.GetBytes(askCompositeWS(t, conn), "type").String(); got != "response.completed" {
				t.Fatalf("turn %d: type = %q, want the backup's answer", turn, got)
			}
			expectUpstreamFrame(t, upB)
		}
	})

	t.Run("every channel unreachable", func(t *testing.T) {
		bridge, cfgManager := compositeWSTestBridge(t, newDeadUpstreamURL(t), newDeadUpstreamURL(t), nil)
		useCompositeWSBackup(t, cfgManager)

		answer := askCompositeWS(t, dialCompositeWSBridge(t, bridge))
		if got := gjson.GetBytes(answer, "error.code").String(); got != "composite_target_unavailable" {
			t.Fatalf("error.code = %q, want composite_target_unavailable (frame=%s)", got, answer)
		}
		if got := gjson.GetBytes(answer, "status").Int(); got != http.StatusBadGateway {
			t.Fatalf("status = %d, want 502", got)
		}
	})

	t.Run("backup the key may not use", func(t *testing.T) {
		upB := newCompositeWSUpstream(t)
		var key *apikey.ValidatedKey
		bridge, cfgManager := compositeWSTestBridge(t, newDeadUpstreamURL(t), upB.server.URL, &key)
		useCompositeWSBackup(t, cfgManager)
		channels := cfgManager.GetConfig().ResponsesUpstream
		key = &apikey.ValidatedKey{AllowedChannelsResp: []string{channels[0].ID, channels[2].ID}}

		answer := askCompositeWS(t, dialCompositeWSBridge(t, bridge))
		if got := gjson.GetBytes(answer, "type").String(); got != "error" {
			t.Fatalf("type = %q, want error", got)
		}
		expectNoUpstreamFrame(t, upB, "the key may not use the backup")
	})
}

// The fake upstream answers every request with model "m".
func TestCompositeResponsesWebSocketChecksAnswerModel(t *testing.T) {
	gin.SetMode(gin.TestMode)

	t.Run("rejected answer, then the backup on the next connection", func(t *testing.T) {
		upA, upB := newCompositeWSUpstream(t), newCompositeWSUpstream(t)
		logs := newTestRequestLogManager(t)
		bridge, cfgManager := compositeWSTestBridgeWithLog(t, upA.server.URL, upB.server.URL, nil, logs)
		useCompositeWSBackup(t, cfgManager, "gpt-5.1")
		failover := cfgManager.GetFailoverConfig()
		failover.ModelMismatchCooldownSeconds = 300
		if err := cfgManager.UpdateFailoverConfig(failover); err != nil {
			t.Fatalf("UpdateFailoverConfig: %v", err)
		}

		conn := dialCompositeWSBridge(t, bridge)
		answer := askCompositeWS(t, conn)
		if got := gjson.GetBytes(answer, "error.code").String(); got != "response_model_not_accepted" {
			t.Fatalf("error.code = %q, want response_model_not_accepted (frame=%s)", got, answer)
		}
		// Codex 0.180.0 reconnects and sends the conversation again on a 502.
		if got := gjson.GetBytes(answer, "status").Int(); got != http.StatusBadGateway {
			t.Fatalf("status = %d, want 502", got)
		}
		if _, payload, err := conn.ReadMessage(); err == nil {
			t.Fatalf("the connection stayed open and delivered %s", payload)
		}
		expectUpstreamFrame(t, upA)
		expectNoUpstreamFrame(t, upB, "the turn must not move to the backup on this connection")

		recent, err := logs.GetRecent(&requestlog.RequestLogFilter{Limit: 10})
		if err != nil || len(recent.Requests) != 1 {
			t.Fatalf("request log = %+v, err %v; want one row", recent, err)
		}
		row := recent.Requests[0]
		if row.Status != requestlog.StatusError || row.ResponseModel != "m" || !strings.Contains(row.FailoverInfo, "model_mismatch") {
			t.Fatalf("row status %q, response model %q, failover %q", row.Status, row.ResponseModel, row.FailoverInfo)
		}

		askCompositeWS(t, dialCompositeWSBridge(t, bridge))
		expectUpstreamFrame(t, upB)
		expectNoUpstreamFrame(t, upA, "the channel is cooling down")
	})

	t.Run("accepted answer", func(t *testing.T) {
		upA, upB := newCompositeWSUpstream(t), newCompositeWSUpstream(t)
		bridge, cfgManager := compositeWSTestBridge(t, upA.server.URL, upB.server.URL, nil)
		useCompositeWSBackup(t, cfgManager, "m")

		conn := dialCompositeWSBridge(t, bridge)
		for turn := 1; turn <= 2; turn++ {
			if got := gjson.GetBytes(askCompositeWS(t, conn), "type").String(); got != "response.completed" {
				t.Fatalf("turn %d: type = %q, want response.completed", turn, got)
			}
			expectUpstreamFrame(t, upA)
		}
	})
}
