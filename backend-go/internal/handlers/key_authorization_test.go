package handlers

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/JillVernus/cc-bridge/internal/apikey"
	"github.com/JillVernus/cc-bridge/internal/config"
	"github.com/gorilla/websocket"
)

func TestHasAmbiguousRequestKeys(t *testing.T) {
	tests := map[string]bool{
		`{"model":"a","type":"response.create","input":[]}`:  false,
		`{"model":"a","metadata":{"model":"b","Model":"c"}}`: false,
		`{"input":[]}`:                                         false,
		`{"model":"a","model":"b"}`:                            true,
		`{"model":"a","Model":"b"}`:                            true,
		`{"Model":"a"}`:                                        true,
		`{"model":"a","\u006dodel":"b"}`:                       true,
		`{"type":"x","type":"response.create"}`:                true,
		`{"service_tier":"default","service_tier":"priority"}`: true,
	}
	for body, want := range tests {
		if got := hasAmbiguousRequestKeys([]byte(body)); got != want {
			t.Errorf("hasAmbiguousRequestKeys(%s) = %v, want %v", body, got, want)
		}
	}
}

// restrictModels limits the bridge's key to gpt-5.1.
func restrictModels(t *testing.T, b *proxyBridge, models ...string) {
	t.Helper()
	if _, err := b.apiKeyManager.Update(b.keyID, &apikey.UpdateAPIKeyRequest{AllowedModels: &models}); err != nil {
		t.Fatalf("restrict key: %v", err)
	}
}

