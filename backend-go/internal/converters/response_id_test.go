package converters

import (
	"strings"
	"testing"
)

// TestGenerateResponseIDIsUnique guards the fix for `resp_0`: every response id
// used to be identical, and the id is also the session key for
// previous_response_id, so a repeat made one client's request resolve to another
// client's session history.
func TestGenerateResponseIDIsUnique(t *testing.T) {
	const calls = 500

	seen := make(map[string]struct{}, calls)
	for i := 0; i < calls; i++ {
		id := generateResponseID()
		if !strings.HasPrefix(id, "resp_") {
			t.Fatalf("id %q does not have the resp_ prefix", id)
		}
		if _, dup := seen[id]; dup {
			t.Fatalf("duplicate id %q after %d calls", id, i)
		}
		seen[id] = struct{}{}
	}
}

// TestConvertersReturnUniqueResponseIDs checks that every converter that builds
// a ResponsesResponse mints its own id rather than reusing a constant.
func TestConvertersReturnUniqueResponseIDs(t *testing.T) {
	// Each converter only reads the fields it needs; empty input still produces a
	// response with an ID, which is all this test is about.
	cases := []struct {
		name    string
		convert func() (string, error)
	}{
		{
			name: "ClaudeResponseToResponses",
			convert: func() (string, error) {
				resp, err := ClaudeResponseToResponses(map[string]interface{}{}, "sess")
				if err != nil {
					return "", err
				}
				return resp.ID, nil
			},
		},
		{
			name: "OpenAIChatResponseToResponses",
			convert: func() (string, error) {
				resp, err := OpenAIChatResponseToResponses(map[string]interface{}{}, "sess")
				if err != nil {
					return "", err
				}
				return resp.ID, nil
			},
		},
		{
			name: "OpenAICompletionsResponseToResponses",
			convert: func() (string, error) {
				resp, err := OpenAICompletionsResponseToResponses(map[string]interface{}{}, "sess")
				if err != nil {
					return "", err
				}
				return resp.ID, nil
			},
		},
		{
			name: "GeminiResponseToResponses",
			convert: func() (string, error) {
				resp, err := GeminiResponseToResponses(map[string]interface{}{}, "sess")
				if err != nil {
					return "", err
				}
				return resp.ID, nil
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			first, err := tc.convert()
			if err != nil {
				t.Fatalf("first call: %v", err)
			}
			second, err := tc.convert()
			if err != nil {
				t.Fatalf("second call: %v", err)
			}

			if first == "" || second == "" {
				t.Fatalf("empty id: first=%q second=%q", first, second)
			}
			if first != second {
				return // good: two distinct ids
			}
			t.Fatalf("two calls on the same input produced the same id %q", first)
		})
	}
}
