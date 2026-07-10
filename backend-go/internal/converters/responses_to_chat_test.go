package converters

import (
	"testing"

	"github.com/tidwall/gjson"
)

func TestConvertResponsesToOpenAIChatRequest_PreservesGPT56Efforts(t *testing.T) {
	for _, effort := range []string{"max", "ultra"} {
		in := []byte(`{"model":"gpt-5.6","input":"hi","reasoning":{"effort":"` + effort + `"}}`)
		out := ConvertResponsesToOpenAIChatRequest("gpt-5.6", in, false)
		if got := gjson.GetBytes(out, "reasoning_effort").String(); got != effort {
			t.Fatalf("reasoning_effort = %q, want %q", got, effort)
		}
	}
}
