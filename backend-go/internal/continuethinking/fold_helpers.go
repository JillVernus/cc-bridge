package continuethinking

import (
	"maps"
	"strconv"
)

// bufferEntry holds the tentative events + final item for a buffered
// (message | function_call) output item of one round.
type bufferEntry struct {
	oi    any
	itype string
	item  map[string]any
	objs  []map[string]any
}

func findBuffer(buf []bufferEntry, oi any) *bufferEntry {
	for i := range buf {
		if buf[i].oi == oi {
			return &buf[i]
		}
	}
	return nil
}

func isTerminal(t string) bool {
	switch t {
	case "response.completed", "response.failed", "response.incomplete", "response.done":
		return true
	}
	return false
}

// IsTerminalType reports whether an event type is a round-terminating event.
// Exported so non-SSE drivers (e.g. the WebSocket transport) can break their
// read loop on the same set the fold engine treats as terminal.
func IsTerminalType(t string) bool { return isTerminal(t) }

// isErrorEvent reports whether an event is a bare upstream `error` frame (e.g.
// credit exhausted / rate limited mid-connection). Unlike response.failed, an
// error frame carries no `response` object; it must still stop the fold and be
// propagated downstream rather than block the read loop waiting for a terminal.
func isErrorEvent(t string) bool { return t == "error" }

// IsErrorType reports whether an event type is a bare upstream error frame.
// Exported so the WebSocket driver can break its read loop on error frames
// (which are not response.* terminals but still end the turn).
func IsErrorType(t string) bool { return isErrorEvent(t) }

// errorStatusFromEvent extracts an HTTP status code from a bare `error` frame,
// checking top-level `status` then nested `error.status`/`error.code`. Falls
// back to the round's transport status when >= 400, else 502.
func errorStatusFromEvent(event map[string]any, fallback int) int {
	if s := asInt(event["status"]); s >= 400 {
		return s
	}
	if errObj, ok := event["error"].(map[string]any); ok {
		if s := asInt(errObj["status"]); s >= 400 {
			return s
		}
		if s := asInt(errObj["code"]); s >= 400 {
			return s
		}
	}
	if fallback >= 400 {
		return fallback
	}
	return 502
}

func reasoningAsAny(items []map[string]any) []any {
	out := make([]any, 0, len(items))
	out = append(out, toAnySlice(items)...)
	return out
}

func toAnySlice(items []map[string]any) []any {
	out := make([]any, len(items))
	for i, it := range items {
		out[i] = it
	}
	return out
}

// flushEntryObjs rewrites a buffered (message | function_call) item's events
// for downstream emission (output_index/sequence_number) and returns them in
// order. Folded message output is compacted into one final text delta to avoid
// replaying a burst of many buffered upstream deltas after the fold decision.
func (st *foldState) flushEntryObjs(entry bufferEntry) []map[string]any {
	if entry.itype == "message" {
		if out, ok := st.compactMessageEntryObjs(entry); ok {
			return out
		}
	}

	out := make([]map[string]any, 0, len(entry.objs))
	for _, obj := range entry.objs {
		if _, ok := obj["output_index"]; ok {
			obj["output_index"] = st.dsOI
		}
		obj["sequence_number"] = st.seq.next()
		out = append(out, obj)
	}
	return out
}

