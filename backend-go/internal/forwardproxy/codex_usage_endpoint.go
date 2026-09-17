package forwardproxy

import (
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/JillVernus/cc-bridge/internal/quota"
)

var errNoCodexResetCredits = errors.New("payload carries no rate limit reset credits")

// ChatGPT's quota endpoints, as called by the OAuth channel
// (handlers/oauth_quota_refresh.go:23) and, we expect, by Codex itself.
//
// These are the only source of banked rate-limit reset credits: the codex.rate_limits frame
// carries a `credits` block (the paid balance, a different thing) and the X-Codex-* headers
// carry none at all.
type codexUsageEndpointKind int

const (
	codexUsageEndpointNone codexUsageEndpointKind = iota
	codexUsageEndpointUsage
	codexUsageEndpointResetCredits
)

// maxCodexUsageEndpointBody caps what is buffered for parsing. These payloads are a few KB;
// anything larger is not a quota response and is dropped rather than accumulated.
const maxCodexUsageEndpointBody = 256 * 1024

// codexQuotaSourceUsageEndpoint marks a snapshot that came from a quota endpoint rather than
// from relayed model traffic.
const codexQuotaSourceUsageEndpoint = "usage-endpoint"

func (k codexUsageEndpointKind) String() string {
	switch k {
	case codexUsageEndpointUsage:
		return "usage"
	case codexUsageEndpointResetCredits:
		return "reset-credits"
	default:
		return "none"
	}
}

// detectCodexUsageEndpoint classifies an intercepted path.
//
// The `/consume` endpoint spends a banked reset, so it is explicitly excluded: this code only
// ever reads. Nothing here, and nothing that calls it, may request that path.
func detectCodexUsageEndpoint(path string) codexUsageEndpointKind {
	lower := strings.TrimRight(strings.ToLower(strings.TrimSpace(path)), "/")
	if !strings.Contains(lower, "/backend-api/") {
		return codexUsageEndpointNone
	}
	if strings.Contains(lower, "/consume") {
		return codexUsageEndpointNone
	}

	switch {
	case strings.HasSuffix(lower, "/usage"):
		return codexUsageEndpointUsage
	case strings.HasSuffix(lower, "/rate-limit-reset-credits"):
		return codexUsageEndpointResetCredits
	default:
		return codexUsageEndpointNone
	}
}

// observeCodexUsageEndpointResponse folds a quota endpoint's response into the account snapshot.
//
// Every observation is logged, because whether Codex calls these endpoints on its own was an
// open question when this landed: a quiet log means the passive path yields nothing and the
// refresh has to be driven by cc-bridge instead.
func (s *Server) observeCodexUsageEndpointResponse(
	kind codexUsageEndpointKind,
	requestHeader http.Header,
	hostOnly string,
	path string,
	statusCode int,
	body []byte,
) {
	if s == nil || kind == codexUsageEndpointNone {
		return
	}

	account, ok := codexAccountFromRequestHeaders(requestHeader)
	if !ok {
		log.Printf("[fwd-proxy] observed Codex %s endpoint %s (status %d) with no resolvable account",
			kind, path, statusCode)
		return
	}
	masked := maskCodexAccountID(account.AccountID)

	if statusCode != http.StatusOK {
		// A 401 here means the client's token died; there is nothing to merge and nothing to
		// fix from this side.
		log.Printf("[fwd-proxy] observed Codex %s endpoint %s for %s: status %d, ignored",
			kind, path, masked, statusCode)
		return
	}

	info, err := parseCodexUsageEndpointBody(kind, body)
	if err != nil {
		log.Printf("[fwd-proxy] observed Codex %s endpoint %s for %s: %d bytes, parse failed: %v",
			kind, path, masked, len(body), err)
		return
	}

	credits := "none"
	if info.RateLimitResetCredits != nil {
		credits = formatCodexResetCreditSummary(info.RateLimitResetCredits)
	}
	log.Printf("[fwd-proxy] observed Codex %s endpoint %s for %s: %d bytes, banked resets: %s",
		kind, path, masked, len(body), credits)

	// Banked resets with a count but no date cannot be told apart from a parser that is looking
	// under the wrong key, so name the keys the payload actually carries. Keys only: the values are
	// the reading itself and there is no reason to copy them into a log.
	if info.RateLimitResetCredits != nil && earliestCodexResetCreditExpiry(info.RateLimitResetCredits) == nil {
		log.Printf("[fwd-proxy] Codex %s endpoint reported banked resets with no expiry; payload keys: %s",
			kind, describeCodexPayloadKeys(body))
	}

	s.recordInterceptedCodexQuota(account, hostOnly, codexQuotaSourceUsageEndpoint, info)
}

