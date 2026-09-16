package forwardproxy

import (
	"net/http"
	"strings"

	"github.com/JillVernus/cc-bridge/internal/auth/codex"
)

// maxInterceptedBearerLength bounds what is handed to the JWT decoder. Real ChatGPT access
// tokens are ~1.5KB; anything past this is not a credential we can read, so it is dropped
// rather than base64-decoded.
const maxInterceptedBearerLength = 8 * 1024

// interceptedCodexAccount identifies the ChatGPT subscription behind intercepted traffic, so
// captured requests and their quota snapshots can be attributed per account instead of being
// lumped under the single forwardProxyChannelUID.
type interceptedCodexAccount struct {
	AccountID string
	PlanType  string
	UserID    string
}

// codexAccountFromRequestHeaders derives the ChatGPT account behind an intercepted request.
//
// The bearer is preferred because it carries the plan type as well as the account; the
// Chatgpt-Account-Id header Codex sends alongside it is the fallback, covering credentials
// that are not JWTs at all.
//
// Claims are read without verifying the signature, deliberately: this labels traffic that is
// being relayed regardless, it authenticates nothing. The upstream remains the only authority
// on whether a token is valid, so a forged token can at worst mislabel a row for a request
// that upstream will reject anyway. The token itself is never returned, stored, or logged.
func codexAccountFromRequestHeaders(h http.Header) (interceptedCodexAccount, bool) {
	if h == nil {
		return interceptedCodexAccount{}, false
	}

	account := codexAccountFromBearer(h.Get("Authorization"))
	if account.AccountID == "" {
		account.AccountID = strings.TrimSpace(h.Get("Chatgpt-Account-Id"))
	}
	if account.AccountID == "" {
		return interceptedCodexAccount{}, false
	}
	return account, true
}

// codexAccountFromBearer reads the account claims out of an Authorization header value,
// returning the zero value for anything it cannot parse.
func codexAccountFromBearer(headerValue string) interceptedCodexAccount {
	token := strings.TrimSpace(headerValue)
	if token == "" || len(token) > maxInterceptedBearerLength {
		return interceptedCodexAccount{}
	}

	// Tolerate any casing of the scheme, and a bare token with no scheme at all.
	if idx := strings.IndexByte(token, ' '); idx > 0 {
		if !strings.EqualFold(token[:idx], "Bearer") {
			return interceptedCodexAccount{}
		}
		token = strings.TrimSpace(token[idx+1:])
	}

	claims, err := codex.ParseJWTClaims(token)
	if err != nil || claims == nil || claims.CodexAuthInfo == nil {
		return interceptedCodexAccount{}
	}

	return interceptedCodexAccount{
		AccountID: strings.TrimSpace(claims.CodexAuthInfo.ChatGPTAccountID),
		PlanType:  strings.TrimSpace(claims.CodexAuthInfo.ChatGPTPlanType),
		UserID:    strings.TrimSpace(claims.CodexAuthInfo.ChatGPTUserID),
	}
}
