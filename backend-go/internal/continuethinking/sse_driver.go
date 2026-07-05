package continuethinking

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"time"
)

// RoundOpener issues one upstream streaming request with a payload already
// shaped by BuildRoundPayload. The handler owns transport (OAuth headers vs
// API-key passthrough) and must NOT sanitize the replayed encrypted reasoning.
// The returned response body is closed by the fold.
type RoundOpener func(ctx context.Context, payload map[string]any) (*http.Response, error)

// Deps is the HTTP/SSE input to FoldStream. It keeps the handler decoupled from
// the fold internals: handlers wire closures, the package stays pure.
type Deps struct {
	// Round1Body is the already-opened round-1 upstream response body. The fold
	// closes it when done with the round.
	Round1Body io.ReadCloser
	// Round1StatusCode is the HTTP status of the round-1 response.
	Round1StatusCode int
	// Round1Headers is the round-1 upstream response headers (for debug logging).
	Round1Headers http.Header
	// Round1RequestBody is the serialized round-1 upstream request body (debug).
	Round1RequestBody []byte
	// Round1RequestSentAt is when round 1's upstream request was dispatched.
	Round1RequestSentAt time.Time

	// BaseBody is the parsed client request body (used to rebuild continuation
	// rounds via BuildRoundPayload). Not mutated.
	BaseBody map[string]any
	// OrigInput is the original `input` items from the client request.
	OrigInput []any

	// OpenRound issues one upstream streaming continuation request.
	OpenRound RoundOpener

	// OnRoundUsage reports each round's real upstream usage for logging. May be nil.
	OnRoundUsage func(round int, u RoundUsage)
	// OnRoundStart reports when a continuation round is dispatched upstream.
	// It returns an optional log row ID that callers may associate with the round.
	OnRoundStart func(round int, requestBody []byte, sentAt time.Time) string
	// OnRoundOpenFailed reports a continuation dispatch failure after OnRoundStart.
	OnRoundOpenFailed func(round int, requestLogID string, sentAt time.Time, statusCode int, err error)

	// Log, if non-nil, is used for the per-round decision log line.
	Log func(format string, args ...any)
}

// FoldStream drives the N-round fold over the HTTP/SSE transport and returns the
// downstream SSE byte stream. It blocks until the fold completes. This is the
// entry point the /v1/responses streaming handler imports.
func FoldStream(ctx context.Context, deps Deps) []byte {
	d := &sseDriver{
		opener:            deps.OpenRound,
		body:              deps.Round1Body,
		statusCode:        deps.Round1StatusCode,
		reqBody:           deps.Round1RequestBody,
		reqSentAt:         deps.Round1RequestSentAt,
		respStatus:        deps.Round1StatusCode,
		respHeaders:       deps.Round1Headers,
		nextRound:         2,
		onRoundStart:      deps.OnRoundStart,
		onRoundOpenFailed: deps.OnRoundOpenFailed,
	}
	result := Fold(ctx, d, FoldConfig{
		BaseBody:                      deps.BaseBody,
		OrigInput:                     deps.OrigInput,
		AllowPassthroughOnCleanRound1: true,
		OnRoundUsage:                  deps.OnRoundUsage,
		Log:                           deps.Log,
	})
	if len(result.PassthroughResponseBody) > 0 {
		return sanitizeCleanRound1Passthrough(result.PassthroughResponseBody)
	}
	return d.out
}

func sanitizeCleanRound1Passthrough(raw []byte) []byte {
	// Round 1 forces encrypted reasoning for possible replay. If no continuation
	// is needed, hide that internal item so downstream sees the same answer
	// shape it would have seen with continue-thinking disabled.
	events := IncrementalSSE(bytes.NewReader(raw))
	if len(events) == 0 {
		return raw
	}

	hiddenIndexes := map[string]bool{}
	visibleIndexes := map[string]int{}
	nextVisibleIndex := 0
	changed := false
	var out []byte

	for _, ev := range events {
		if ev.Done {
			out = append(out, SerializeDone()...)
			continue
		}
		if ev.Data == nil {
			continue
		}

		obj := ev.Data
		eventType, _ := obj["type"].(string)
		outputIndex, hasOutputIndex := obj["output_index"]
		outputIndexKey := ""
		if hasOutputIndex {
			outputIndexKey = itoa(asInt(outputIndex))
		}

		if sanitizeResponseOutput(obj) {
			changed = true
		}

		if eventType == "response.output_item.added" {
			item, _ := obj["item"].(map[string]any)
			itemType, _ := item["type"].(string)
			if itemType == "reasoning" {
				if outputIndexKey != "" {
					hiddenIndexes[outputIndexKey] = true
				}
				changed = true
				continue
			}
			if outputIndexKey != "" {
				visibleIndexes[outputIndexKey] = nextVisibleIndex
				obj["output_index"] = nextVisibleIndex
				nextVisibleIndex++
				if asInt(outputIndex) != obj["output_index"] {
					changed = true
				}
			}
		} else if hasOutputIndex {
			if hiddenIndexes[outputIndexKey] {
				changed = true
				continue
			}
			if mapped, ok := visibleIndexes[outputIndexKey]; ok {
				obj["output_index"] = mapped
				if asInt(outputIndex) != mapped {
					changed = true
				}
			}
		}

		out = append(out, SerializeEvent(obj)...)
	}

	if !changed {
		return raw
	}
	return out
}

