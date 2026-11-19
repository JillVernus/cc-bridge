package forwardproxy

import (
	"bytes"
	"log"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/JillVernus/cc-bridge/internal/requestlog"
	"github.com/JillVernus/cc-bridge/internal/utils"
	"github.com/tidwall/gjson"
)

// wsCaptureTracker turns the message stream of an intercepted Responses WebSocket into
// request-log rows.
//
// One connection carries many logical requests: Codex sends a "response.create", reads the
// event stream until "response.completed", then reuses the socket for the next turn. Each
// create/complete pair becomes its own row, mirroring the native handler's tracker in
// handlers/responses_websocket.go.
//
// Both directions of the relay drive this concurrently, so every entry point takes the mutex.
type wsCaptureTracker struct {
	mu       sync.Mutex
	server   *Server
	hostOnly string
	endpoint string
	// handshakeHeader is the upgrade request's headers, used as the audit record's request
	// headers since individual frames carry none.
	handshakeHeader http.Header
	providerName    string
	costWindow      xInitiatorCostWindowRef
	// account is resolved once from the handshake, since individual frames carry no
	// credentials and the socket serves a single account for its whole life.
	account interceptedCodexAccount
	// channelName is resolved from the same handshake and for the same reason: the label names
	// the subscription behind the socket, and frames cannot name it.
	channelName     string
	subscriptionKey string

	requestLogID string
	startTime    time.Time
	model        string
	completed    bool

	firstTokenDetector *utils.FirstTokenDetector
	firstTokenTime     *time.Time
	firstPayloadTime   *time.Time

	debugRequest  []byte
	debugResponse bytes.Buffer
}

func newWSCaptureTracker(s *Server, req *http.Request, hostOnly string, costWindow xInitiatorCostWindowRef) *wsCaptureTracker {
	account, _ := codexAccountFromRequestHeaders(req.Header)
	return &wsCaptureTracker{
		server:          s,
		hostOnly:        hostOnly,
		endpoint:        req.URL.Path,
		handshakeHeader: req.Header.Clone(),
		providerName:    s.resolveInterceptedProviderName(hostOnly),
		costWindow:      costWindow,
		account:         account,
		channelName:     forwardProxyChannelNameForRequest(req),
		subscriptionKey: subscriptionAccountKey(req, nil),
	}
}

// observeClientMessage starts a new row when the client asks for a response.
func (t *wsCaptureTracker) observeClientMessage(payload []byte) {
	if t == nil || t.server == nil || t.server.requestLogManager == nil {
		return
	}
	if strings.TrimSpace(gjson.GetBytes(payload, "type").String()) != "response.create" {
		return
	}

	t.mu.Lock()
	defer t.mu.Unlock()

	// A second create while one is still in flight would overwrite the row in progress.
	// The upstream relays serve one response per connection at a time, so this means we
	// misread the stream rather than that a second request truly started.
	if t.requestLogID != "" && !t.completed {
		return
	}

	t.startTime = time.Now()
	t.completed = false
	t.firstTokenTime = nil
	t.firstPayloadTime = nil
	t.firstTokenDetector = utils.NewFirstTokenDetector(utils.FirstTokenProtocolResponsesSSE)
	t.debugRequest = append(t.debugRequest[:0], payload...)
	t.debugResponse.Reset()
	t.model = strings.TrimSpace(gjson.GetBytes(payload, "model").String())

	clientID, sessionID := extractInterceptedClientSession("responses", payload)
	record := &requestlog.RequestLog{
		Status:                 requestlog.StatusPending,
		InitialTime:            t.startTime,
		Type:                   "responses",
		ProviderName:           t.providerName,
		Model:                  t.model,
		ReasoningEffort:        extractInterceptedReasoningEffort("responses", payload),
		ServiceTier:            extractInterceptedServiceTier("responses", payload),
		Stream:                 true,
		Transport:              "ws",
		Endpoint:               t.endpoint,
		Domain:                 t.hostOnly,
		ChannelID:              0,
		ChannelUID:             forwardProxyChannelUID,
		ChannelName:            t.channelName,
		SubscriptionAccountKey: t.subscriptionKey,
		ClientID:               clientID,
		SessionID:              sessionID,
		CreatedAt:              time.Now(),
	}
	if err := t.server.requestLogManager.Add(record); err != nil {
		log.Printf("[fwd-proxy] failed to create WebSocket pending log: %v", err)
		t.requestLogID = ""
		return
	}
	t.requestLogID = record.ID
}