func TestAmbiguousHTTPBodiesNeverReachTheUpstream(t *testing.T) {
	var hits atomic.Int32
	b := newProxyBridge(t, "responses", func(w http.ResponseWriter, _ *http.Request) {
		hits.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"id":"r","status":"completed","model":"gpt-5.1","output":[],"usage":{"input_tokens":1,"output_tokens":1}}`)
	})
	restrictModels(t, b, "gpt-5.1")
	rest := `,"max_tokens":5,"messages":[{"role":"user","content":"hi"}],"input":"hi"}`
	for _, path := range []string{"/v1/messages", "/v1/responses"} {
		for fields, want := range map[string]int{
			`{"model":"gpt-5.1"`:                         http.StatusOK,
			`{"model":"gpt-5.1-codex","Model":"gpt-5.1"`: http.StatusBadRequest,
			`{"model":"gpt-5.1-codex","model":"gpt-5.1"`: http.StatusBadRequest,
		} {
			hits.Store(0)
			status, _, body := b.post(t, path, fields+rest, nil)
			if status != want {
				t.Errorf("%s %s: status = %d, want %d (%s)", path, fields, status, want, body)
			}
			if reached := hits.Load() > 0; reached != (want == http.StatusOK) {
				t.Errorf("%s %s: reached upstream = %v", path, fields, reached)
			}
		}
	}
	if status, _, _ := b.post(t, "/v1/messages", `{"model":`, nil); status != http.StatusBadRequest {
		t.Errorf("unparseable Messages body: status = %d, want 400", status)
	}
}

// answeringWebSocket completes every response.create and counts the frames it received.
func answeringWebSocket(frames *atomic.Int32) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		conn, err := (&websocket.Upgrader{}).Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer conn.Close()
		for {
			if _, _, err := conn.ReadMessage(); err != nil {
				return
			}
			frames.Add(1)
			_ = conn.WriteMessage(websocket.TextMessage, []byte(`{"type":"response.completed","response":{"id":"r","model":"gpt-5.1","usage":{"input_tokens":10,"output_tokens":10,"total_tokens":20}}}`))
		}
	}
}

const allowedCreateFrame = `{"type":"response.create","model":"gpt-5.1","input":"hi"}`

// wsTurn sends one frame and returns the type and error code of the reply.
func wsTurn(t *testing.T, conn *websocket.Conn, frame string) (eventType, code string) {
	t.Helper()
	if err := conn.WriteMessage(websocket.TextMessage, []byte(frame)); err != nil {
		t.Fatalf("write: %v", err)
	}
	_, payload, err := conn.ReadMessage()
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	var reply struct {
		Type  string
		Error struct{ Code string }
	}
	if err := json.Unmarshal(payload, &reply); err != nil {
		t.Fatalf("decode %s: %v", payload, err)
	}
	return reply.Type, reply.Error.Code
}

func continueThinking(ch *config.UpstreamConfig) { ch.ContinueThinkingEnabled = true }

func TestAmbiguousWebSocketFramesNeverReachTheUpstream(t *testing.T) {
	adjust := map[string][]func(*config.UpstreamConfig){"relay": nil, "continue-thinking": {continueThinking}}
	for name, fns := range adjust {
		t.Run(name, func(t *testing.T) {
			var frames atomic.Int32
			b := newProxyBridge(t, "responses", answeringWebSocket(&frames), fns...)
			restrictModels(t, b, "gpt-5.1")
			conn := b.dial(t)
			for _, frame := range []string{
				`{"type":"response.create","model":"gpt-5.1","model":"gpt-5.1-codex","input":"hi"}`,
				`{"type":"x","type":"response.create","model":"gpt-5.1-codex","input":"hi"}`,
			} {
				if _, code := wsTurn(t, conn, frame); code != "ambiguous_request" {
					t.Errorf("%s: code = %q", frame, code)
				}
			}
			if frames.Load() != 0 {
				t.Errorf("%d ambiguous frames reached the upstream", frames.Load())
			}
			if eventType, code := wsTurn(t, conn, allowedCreateFrame); eventType != "response.completed" {
				t.Errorf("a normal frame afterwards got %s/%s", eventType, code)
			}
		})
	}
}

func TestOpenWebSocketFollowsKeyChanges(t *testing.T) {
	ctx := context.Background()
	other := []string{"other-model"}
	otherChannel := []string{"another-channel"}
	tests := []struct {
		name   string
		change func(b *proxyBridge) error
		code   string
		closed bool
	}{
		{"unchanged", func(*proxyBridge) error { return nil }, "", false},
		{"revoked", func(b *proxyBridge) error { return b.apiKeyManager.Revoke(b.keyID) }, "unauthorized", true},
		{"disabled", func(b *proxyBridge) error { return b.apiKeyManager.Disable(b.keyID) }, "unauthorized", true},
		{"rotated", func(b *proxyBridge) error { _, err := b.apiKeyManager.Rotate(b.keyID); return err }, "unauthorized", true},
		{"owner disabled", func(b *proxyBridge) error { return b.authService.DisableUser(ctx, "", b.user.ID) }, "unauthorized", true},
		{"key models narrowed", func(b *proxyBridge) error {
			_, err := b.apiKeyManager.Update(b.keyID, &apikey.UpdateAPIKeyRequest{AllowedModels: &other})
			return err
		}, "MODEL_NOT_ALLOWED", false},
		{"key channels narrowed", func(b *proxyBridge) error {
			_, err := b.apiKeyManager.Update(b.keyID, &apikey.UpdateAPIKeyRequest{AllowedChannelsResp: &otherChannel})
			return err
		}, "CHANNEL_NOT_ALLOWED", false},
		{"owner endpoints narrowed", func(b *proxyBridge) error {
			return b.authService.SetPermissions(ctx, b.user.ID, []string{"messages"}, nil)
		}, "ENDPOINT_NOT_ALLOWED", false},
	}
	for _, mode := range []struct {
		name string
		fns  []func(*config.UpstreamConfig)
	}{{"relay", nil}, {"continue-thinking", []func(*config.UpstreamConfig){continueThinking}}} {
		for _, tt := range tests {
			t.Run(mode.name+"/"+tt.name, func(t *testing.T) {
				var frames atomic.Int32
				b := newProxyBridge(t, "responses", answeringWebSocket(&frames), mode.fns...)
				conn := b.dial(t)
				if eventType, code := wsTurn(t, conn, allowedCreateFrame); eventType != "response.completed" {
					t.Fatalf("first turn got %s/%s", eventType, code)
				}
				if err := tt.change(b); err != nil {
					t.Fatalf("change: %v", err)
				}
				if _, code := wsTurn(t, conn, allowedCreateFrame); code != tt.code {
					t.Errorf("code after the change = %q, want %q", code, tt.code)
				}
				if tt.code != "" && frames.Load() != 1 {
					t.Errorf("upstream received %d frames, want only the first", frames.Load())
				}
				if tt.closed {
					if _, _, err := conn.ReadMessage(); err == nil {
						t.Error("the connection stayed open")
					}
				}
			})
		}
	}
}

func TestResponsesWebSocketMessagesFollowTheBodyLimit(t *testing.T) {
	var frames atomic.Int32
	b := newProxyBridge(t, "responses", answeringWebSocket(&frames))
	b.envCfg.MaxRequestBodyMB = 1
	conn := b.dial(t)
	if eventType, _ := wsTurn(t, conn, allowedCreateFrame); eventType != "response.completed" {
		t.Fatalf("a small frame got %s", eventType)
	}
	_ = conn.WriteMessage(websocket.TextMessage, []byte(`{"type":"response.create","model":"gpt-5.1","input":"`+strings.Repeat("a", 2<<20)+`"}`))
	if _, _, err := conn.ReadMessage(); err == nil {
		t.Error("an oversized frame was accepted")
	}
	if frames.Load() != 1 {
		t.Errorf("upstream received %d frames, want 1", frames.Load())
	}
}

// Every client upgrade must go through the helper that sets the read limit.
func TestResponsesWebSocketUpgradesShareOneHelper(t *testing.T) {
	files, err := filepath.Glob("responses_websocket*.go")
	if err != nil {
		t.Fatal(err)
	}
	calls := 0
	for _, file := range files {
		if !strings.HasSuffix(file, "_test.go") {
			data, err := os.ReadFile(file)
			if err != nil {
				t.Fatal(err)
			}
			calls += strings.Count(string(data), "responsesWebSocketUpgrader.Upgrade(")
		}
	}
	if calls != 1 {
		t.Errorf("found %d direct upgrades, want only the one in upgradeResponsesWebSocketClient", calls)
	}
}
