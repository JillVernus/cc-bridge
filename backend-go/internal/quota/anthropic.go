package quota

import (
	"net/http"
	"strconv"
	"strings"
	"time"
)

// SubscriptionWindows is the two-window usage shape — a short window and a long one, each with a
// used percentage and the instant it resets — under a name that says what it is rather than which
// vendor it was first written for.
//
// An alias rather than a new type, deliberately: Anthropic and Codex report the same two windows,
// and every reader of this data (the settings snapshot, the usage endpoint, the toolbar chip and
// its tooltip) already speaks CodexQuotaInfo's JSON. A parallel struct would have to keep the same
// field names to reuse any of them, and would then be free to drift out of step with them.
type SubscriptionWindows = CodexQuotaInfo

// Anthropic reports when a window resets but never how long it is, so the lengths are named here
// after the windows the headers themselves name: `-5h-` and `-7d-`.
const (
	anthropicPrimaryWindowMinutes   = 5 * 60
	anthropicSecondaryWindowMinutes = 7 * 24 * 60
)

// ParseAnthropicQuotaHeaders reads the unified rate-limit headers Anthropic returns on every
// Messages response into the shared two-window shape.
//
// Returns nil when the response carries none of them, which is a real case rather than a
// defensive one: a `/v1/messages/count_tokens` reply carries the organization and workspace but no
// rate-limit headers at all, and recording it as a snapshot would report both windows as empty.
func ParseAnthropicQuotaHeaders(headers http.Header) *SubscriptionWindows {
	if headers == nil {
		return nil
	}

	primaryUsed, hasPrimaryUsed := parseAnthropicUtilization(headers.Get("Anthropic-Ratelimit-Unified-5h-Utilization"))
	secondaryUsed, hasSecondaryUsed := parseAnthropicUtilization(headers.Get("Anthropic-Ratelimit-Unified-7d-Utilization"))
	primaryReset, hasPrimaryReset := parseAnthropicResetTimestamp(headers.Get("Anthropic-Ratelimit-Unified-5h-Reset"))
	secondaryReset, hasSecondaryReset := parseAnthropicResetTimestamp(headers.Get("Anthropic-Ratelimit-Unified-7d-Reset"))

	if !hasPrimaryUsed && !hasSecondaryUsed && !hasPrimaryReset && !hasSecondaryReset {
		return nil
	}

	info := &SubscriptionWindows{UpdatedAt: time.Now()}

	if hasPrimaryUsed {
		setCodexUsagePercent(&info.PrimaryUsedPercent, &info.PrimaryUsedPercentExact, primaryUsed)
	}
	if hasPrimaryReset {
		info.PrimaryResetAt = primaryReset
		info.PrimaryWindowMinutes = anthropicPrimaryWindowMinutes
	}
	if hasSecondaryUsed {
		setCodexUsagePercent(&info.SecondaryUsedPercent, &info.SecondaryUsedPercentExact, secondaryUsed)
	}
	if hasSecondaryReset {
		info.SecondaryResetAt = secondaryReset
		info.SecondaryWindowMinutes = anthropicSecondaryWindowMinutes
	}

	return info
}

// parseAnthropicUtilization converts a `0.55`-style utilization into the percentage the shared
// shape stores. Anthropic reports a fraction of the limit consumed where Codex reports a percent.
func parseAnthropicUtilization(value string) (float64, bool) {
	value = strings.TrimSpace(value)
	if value == "" {
		return 0, false
	}
	fraction, err := strconv.ParseFloat(value, 64)
	if err != nil {
		return 0, false
	}
	return clampCodexUsagePercent(fraction * 100), true
}

// parseAnthropicResetTimestamp reads a reset instant, which arrives as unix seconds.
func parseAnthropicResetTimestamp(value string) (time.Time, bool) {
	value = strings.TrimSpace(value)
	if value == "" {
		return time.Time{}, false
	}
	seconds, err := strconv.ParseInt(value, 10, 64)
	if err != nil || seconds <= 0 {
		return time.Time{}, false
	}
	return time.Unix(seconds, 0).UTC(), true
}