func sanitizeResponseOutput(event map[string]any) bool {
	resp, _ := event["response"].(map[string]any)
	if resp == nil {
		return false
	}
	output, _ := resp["output"].([]any)
	if output == nil {
		return false
	}

	filtered := make([]any, 0, len(output))
	changed := false
	for _, rawItem := range output {
		item, _ := rawItem.(map[string]any)
		itemType, _ := item["type"].(string)
		if itemType == "reasoning" {
			changed = true
			continue
		}
		filtered = append(filtered, rawItem)
	}
	if changed {
		resp["output"] = filtered
	}
	return changed
}

// sseDriver implements Driver over the HTTP/SSE transport: each round is its own
// HTTP request, and downstream events are accumulated as SSE bytes.
type sseDriver struct {
	opener RoundOpener

	// current round source + trace metadata.
	body        io.ReadCloser
	statusCode  int
	reqBody     []byte
	reqSentAt   time.Time
	respStatus  int
	respHeaders http.Header
	nextRound   int

	onRoundStart      func(round int, requestBody []byte, sentAt time.Time) string
	onRoundOpenFailed func(round int, requestLogID string, sentAt time.Time, statusCode int, err error)

	out []byte
}

func (d *sseDriver) ReadRound(ctx context.Context) (RoundInput, bool) {
	if d.body == nil {
		return RoundInput{}, false
	}
	var respBuf bytes.Buffer
	tee := io.TeeReader(d.body, &respBuf)
	events, firstPayloadAt := IncrementalSSEWithTiming(tee)
	completeAt := time.Now()
	_ = d.body.Close()
	d.body = nil
	return RoundInput{
		Events:          events,
		FirstPayloadAt:  firstPayloadAt,
		RequestSentAt:   d.reqSentAt,
		CompleteAt:      completeAt,
		StatusCode:      d.statusCode,
		RequestBody:     d.reqBody,
		ResponseBody:    respBuf.Bytes(),
		ResponseHeaders: d.respHeaders,
	}, true
}

func (d *sseDriver) OpenContinuation(ctx context.Context, payload map[string]any) bool {
	if b, err := json.Marshal(payload); err == nil {
		d.reqBody = b
	}
	d.reqSentAt = time.Now()
	round := d.nextRound
	if round <= 0 {
		round = 2
	}
	d.nextRound = round + 1

	var requestLogID string
	if d.onRoundStart != nil {
		requestLogID = d.onRoundStart(round, d.reqBody, d.reqSentAt)
	}
	resp, err := d.opener(ctx, payload)
	if err != nil || resp == nil {
		if d.onRoundOpenFailed != nil {
			d.onRoundOpenFailed(round, requestLogID, d.reqSentAt, 0, err)
		}
		return false
	}
	d.respStatus = resp.StatusCode
	d.respHeaders = resp.Header
	if resp.StatusCode >= 400 {
		_ = resp.Body.Close()
		if d.onRoundOpenFailed != nil {
			d.onRoundOpenFailed(round, requestLogID, d.reqSentAt, resp.StatusCode, nil)
		}
		return false
	}
	d.body = resp.Body
	d.statusCode = resp.StatusCode
	return true
}

func (d *sseDriver) Emit(event map[string]any) {
	d.out = append(d.out, SerializeEvent(event)...)
}

func (d *sseDriver) EmitDone() {
	d.out = append(d.out, SerializeDone()...)
}
