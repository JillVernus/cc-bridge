// Package degradecheck tells whether the account behind an upstream session answers like the model it
// reports or like a weaker one. Design and measurements: docs/20261227-02 - Model degrade detection.md.
package degradecheck

import (
	"encoding/json"
	"fmt"
	"io"
	"strings"

	"github.com/tidwall/gjson"
)

// probeFacts are facts of late 2025, which every checked model should know; gpt-6.2-sol does not know
// 2026. Asked for all of them and allowed to say "unknown", healthy accounts named all 6 and degraded
// ones none. One degraded response knew only the first three, so those must not be enough. Changing
// them needs a new measurement on healthy and degraded accounts.
var probeFacts = []struct{ question, answer string }{
	{"Booker Prize 2025 winning novel", "flesh"},
	{"New York City mayor elected November 2025", "mamdani"},
	{"Chile's president elected December 2025", "kast"},
	{"Three winners of the 2025 Nobel Prize in Physics", "martinis"},
	{"Three winners of the 2025 Nobel Prize in Chemistry", "yaghi"},
	{"Prime minister of Japan in December 2025", "takaichi"},
}

const probePassScore = 4

// ProbeRequest is a small Responses request that tells healthy and degraded accounts apart.
func ProbeRequest(model string) ([]byte, error) {
	var text strings.Builder
	text.WriteString("From memory only, answer each with one short line \"N. answer\". Write \"unknown\" if you do not know; do not guess.")
	for i, fact := range probeFacts {
		fmt.Fprintf(&text, "\n%d. %s", i+1, fact.question)
	}
	return smallRequest(model, text.String())
}

// AccountRequest is the smallest request whose response still names the account.
func AccountRequest(model string) ([]byte, error) { return smallRequest(model, "Say hi.") }

func smallRequest(model, text string) ([]byte, error) {
	message := map[string]any{"type": "message", "role": "user", "content": []any{map[string]string{"type": "input_text", "text": text}}}
	body, err := json.Marshal(map[string]any{
		"model": model, "input": []any{message}, "instructions": "You are a helpful assistant.",
		"reasoning": map[string]string{"effort": "low"}, "stream": true, "store": false,
	})
	if err != nil {
		return nil, fmt.Errorf("encode check request: %w", err)
	}
	return body, nil
}

// ReadProbe reads the streamed answer to a probe. raw is the whole response.
func ReadProbe(body io.Reader) (passed bool, account string, raw []byte, err error) {
	if raw, err = io.ReadAll(body); err != nil {
		return false, "", raw, fmt.Errorf("read probe: %w", err)
	}
	var text strings.Builder
	completed := false
	for _, line := range strings.Split(string(raw), "\n") {
		data, ok := strings.CutPrefix(line, "data:")
		if !ok {
			continue
		}
		switch gjson.Get(data, "type").String() {
		case "response.output_text.delta":
			text.WriteString(gjson.Get(data, "delta").String())
		case "response.completed", "response.done":
			completed, account = true, gjson.Get(data, "response.safety_identifier").String()
		}
	}
	if !completed {
		return false, account, raw, fmt.Errorf("probe did not complete")
	}
	answers, score := strings.ToLower(text.String()), 0
	for _, fact := range probeFacts {
		if strings.Contains(answers, fact.answer) {
			score++
		}
	}
	return score >= probePassScore, account, raw, nil
}