func (st *foldState) compactMessageEntryObjs(entry bufferEntry) ([]map[string]any, bool) {
	text, contentIndex, ok := compactMessageText(entry)
	if !ok {
		return nil, false
	}

	itemID := compactMessageItemID(entry)
	out := make([]map[string]any, 0, 6)

	addedItem := compactMessageAddedItem(entry)
	added := map[string]any{
		"type":            "response.output_item.added",
		"output_index":    st.dsOI,
		"item":            addedItem,
		"sequence_number": st.seq.next(),
	}
	out = append(out, added)

	partAdded := map[string]any{
		"type":            "response.content_part.added",
		"output_index":    st.dsOI,
		"content_index":   contentIndex,
		"part":            map[string]any{"type": "output_text", "text": ""},
		"sequence_number": st.seq.next(),
	}
	if itemID != "" {
		partAdded["item_id"] = itemID
	}
	out = append(out, partAdded)

	delta := map[string]any{
		"type":            "response.output_text.delta",
		"output_index":    st.dsOI,
		"content_index":   contentIndex,
		"delta":           text,
		"sequence_number": st.seq.next(),
	}
	if itemID != "" {
		delta["item_id"] = itemID
	}
	out = append(out, delta)

	textDone := map[string]any{
		"type":            "response.output_text.done",
		"output_index":    st.dsOI,
		"content_index":   contentIndex,
		"text":            text,
		"sequence_number": st.seq.next(),
	}
	if itemID != "" {
		textDone["item_id"] = itemID
	}
	out = append(out, textDone)

	partDone := map[string]any{
		"type":            "response.content_part.done",
		"output_index":    st.dsOI,
		"content_index":   contentIndex,
		"part":            map[string]any{"type": "output_text", "text": text},
		"sequence_number": st.seq.next(),
	}
	if itemID != "" {
		partDone["item_id"] = itemID
	}
	out = append(out, partDone)

	doneItem := cloneMap(entry.item)
	if doneItem == nil {
		doneItem = map[string]any{"type": "message"}
	}
	done := map[string]any{
		"type":            "response.output_item.done",
		"output_index":    st.dsOI,
		"item":            doneItem,
		"sequence_number": st.seq.next(),
	}
	out = append(out, done)

	return out, true
}

func compactMessageText(entry bufferEntry) (string, int, bool) {
	if entry.item != nil {
		if content, ok := entry.item["content"].([]any); ok {
			textCount := 0
			text := ""
			contentIndex := 0
			for i, raw := range content {
				part, ok := raw.(map[string]any)
				if !ok || part["type"] != "output_text" {
					return "", 0, false
				}
				t, _ := part["text"].(string)
				text = t
				contentIndex = i
				textCount++
			}
			if textCount == 1 {
				return text, contentIndex, true
			}
		}
	}

	for i := len(entry.objs) - 1; i >= 0; i-- {
		obj := entry.objs[i]
		if obj["type"] != "response.output_text.done" {
			continue
		}
		text, ok := obj["text"].(string)
		if !ok {
			return "", 0, false
		}
		return text, asInt(obj["content_index"]), true
	}
	return "", 0, false
}

func compactMessageItemID(entry bufferEntry) string {
	if entry.item != nil {
		if id, ok := entry.item["id"].(string); ok && id != "" {
			return id
		}
	}
	for _, obj := range entry.objs {
		if itemID, ok := obj["item_id"].(string); ok && itemID != "" {
			return itemID
		}
		if item, ok := obj["item"].(map[string]any); ok {
			if id, ok := item["id"].(string); ok && id != "" {
				return id
			}
		}
	}
	return ""
}

func compactMessageAddedItem(entry bufferEntry) map[string]any {
	for _, obj := range entry.objs {
		if obj["type"] != "response.output_item.added" {
			continue
		}
		if item, ok := obj["item"].(map[string]any); ok {
			return cloneMap(item)
		}
	}

	item := cloneMap(entry.item)
	if item == nil {
		item = map[string]any{"type": "message"}
	}
	item["content"] = []any{}
	return item
}

func cloneMap(in map[string]any) map[string]any {
	if in == nil {
		return nil
	}
	return maps.Clone(in)
}

// agentUsage builds the usage as if the fold were ONE response, for the
// downstream agent:
//   - input / cached = round 1 (what the agent actually sent)
//   - reasoning = summed across rounds
//   - output = reasoning + final flushed round's non-reasoning part
//   - total = input + output
func (st *foldState) agentUsage(flushedFinal bool, finalRound *RoundUsage) map[string]any {
	inTok := 0
	var inputDetails map[string]any
	if st.firstUsage != nil {
		inTok = st.firstUsage.InputTokens
		inputDetails = map[string]any{"cached_tokens": st.firstUsage.CachedTokens}
		if st.firstUsage.CacheWriteTokens > 0 {
			inputDetails["cache_write_tokens"] = st.firstUsage.CacheWriteTokens
		}
	}
	reasoning := st.totalUsage.ReasoningTokens

	finalNonReason := 0
	if flushedFinal && finalRound != nil {
		finalNonReason = max(0, finalRound.OutputTokens-finalRound.ReasoningTokens)
	}
	outTok := reasoning + finalNonReason

	usage := map[string]any{
		"input_tokens":  inTok,
		"output_tokens": outTok,
		"total_tokens":  inTok + outTok,
		"output_tokens_details": map[string]any{
			"reasoning_tokens": reasoning,
		},
	}
	if inputDetails != nil {
		usage["input_tokens_details"] = inputDetails
	}
	return usage
}

