package forwardproxy

import "testing"

func TestIsAIEndpointCoversCodexChatGPTPaths(t *testing.T) {
	tests := []struct {
		name string
		path string
		want bool
	}{
		{name: "codex chatgpt responses", path: "/backend-api/codex/responses", want: true},
		{name: "codex chatgpt responses mixed case", path: "/Backend-API/Codex/Responses", want: true},
		{name: "openai responses", path: "/v1/responses", want: true},
		{name: "claude messages", path: "/v1/messages", want: true},
		{name: "chat completions", path: "/v1/chat/completions", want: true},
		{name: "embeddings", path: "/v1/embeddings", want: true},
		{name: "legacy completions", path: "/v1/completions", want: true},
		{name: "gemini generateContent", path: "/v1beta/models/gemini-2.5-pro:generateContent", want: true},
		{name: "health", path: "/health", want: false},
		{name: "anthropic mcp servers", path: "/v1/mcp_servers", want: false},
		{name: "static asset", path: "/assets/app.js", want: false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := isAIEndpoint(tt.path); got != tt.want {
				t.Errorf("isAIEndpoint(%q) = %v, want %v", tt.path, got, tt.want)
			}
		})
	}
}

// The capture gate and the log classifier drifted once already: the gate matched only
// "/v1/responses" while detectInterceptedRequestKind matched "/responses", so Codex's ChatGPT
// endpoint was classified as "responses" yet never captured. Anything the classifier can name
// must be capturable.
func TestIsAIEndpointMatchesClassifier(t *testing.T) {
	paths := []string{
		"/backend-api/codex/responses",
		"/v1/responses",
		"/v1/messages",
		"/v1/complete",
		"/v1/chat/completions",
		"/v1beta/models/gemini-2.5-pro:streamGenerateContent",
		"/v1/gemini/models/gemini-2.5-flash",
		"/health",
		"/v1/mcp_servers",
	}

	for _, path := range paths {
		t.Run(path, func(t *testing.T) {
			classified := detectInterceptedRequestKind(path).logType != forwardProxyLogType
			if classified && !isAIEndpoint(path) {
				t.Errorf("detectInterceptedRequestKind(%q) classifies the path but isAIEndpoint gates it out", path)
			}
		})
	}
}
