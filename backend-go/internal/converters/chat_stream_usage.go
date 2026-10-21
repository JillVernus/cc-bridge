package converters

import "sync"

// ChatStreamUsage collects token usage observed while converting an upstream
// stream into Chat Completions chunks.
//
// Billing must not depend on whether the client asked for a usage chunk: a
// client that omits stream_options.include_usage still consumes tokens. The
// stream converters therefore fill this collector from the upstream events
// regardless of includeUsage, and the handler prices from it. includeUsage only
// decides whether a usage chunk is written to the client.
//
// The zero value is ready to use, and a nil *ChatStreamUsage is a valid no-op
// collector so callers that do not care about usage can pass nil.
type ChatStreamUsage struct {
	mu sync.Mutex

	snapshot ChatStreamUsageSnapshot
}

// ChatStreamUsageSnapshot is a point-in-time copy of a ChatStreamUsage.
type ChatStreamUsageSnapshot struct {
	InputTokens              int
	OutputTokens             int
	CacheReadInputTokens     int
	CacheCreationInputTokens int
	// Seen reports whether any upstream event carried usage at all, so callers
	// can tell "no usage" apart from "usage was zero".
	Seen bool
}

// Set replaces the collected usage.
//
// The stream converters already have to keep these totals to build the
// client-visible usage chunk, so they own the accumulation rules and publish the
// result here instead of the collector re-deriving them.
func (u *ChatStreamUsage) Set(inputTokens, outputTokens, cacheReadInputTokens, cacheCreationInputTokens int, seen bool) {
	if u == nil {
		return
	}
	u.mu.Lock()
	defer u.mu.Unlock()

	u.snapshot = ChatStreamUsageSnapshot{
		InputTokens:              inputTokens,
		OutputTokens:             outputTokens,
		CacheReadInputTokens:     cacheReadInputTokens,
		CacheCreationInputTokens: cacheCreationInputTokens,
		Seen:                     seen,
	}
}

// Snapshot returns a copy of the collected usage.
func (u *ChatStreamUsage) Snapshot() ChatStreamUsageSnapshot {
	if u == nil {
		return ChatStreamUsageSnapshot{}
	}
	u.mu.Lock()
	defer u.mu.Unlock()

	return u.snapshot
}