// reconstructTerminal builds the final downstream terminal event: preserve
// round-1 fields as fallbacks, but let the terminal round's response identity
// win so the client's next previous_response_id chains to the real upstream
// response that produced the returned output.
func (st *foldState) reconstructTerminal(terminal map[string]any, status string, flushedFinal bool, stoppedReason string) map[string]any {
	tresp, _ := terminal["response"].(map[string]any)
	resp := map[string]any{}
	if st.baseResponse != nil {
		maps.Copy(resp, st.baseResponse)
	}
	if tresp != nil {
		maps.Copy(resp, tresp)
	}
	resp["output"] = st.finalOutput
	resp["usage"] = st.agentUsage(flushedFinal, st.lastRoundUsage)
	if status != "" {
		resp["status"] = status
	}
	if tresp != nil {
		if ind, ok := tresp["incomplete_details"]; ok {
			resp["incomplete_details"] = ind
		}
		if completedAt, ok := tresp["completed_at"]; ok {
			resp["completed_at"] = completedAt
		}
	}

	withProxyMetadata(resp, st.roundsInfo, stoppedReason, st.billedUsage())

	ttype, _ := terminal["type"].(string)
	if ttype == "" {
		ttype = "response.completed"
	}
	return map[string]any{
		"type":            ttype,
		"response":        resp,
		"sequence_number": st.seq.next(),
	}
}

// syntheticIncomplete emits a response.incomplete terminal when continuation is
// stopped by a guard or error.
func (st *foldState) syntheticIncomplete(reason string) map[string]any {
	resp := map[string]any{}
	if st.baseResponse != nil {
		maps.Copy(resp, st.baseResponse)
	}
	resp["output"] = st.finalOutput
	resp["usage"] = st.agentUsage(false, nil)
	resp["status"] = "incomplete"
	resp["incomplete_details"] = map[string]any{"reason": reason}
	withProxyMetadata(resp, st.roundsInfo, reason, st.billedUsage())
	return map[string]any{
		"type":            "response.incomplete",
		"response":        resp,
		"sequence_number": st.seq.next(),
	}
}

func (st *foldState) billedUsage() map[string]any {
	return map[string]any{
		"input_tokens":  st.totalUsage.InputTokens,
		"output_tokens": st.totalUsage.OutputTokens,
		"total_tokens":  st.totalUsage.TotalTokens,
		"input_tokens_details": map[string]any{
			"cached_tokens":      st.totalUsage.CachedTokens,
			"cache_write_tokens": st.totalUsage.CacheWriteTokens,
		},
		"output_tokens_details": map[string]any{
			"reasoning_tokens": st.totalUsage.ReasoningTokens,
		},
	}
}

func withProxyMetadata(resp map[string]any, rounds []map[string]any, stoppedReason string, billed map[string]any) {
	md, ok := resp["metadata"].(map[string]any)
	merged := map[string]any{}
	if ok {
		maps.Copy(merged, md)
	}
	merged["proxy_rounds"] = rounds
	merged["proxy_billed_usage"] = billed
	if stoppedReason != "" {
		merged["proxy_stopped_reason"] = stoppedReason
	}
	resp["metadata"] = merged
}

func orDefault(s, def string) string {
	if s == "" {
		return def
	}
	return s
}

func itoa(i int) string { return strconv.Itoa(i) }

// roundReasoningEffort extracts the `reasoning.effort` string from the base
// request body. Continuation rounds inherit the round-1 effort (the fold never
// changes it), so reading from BaseBody once per round suffices.
func roundReasoningEffort(baseBody map[string]any) string {
	if baseBody == nil {
		return ""
	}
	if r, ok := baseBody["reasoning"].(map[string]any); ok {
		if eff, ok := r["effort"].(string); ok {
			return eff
		}
	}
	return ""
}
