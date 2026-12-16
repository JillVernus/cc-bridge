package utils

import (
	"bytes"
	"strings"
	"unicode/utf8"

	"github.com/tidwall/gjson"
)

const MaxReasoningEffortLen = 32

var (
	configurationUpdateMarker = []byte(`"configuration_update"`)
	turnMetadataKeyMarker     = []byte(`"x-codex-turn-metadata"`)
)

// NormalizeReasoningEffort trims, lowercases, and bounds a reasoning effort value for log storage
// on a valid UTF-8 rune boundary so PostgreSQL never rejects truncated multi-byte input.
func NormalizeReasoningEffort(effort string) string {
	effort = strings.ToLower(strings.TrimSpace(effort))
	if len(effort) <= MaxReasoningEffortLen {
		return effort
	}
	end := MaxReasoningEffortLen
	for end > 0 && !utf8.RuneStart(effort[end]) {
		end--
	}
	return effort[:end]
}

// ExtractResponsesReasoningEffort resolves the effective reasoning effort for an OpenAI/Codex
// Responses API request (HTTP body or WebSocket response.create frame).
//
// Resolution handles two Codex wire conventions beyond top-level `reasoning.effort`:
//  1. Mid-conversation effort switches keep top-level `reasoning.effort` frozen for prompt-cache
//     stability and append `{"type":"configuration_update","reasoning":{"effort":"..."}}` to `input[]`.
//  2. Persistent mode sends `"disabled"` on the wire while recording `"reasoning_effort":"persistent"`
//     in `client_metadata["x-codex-turn-metadata"]` (per-request) and `X-Codex-Turn-Metadata` (HTTP).
//
// Pass an empty turnMetadataHeader for WebSocket frames so stale connection-prewarm headers are
// never applied to later turns.
func ExtractResponsesReasoningEffort(body []byte, turnMetadataHeader string) string {
	if len(body) == 0 {
		if metaEffort := extractCodexTurnMetadataEffort(turnMetadataHeader); metaEffort == "persistent" {
			return "persistent"
		}
		return ""
	}

	wireEffort := NormalizeReasoningEffort(gjsonStringField(gjson.GetBytes(body, "reasoning.effort")))

	if bytes.Contains(body, configurationUpdateMarker) {
		if input := gjson.GetBytes(body, "input"); input.IsArray() {
			input.ForEach(func(_, item gjson.Result) bool {
				if gjsonStringField(item.Get("type")) == "configuration_update" {
					if updated := NormalizeReasoningEffort(gjsonStringField(item.Get("reasoning.effort"))); updated != "" {
						wireEffort = updated
					}
				}
				return true
			})
		}
	}

	turnMetaEffort := ""
	hasBodyTurnMeta := false
	if bytes.Contains(body, turnMetadataKeyMarker) {
		metaRes := gjson.GetBytes(body, "client_metadata.x-codex-turn-metadata")
		switch metaRes.Type {
		case gjson.String:
			if trimmed := strings.TrimSpace(metaRes.String()); trimmed != "" {
				hasBodyTurnMeta = true
				turnMetaEffort = extractCodexTurnMetadataEffort(trimmed)
			}
		case gjson.JSON:
			if metaRes.IsObject() {
				hasBodyTurnMeta = true
				turnMetaEffort = NormalizeReasoningEffort(gjsonStringField(metaRes.Get("reasoning_effort")))
			}
		}
	}
	if !hasBodyTurnMeta && turnMetadataHeader != "" {
		turnMetaEffort = extractCodexTurnMetadataEffort(turnMetadataHeader)
	}

	return resolveResponsesReasoningEffort(wireEffort, turnMetaEffort)
}

// ExtractResponsesReasoningEffortFromMap mirrors ExtractResponsesReasoningEffort for already-decoded
// Responses request maps (e.g. continue-thinking base bodies).
func ExtractResponsesReasoningEffortFromMap(baseBody map[string]any) string {
	if baseBody == nil {
		return ""
	}

	wireEffort := ""
	if r, ok := baseBody["reasoning"].(map[string]any); ok {
		if eff, ok := r["effort"].(string); ok {
			wireEffort = NormalizeReasoningEffort(eff)
		}
	}

	if items, ok := baseBody["input"].([]any); ok {
		for _, rawItem := range items {
			item, ok := rawItem.(map[string]any)
			if !ok {
				continue
			}
			if itemType, _ := item["type"].(string); itemType != "configuration_update" {
				continue
			}
			if r, ok := item["reasoning"].(map[string]any); ok {
				if eff, ok := r["effort"].(string); ok {
					if updated := NormalizeReasoningEffort(eff); updated != "" {
						wireEffort = updated
					}
				}
			}
		}
	}

	turnMetaEffort := ""
	if cm, ok := baseBody["client_metadata"].(map[string]any); ok {
		switch metaVal := cm["x-codex-turn-metadata"].(type) {
		case string:
			if trimmed := strings.TrimSpace(metaVal); trimmed != "" {
				turnMetaEffort = extractCodexTurnMetadataEffort(trimmed)
			}
		case map[string]any:
			if eff, ok := metaVal["reasoning_effort"].(string); ok {
				turnMetaEffort = NormalizeReasoningEffort(eff)
			}
		}
	}

	return resolveResponsesReasoningEffort(wireEffort, turnMetaEffort)
}

func gjsonStringField(res gjson.Result) string {
	if res.Type != gjson.String {
		return ""
	}
	return res.String()
}

func extractCodexTurnMetadataEffort(metaJSON string) string {
	metaJSON = strings.TrimSpace(metaJSON)
	if metaJSON == "" {
		return ""
	}
	return NormalizeReasoningEffort(gjsonStringField(gjson.Get(metaJSON, "reasoning_effort")))
}

func resolveResponsesReasoningEffort(wireEffort, turnMetaEffort string) string {
	if turnMetaEffort == "persistent" && (wireEffort == "" || wireEffort == "disabled" || wireEffort == "persistent") {
		return "persistent"
	}
	return wireEffort
}