// observeUpstreamMessage folds one upstream event into the row in flight.
func (t *wsCaptureTracker) observeUpstreamMessage(payload []byte) {
	if t == nil || t.server == nil || t.server.requestLogManager == nil {
		return
	}

	t.mu.Lock()
	defer t.mu.Unlock()

	eventType := strings.TrimSpace(gjson.GetBytes(payload, "type").String())

	// Subscription limits belong to the connection, not to one turn: the frame can arrive
	// before the first create or after a completion, so it is handled ahead of the row-state
	// guard below. It is also not model output, which keeps it out of first-token timing —
	// counting it would report a first token for a response that had not streamed anything.
	if eventType == codexRateLimitsEventType {
		t.server.observeCodexRateLimitsFrame(t.account, t.hostOnly, payload)
		return
	}

	if t.requestLogID == "" || t.completed {
		return
	}

	t.captureDebugResponseLocked(payload)
	t.observeFirstTokenLocked(payload, eventType)

	switch eventType {
	case "response.completed", "response.done":
		t.completeLocked(payload)
	case "error", "response.failed":
		message := firstNonEmptyString(
			strings.TrimSpace(gjson.GetBytes(payload, "error.message").String()),
			strings.TrimSpace(gjson.GetBytes(payload, "response.error.message").String()),
			"Responses WebSocket upstream error",
		)
		t.completeErrorLocked(http.StatusBadGateway, message)
	}
}

// finish closes out a row still in flight when the connection ends, so a dropped socket does
// not leave a row pending forever.
func (t *wsCaptureTracker) finish() {
	if t == nil || t.server == nil || t.server.requestLogManager == nil {
		return
	}

	t.mu.Lock()
	defer t.mu.Unlock()

	if t.requestLogID == "" || t.completed {
		return
	}
	t.completeErrorLocked(499, "websocket closed before response.completed")
}

func (t *wsCaptureTracker) observeFirstTokenLocked(payload []byte, eventType string) {
	if len(bytes.TrimSpace(payload)) == 0 {
		return
	}
	// Terminal events are not tokens; counting them would report a first-token time for a
	// response that never streamed anything.
	if t.firstPayloadTime == nil && !isWSResponsesTerminalEvent(eventType) {
		now := time.Now()
		t.firstPayloadTime = &now
	}
	if t.firstTokenDetector != nil && t.firstTokenTime == nil {
		if t.firstTokenDetector.ObserveLine("data: " + string(payload)) {
			now := time.Now()
			t.firstTokenTime = &now
		}
	}
}

func (t *wsCaptureTracker) completeLocked(payload []byte) {
	endTime := time.Now()
	firstTokenTime := t.firstTokenTime
	if firstTokenTime == nil {
		firstTokenTime = t.firstPayloadTime
	}

	usage := parseResponsesJSONUsage(payload, t.model)
	record := createInterceptedCompletionRecord(
		t.endpoint, t.channelName, usage, http.StatusOK, t.startTime, endTime, t.providerName, firstTokenTime,
	)
	record.Model = t.model
	record.Stream = true
	record.Transport = "ws"
	record.Endpoint = t.endpoint

	t.server.finalizeInterceptedCompletionRecord(t.requestLogID, t.hostOnly, t.costWindow, record)
	t.saveDebugLogLocked(http.StatusOK)
	t.completed = true
}

func (t *wsCaptureTracker) completeErrorLocked(status int, message string) {
	endTime := time.Now()
	record := &requestlog.RequestLog{
		Status:       requestlog.StatusError,
		CompleteTime: endTime,
		DurationMs:   endTime.Sub(t.startTime).Milliseconds(),
		Type:         "responses",
		ProviderName: t.providerName,
		Model:        t.model,
		HTTPStatus:   status,
		Error:        message,
		Stream:       true,
		Transport:    "ws",
		Endpoint:     t.endpoint,
		ChannelUID:   forwardProxyChannelUID,
		ChannelName:  t.channelName,
	}
	if err := t.server.requestLogManager.Update(t.requestLogID, record); err != nil {
		log.Printf("[fwd-proxy] failed to fail WebSocket request log: %v", err)
	}
	t.saveDebugLogLocked(status)
	t.completed = true
}

// captureDebugResponseLocked accumulates upstream events as JSONL, matching the shape the
// native WebSocket handler stores so the debug viewer renders both identically.
func (t *wsCaptureTracker) captureDebugResponseLocked(payload []byte) {
	if !t.server.isDebugEnabled() {
		return
	}
	if t.debugResponse.Len() > 0 {
		t.debugResponse.WriteByte('\n')
	}
	t.debugResponse.Write(payload)
}

func (t *wsCaptureTracker) saveDebugLogLocked(status int) {
	if t.requestLogID == "" {
		return
	}
	t.server.saveDebugLog(
		t.requestLogID,
		&http.Request{Method: http.MethodGet, URL: &url.URL{Path: t.endpoint}, Header: t.handshakeHeader},
		t.debugRequest,
		status,
		http.Header{"Content-Type": []string{"application/jsonl"}},
		t.debugResponse.Bytes(),
		nil,
	)
}

// isWSResponsesTerminalEvent reports whether an event ends a response rather than carrying
// streamed output.
func isWSResponsesTerminalEvent(eventType string) bool {
	eventType = strings.TrimSpace(eventType)
	switch eventType {
	case "":
		return false
	case "error", "response.failed", "response.incomplete", "response.completed", "response.done":
		return true
	}
	return strings.HasPrefix(eventType, "response.") && strings.HasSuffix(eventType, ".done")
}
