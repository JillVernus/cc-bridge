package handlers

import (
	"encoding/json"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/tidwall/gjson"
)

// decisiveRequestKeys are the top-level fields the bridge authorizes or prices a request by while
// it forwards the client's own bytes.
var decisiveRequestKeys = []string{"type", "model", "service_tier", "speed"}

const ambiguousRequestMessage = "Request repeats a top-level field or spells it with different capitalization"

// hasAmbiguousRequestKeys reports whether a request names a decisive field twice or in another
// letter case. JSON parsers disagree on which one counts, so the value checked here could differ
// from the value the upstream acts on. Such a body is refused, because whichever value the bridge
// picked, the forwarded bytes would stay ambiguous.
func hasAmbiguousRequestKeys(payload []byte) bool {
	seen := make(map[string]bool, len(decisiveRequestKeys))
	ambiguous := false
	gjson.ParseBytes(payload).ForEach(func(key, _ gjson.Result) bool {
		name := key.String()
		for _, decisive := range decisiveRequestKeys {
			if strings.EqualFold(name, decisive) {
				ambiguous = name != decisive || seen[decisive]
				seen[decisive] = true
			}
		}
		return !ambiguous
	})
	return ambiguous
}

// rejectAmbiguousRequest answers 400 and returns true when the body must not be forwarded.
func rejectAmbiguousRequest(c *gin.Context, body []byte) bool {
	if !hasAmbiguousRequestKeys(body) {
		return false
	}
	c.JSON(http.StatusBadRequest, gin.H{"error": ambiguousRequestMessage, "code": "AMBIGUOUS_REQUEST"})
	return true
}

// rejectInvalidJSON answers 400 and returns true for a body that is not JSON. Converting it would
// fail later without an HTTP status, which channel health counts as a network error.
func rejectInvalidJSON(c *gin.Context, body []byte) bool {
	if json.Valid(body) {
		return false
	}
	c.JSON(http.StatusBadRequest, gin.H{"error": "Request body is not valid JSON", "code": "INVALID_JSON"})
	return true
}

// ambiguousFrameError is the WebSocket form of rejectAmbiguousRequest.
func ambiguousFrameError() []byte {
	return responsesWebSocketErrorFrame(false, http.StatusBadRequest, "ambiguous_request", ambiguousRequestMessage)
}
