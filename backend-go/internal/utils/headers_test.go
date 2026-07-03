package utils

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
)

func TestApplyHeaderStripRules_RemovesConfiguredWildcardHeaders(t *testing.T) {
	headers := http.Header{}
	headers.Set("CF-Connecting-IP", "203.0.113.10")
	headers.Set("Cf-Ray", "abc123")
	headers.Set("X-Forwarded-For", "198.51.100.8")
	headers.Set("X-Forwarded-Proto", "https")
	headers.Set("User-Agent", "TestClient/1.0")
	headers.Set("Content-Type", "application/json")

	policy := OutboundHeaderPolicy{
		Enabled: true,
		StripRules: []string{
			"Cf-*",
			"X-Forwarded-*",
		},
	}

	removed := ApplyHeaderStripRules(headers, policy)

	if got := removed["Cf-Connecting-Ip"]; got != "Cf-*" {
		t.Fatalf("expected Cf-Connecting-Ip matched by Cf-*, got %q", got)
	}
	if got := removed["Cf-Ray"]; got != "Cf-*" {
		t.Fatalf("expected Cf-Ray matched by Cf-*, got %q", got)
	}
	if got := removed["X-Forwarded-For"]; got != "X-Forwarded-*" {
		t.Fatalf("expected X-Forwarded-For matched by X-Forwarded-*, got %q", got)
	}
	if got := removed["X-Forwarded-Proto"]; got != "X-Forwarded-*" {
		t.Fatalf("expected X-Forwarded-Proto matched by X-Forwarded-*, got %q", got)
	}
	if headers.Get("Cf-Connecting-Ip") != "" {
		t.Fatalf("expected Cf-Connecting-Ip removed from outbound headers")
	}
	if headers.Get("Cf-Ray") != "" {
		t.Fatalf("expected Cf-Ray removed from outbound headers")
	}
	if headers.Get("X-Forwarded-For") != "" {
		t.Fatalf("expected X-Forwarded-For removed from outbound headers")
	}
	if headers.Get("X-Forwarded-Proto") != "" {
		t.Fatalf("expected X-Forwarded-Proto removed from outbound headers")
	}
	if got := headers.Get("User-Agent"); got != "TestClient/1.0" {
		t.Fatalf("expected User-Agent preserved, got %q", got)
	}
}

func TestMatchHeaderStripRules_IsCaseInsensitiveAndSupportsDisabledPolicy(t *testing.T) {
	headers := http.Header{}
	headers.Set("cf-worker", "worker-a")
	headers.Set("X-Forwarded-Host", "proxy.example.com")

	disabled := MatchHeaderStripRules(headers, OutboundHeaderPolicy{
		Enabled: false,
		StripRules: []string{
			"Cf-*",
			"X-Forwarded-*",
		},
	})
	if len(disabled) != 0 {
		t.Fatalf("expected disabled policy to match nothing, got %#v", disabled)
	}

	matched := MatchHeaderStripRules(headers, OutboundHeaderPolicy{
		Enabled: true,
		StripRules: []string{
			"cf-*",
			"x-forwarded-*",
		},
	})
	if got := matched["Cf-Worker"]; got != "cf-*" {
		t.Fatalf("expected canonicalized Cf-Worker match, got %q", got)
	}
	if got := matched["X-Forwarded-Host"]; got != "x-forwarded-*" {
		t.Fatalf("expected X-Forwarded-Host match, got %q", got)
	}
}

func TestPrepareUpstreamHeaders(t *testing.T) {
	gin.SetMode(gin.TestMode)

	tests := []struct {
		name        string
		headers     map[string]string
		targetHost  string
		wantHost    string
		shouldExist map[string]bool
	}{
		{
			name: "remove proxy-related headers",
			headers: map[string]string{
				"Content-Type":      "application/json",
				"x-proxy-key":       "secret",
				"X-Forwarded-Host":  "original.host",
				"X-Forwarded-Proto": "https",
			},
			targetHost: "upstream.api.com",
			wantHost:   "upstream.api.com",
			shouldExist: map[string]bool{
				"Content-Type":      true,
				"x-proxy-key":       false,
				"X-Forwarded-Host":  false,
				"X-Forwarded-Proto": false,
			},
		},
		{
			name: "keep other headers",
			headers: map[string]string{
				"Content-Type":  "application/json",
				"User-Agent":    "TestClient/1.0",
				"Accept":        "*/*",
				"Custom-Header": "custom-value",
			},
			targetHost: "api.example.com",
			wantHost:   "api.example.com",
			shouldExist: map[string]bool{
				"Content-Type":  true,
				"User-Agent":    true,
				"Accept":        true,
				"Custom-Header": true,
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req := httptest.NewRequest("POST", "/test", nil)
			for k, v := range tt.headers {
				req.Header.Set(k, v)
			}

			w := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(w)
			c.Request = req

			result := PrepareUpstreamHeaders(c, tt.targetHost)

			if result.Get("Host") != tt.wantHost {
				t.Errorf("Host = %v, want %v", result.Get("Host"), tt.wantHost)
			}

			for header, shouldExist := range tt.shouldExist {
				exists := result.Get(header) != ""
				if exists != shouldExist {
					t.Errorf("Header %s existence = %v, want %v", header, exists, shouldExist)
				}
			}
		})
	}
}