func parseCodexUsageEndpointBody(kind codexUsageEndpointKind, body []byte) (*quota.CodexQuotaInfo, error) {
	if kind == codexUsageEndpointUsage {
		// The usage payload is the same shape the OAuth refresh already parses: windows, plan,
		// and rate_limit_reset_credits together.
		return quota.ParseCodexUsagePayload(body)
	}

	// The reset-credits endpoint reports only the credits, so the result carries nothing else
	// and relies on the snapshot merge to keep the windows already observed.
	credits, err := quota.ParseCodexRateLimitResetCreditsPayload(body)
	if err != nil {
		return nil, err
	}
	if credits == nil {
		return nil, errNoCodexResetCredits
	}
	return &quota.CodexQuotaInfo{RateLimitResetCredits: credits}, nil
}

func formatCodexResetCreditSummary(credits *quota.CodexRateLimitResetCreditsInfo) string {
	if credits == nil {
		return "none"
	}
	summary := strconv.Itoa(credits.AvailableCount)
	if credits.TotalEarnedCount > 0 {
		summary += "/" + strconv.Itoa(credits.TotalEarnedCount)
	}
	// ChatGPT usually dates each credit rather than the account, so the earliest per-credit expiry
	// stands in when there is no account-level one. Saying which of the two is missing is the point
	// of logging it: an expiry the UI cannot show is either absent upstream or lost in here.
	if expiry := earliestCodexResetCreditExpiry(credits); expiry != nil {
		summary += " expiring " + expiry.Format(time.RFC3339)
	} else {
		summary += " with no expiry reported"
	}
	if len(credits.Credits) > 0 {
		summary += " (" + strconv.Itoa(len(credits.Credits)) + " dated credits)"
	}
	return summary
}

// describeCodexPayloadKeys names the top-level keys of a JSON payload, plus those of the first
// entry of any array it holds, so an unrecognised field shape is visible without logging values.
func describeCodexPayloadKeys(body []byte) string {
	var root map[string]any
	if err := json.Unmarshal(body, &root); err != nil {
		return "unparseable"
	}
	if len(root) == 0 {
		return "none"
	}

	keys := make([]string, 0, len(root))
	for key, value := range root {
		if entries, ok := value.([]any); ok && len(entries) > 0 {
			if first, ok := entries[0].(map[string]any); ok {
				nested := make([]string, 0, len(first))
				for nestedKey := range first {
					nested = append(nested, nestedKey)
				}
				sort.Strings(nested)
				keys = append(keys, key+"[0]{"+strings.Join(nested, ",")+"}")
				continue
			}
		}
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return strings.Join(keys, ",")
}

// earliestCodexResetCreditExpiry returns the soonest expiry across the account-level value and the
// individual credits — the one you lose next.
func earliestCodexResetCreditExpiry(credits *quota.CodexRateLimitResetCreditsInfo) *time.Time {
	if credits == nil {
		return nil
	}
	earliest := credits.ExpiresAt
	for _, credit := range credits.Credits {
		if credit.ExpiresAt == nil {
			continue
		}
		if earliest == nil || credit.ExpiresAt.Before(*earliest) {
			earliest = credit.ExpiresAt
		}
	}
	return earliest
}
