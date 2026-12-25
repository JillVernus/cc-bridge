package utils

import (
	"math"
	"strings"
	"unicode/utf8"

	"github.com/tidwall/gjson"
)

// Token estimates price a delivered stream whose upstream never reported usage: it does not
// support stream usage, or the client left before the final event. They are rough on purpose and
// count only readable text, never images or encrypted reasoning.

// EstimateTokensFromRunes applies the common rule of thumb of four characters per token.
func EstimateTokensFromRunes(runeCount int) int {
	if runeCount <= 0 {
		return 0
	}
	return int(math.Ceil(float64(runeCount) / 4.0))
}

// requestTextKeys are the request fields, at any depth, whose strings the model reads as text.
var requestTextKeys = map[string]bool{
	"text": true, "content": true, "input": true, "instructions": true, "system": true, "prompt": true,
	"arguments": true, "output": true, "name": true, "description": true,
}

// deltaTextKeys are the fields of a streamed delta object that carry generated text.
var deltaTextKeys = map[string]bool{
	"text": true, "thinking": true, "partial_json": true, // Claude
	"content": true, "reasoning_content": true, "reasoning": true, "refusal": true, "arguments": true, "name": true, // Chat
}

// EstimateRequestTokens estimates the input tokens of a JSON request in any supported format.
func EstimateRequestTokens(body []byte) int {
	return EstimateTokensFromRunes(countTextRunes(gjson.ParseBytes(body), "", requestTextKeys))
}

// countTextRunes adds up the strings stored under textKeys. key is the field that holds value; an
// array passes its own key on to its elements.
func countTextRunes(value gjson.Result, key string, textKeys map[string]bool) int {
	if value.Type == gjson.String {
		if textKeys[key] {
			return utf8.RuneCountInString(value.String())
		}
		return 0
	}
	if !value.IsObject() && !value.IsArray() {
		return 0
	}
	isObject := value.IsObject()
	total := 0
	value.ForEach(func(name, child gjson.Result) bool {
		childKey := key
		if isObject {
			childKey = name.String()
		}
		total += countTextRunes(child, childKey, textKeys)
		return true
	})
	return total
}

// OutputEstimator counts the text of a stream as it is delivered.
type OutputEstimator struct {
	runes int
}

// ObserveSSE adds the deltas of every data line in an SSE chunk.
func (e *OutputEstimator) ObserveSSE(chunk string) {
	for _, line := range strings.Split(chunk, "\n") {
		if data, ok := strings.CutPrefix(line, "data:"); ok {
			e.ObserveEvent([]byte(strings.TrimSpace(data)))
		}
	}
}

// ObserveEvent adds the delta of one JSON event: a string in the Responses format, an object in
// the Claude format, or one object per choice in the Chat format.
func (e *OutputEstimator) ObserveEvent(payload []byte) {
	delta := gjson.GetBytes(payload, "delta")
	switch {
	case delta.Type == gjson.String:
		e.runes += utf8.RuneCountInString(delta.String())
	case delta.IsObject():
		e.runes += countTextRunes(delta, "", deltaTextKeys)
	default:
		gjson.GetBytes(payload, "choices").ForEach(func(_, choice gjson.Result) bool {
			e.runes += countTextRunes(choice.Get("delta"), "", deltaTextKeys)
			return true
		})
	}
}

// Tokens returns the estimate so far; zero means that no text was delivered.
func (e *OutputEstimator) Tokens() int {
	return EstimateTokensFromRunes(e.runes)
}

// IsBillableResponsesTerminal reports whether a Responses event ends a response and carries its
// usage. response.incomplete belongs here: a response cut off by max_output_tokens was generated
// and delivered like a completed one.
func IsBillableResponsesTerminal(eventType string) bool {
	switch strings.TrimSpace(eventType) {
	case "response.completed", "response.done", "response.incomplete":
		return true
	default:
		return false
	}
}