func TestSetAuthenticationHeader(t *testing.T) {
	tests := []struct {
		name              string
		apiKey            string
		wantXApiKey       string
		wantAuthorization string
	}{
		{
			name:              "official Claude-format key",
			apiKey:            "sk-ant-api03-1234567890",
			wantXApiKey:       "sk-ant-api03-1234567890",
			wantAuthorization: "",
		},
		{
			name:              "generic Bearer-format key",
			apiKey:            "sk-1234567890abcdef",
			wantXApiKey:       "",
			wantAuthorization: "Bearer sk-1234567890abcdef",
		},
		{
			name:              "other key format",
			apiKey:            "custom-key-format",
			wantXApiKey:       "",
			wantAuthorization: "Bearer custom-key-format",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			headers := http.Header{}
			SetAuthenticationHeader(headers, tt.apiKey)

			if tt.wantXApiKey != "" {
				if got := headers.Get("x-api-key"); got != tt.wantXApiKey {
					t.Errorf("x-api-key = %v, want %v", got, tt.wantXApiKey)
				}
				if headers.Get("Authorization") != "" {
					t.Errorf("Authorization should be empty, got %v", headers.Get("Authorization"))
				}
			} else {
				if got := headers.Get("Authorization"); got != tt.wantAuthorization {
					t.Errorf("Authorization = %v, want %v", got, tt.wantAuthorization)
				}
				if headers.Get("x-api-key") != "" {
					t.Errorf("x-api-key should be empty, got %v", headers.Get("x-api-key"))
				}
			}
		})
	}
}

func TestSetGeminiAuthenticationHeader(t *testing.T) {
	headers := http.Header{}
	apiKey := "AIzaSyABC123DEF456"

	SetGeminiAuthenticationHeader(headers, apiKey)

	if got := headers.Get("x-goog-api-key"); got != apiKey {
		t.Errorf("x-goog-api-key = %v, want %v", got, apiKey)
	}

	if headers.Get("authorization") != "" {
		t.Errorf("authorization should be empty, got %v", headers.Get("authorization"))
	}
	if headers.Get("x-api-key") != "" {
		t.Errorf("x-api-key should be empty, got %v", headers.Get("x-api-key"))
	}
}

func TestEnsureCompatibleUserAgent(t *testing.T) {
	tests := []struct {
		name            string
		serviceType     string
		initialUA       string
		expectedUA      string
		shouldBeChanged bool
	}{
		{
			name:            "Claude service - empty User-Agent",
			serviceType:     "claude",
			initialUA:       "",
			expectedUA:      "claude-cli/2.1.12 (external, cli)",
			shouldBeChanged: true,
		},
		{
			name:            "Claude service - non-Claude-CLI User-Agent",
			serviceType:     "claude",
			initialUA:       "Mozilla/5.0",
			expectedUA:      "claude-cli/2.1.12 (external, cli)",
			shouldBeChanged: true,
		},
		{
			name:            "Claude service - existing Claude-CLI User-Agent",
			serviceType:     "claude",
			initialUA:       "claude-cli/2.1.12 (external, cli)",
			expectedUA:      "claude-cli/2.1.12 (external, cli)",
			shouldBeChanged: false,
		},
		{
			name:            "non-Claude service - keep original User-Agent",
			serviceType:     "openai",
			initialUA:       "CustomClient/1.0",
			expectedUA:      "CustomClient/1.0",
			shouldBeChanged: false,
		},
		{
			name:            "Gemini service - keep original User-Agent",
			serviceType:     "gemini",
			initialUA:       "GeminiClient/2.0",
			expectedUA:      "GeminiClient/2.0",
			shouldBeChanged: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			headers := http.Header{}
			if tt.initialUA != "" {
				headers.Set("User-Agent", tt.initialUA)
			}

			EnsureCompatibleUserAgent(headers, tt.serviceType)

			got := headers.Get("User-Agent")
			if got != tt.expectedUA {
				t.Errorf("User-Agent = %v, want %v", got, tt.expectedUA)
			}
		})
	}
}
