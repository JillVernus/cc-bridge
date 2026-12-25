package utils

import (
	"net/http"
	"sort"
	"strings"

	"github.com/gin-gonic/gin"
)

type OutboundHeaderPolicy struct {
	Enabled     bool     `json:"enabled"`
	StripRules  []string `json:"stripRules,omitempty"`
	Initialized bool     `json:"initialized,omitempty"`
}

func DefaultOutboundHeaderPolicy() OutboundHeaderPolicy {
	return OutboundHeaderPolicy{
		Enabled:     true,
		StripRules:  []string{"Cf-*", "X-Forwarded-*"},
		Initialized: true,
	}
}

func MatchHeaderStripRules(headers http.Header, policy OutboundHeaderPolicy) map[string]string {
	if !policy.Enabled || len(headers) == 0 || len(policy.StripRules) == 0 {
		return map[string]string{}
	}

	type compiledRule struct {
		raw      string
		needle   string
		isPrefix bool
	}

	rules := make([]compiledRule, 0, len(policy.StripRules))
	for _, rule := range policy.StripRules {
		trimmed := strings.TrimSpace(rule)
		if trimmed == "" {
			continue
		}
		needle := strings.ToLower(trimmed)
		compiled := compiledRule{raw: trimmed, needle: needle}
		if strings.HasSuffix(needle, "*") {
			compiled.isPrefix = true
			compiled.needle = strings.TrimSuffix(needle, "*")
		}
		rules = append(rules, compiled)
	}
	if len(rules) == 0 {
		return map[string]string{}
	}

	matched := make(map[string]string)
	keys := make([]string, 0, len(headers))
	for key := range headers {
		keys = append(keys, key)
	}
	sort.Strings(keys)

	for _, key := range keys {
		lowerKey := strings.ToLower(key)
		for _, rule := range rules {
			if rule.isPrefix {
				if strings.HasPrefix(lowerKey, rule.needle) {
					matched[key] = rule.raw
					break
				}
				continue
			}
			if lowerKey == rule.needle {
				matched[key] = rule.raw
				break
			}
		}
	}

	return matched
}

func ApplyHeaderStripRules(headers http.Header, policy OutboundHeaderPolicy) map[string]string {
	matched := MatchHeaderStripRules(headers, policy)
	for key := range matched {
		headers.Del(key)
	}
	return matched
}

func PrepareUpstreamHeaders(c *gin.Context, targetHost string) http.Header {
	headers := c.Request.Header.Clone()

	headers.Set("Host", targetHost)

	headers.Del("x-proxy-key")
	headers.Del("Cookie") // may hold the visitor's portal session
	headers.Del("X-Forwarded-Host")
	headers.Del("X-Forwarded-Proto")

	headers.Del("Accept-Encoding")

	return headers
}

func PrepareMinimalHeaders(targetHost string) http.Header {
	headers := http.Header{}

	headers.Set("Host", targetHost)
	headers.Set("Content-Type", "application/json")

	return headers
}

func SetAuthenticationHeader(headers http.Header, apiKey string) {
	headers.Del("authorization")
	headers.Del("x-api-key")
	headers.Del("x-goog-api-key")

	if strings.HasPrefix(apiKey, "sk-ant-") {
		headers.Set("x-api-key", apiKey)
	} else {
		headers.Set("Authorization", "Bearer "+apiKey)
	}
}

func SetGeminiAuthenticationHeader(headers http.Header, apiKey string) {
	headers.Del("authorization")
	headers.Del("x-api-key")
	headers.Set("x-goog-api-key", apiKey)
}

func EnsureCompatibleUserAgent(headers http.Header, serviceType string) {
	userAgent := headers.Get("User-Agent")

	if serviceType == "claude" {
		if userAgent == "" || !strings.HasPrefix(strings.ToLower(userAgent), "claude-cli") {
			headers.Set("User-Agent", "claude-cli/2.1.12 (external, cli)")
		}
	}
}

func ForwardResponseHeaders(upstreamHeaders http.Header, clientWriter http.ResponseWriter) {
	skipHeaders := map[string]bool{
		"transfer-encoding": true,
		"content-length":    true,
		"connection":        true,
		"content-encoding":  true,
		"set-cookie":        true, // would be stored for the portal's origin
	}

	for key, values := range upstreamHeaders {
		lowerKey := strings.ToLower(key)

		if skipHeaders[lowerKey] {
			continue
		}

		for _, value := range values {
			clientWriter.Header().Add(key, value)
		}
	}
}
