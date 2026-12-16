package converters

import (
	"testing"

	"github.com/tidwall/gjson"
)

func TestConvertResponsesToOpenAIChatRequest_PreservesGPT56Efforts(t *testing.T) {
	for _, effort := range []string{"max", "ultra", "persistent"} {
		in := []byte(`{"model":"gpt-5.6","input":"hi","reasoning":{"effort":"` + effort + `"}}`)
		out := ConvertResponsesToOpenAIChatRequest("gpt-5.6", in, false)
		if got := gjson.GetBytes(out, "reasoning_effort").String(); got != effort {
			t.Fatalf("reasoning_effort = %q, want %q", got, effort)
		}
	}

	// Codex persistent mode sends wire "disabled" alongside x-codex-turn-metadata reasoning_effort="persistent".
	codexPersistent := []byte(`{"model":"gpt-6.3-astra","input":"hi","reasoning":{"effort":"disabled","context":"all_turns"},"client_metadata":{"x-codex-turn-metadata":"{\"reasoning_effort\":\"persistent\"}"}}`)
	out := ConvertResponsesToOpenAIChatRequest("gpt-6.3-astra", codexPersistent, false)
	if got := gjson.GetBytes(out, "reasoning_effort").String(); got != "persistent" {
		t.Fatalf("codex persistent reasoning_effort = %q, want persistent", got)
	}
}
