package continuethinking

import "testing"

func TestExtractUsage_CacheWriteGPT56(t *testing.T) {
	event := map[string]any{
		"response": map[string]any{
			"model": "gpt-5.6-sol",
			"usage": map[string]any{
				"input_tokens": float64(100),
				"input_tokens_details": map[string]any{
					"cached_tokens":      float64(20),
					"cache_write_tokens": float64(30),
				},
			},
		},
	}

	usage, _, ok := extractUsage(event, "gpt-5.6")
	if !ok {
		t.Fatal("expected usage")
	}
	if usage.CacheWriteTokens != 30 {
		t.Fatalf("cache write tokens = %d, want 30", usage.CacheWriteTokens)
	}

	event["response"].(map[string]any)["model"] = "gpt-5.5"
	usage, _, ok = extractUsage(event, "gpt-5.6")
	if !ok {
		t.Fatal("expected usage for older response model")
	}
	if usage.CacheWriteTokens != 0 {
		t.Fatalf("cache write tokens = %d, want 0 when response model wins", usage.CacheWriteTokens)
	}
}

func TestFold_CacheWriteUsage(t *testing.T) {
	first := &RoundUsage{InputTokens: 100, CachedTokens: 20, CacheWriteTokens: 30}
	state := &foldState{
		firstUsage: first,
		totalUsage: totalUsage{
			InputTokens:      220,
			CachedTokens:     50,
			CacheWriteTokens: 70,
		},
	}

	agent := state.agentUsage(false, nil)
	details := agent["input_tokens_details"].(map[string]any)
	if details["cache_write_tokens"] != 30 {
		t.Fatalf("agent cache write tokens = %#v, want 30", details["cache_write_tokens"])
	}

	billed := state.billedUsage()
	billedDetails := billed["input_tokens_details"].(map[string]any)
	if billedDetails["cache_write_tokens"] != 70 {
		t.Fatalf("billed cache write tokens = %#v, want 70", billedDetails["cache_write_tokens"])
	}
}
