package requestlog

import (
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Composite routing puts the composite channel's name in ChannelName and its target in
// ProviderName. Portal users must see neither, and must not see errors that name them.
func TestCompositeRoutedLogIsRedactedForScopedUser(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "request_logs_composite_scope.db")
	manager, err := NewManager(dbPath)
	if err != nil {
		t.Fatalf("failed to create manager: %v", err)
	}
	t.Cleanup(func() { _ = manager.Close() })

	userKey := int64(301)
	compositeName := "Codex Router"
	targetName := "Codex Upstream A"

	mustAddLog(t, manager, &RequestLog{
		Status:        StatusError,
		InitialTime:   time.Date(2026, 6, 14, 9, 0, 0, 0, time.UTC),
		Type:          "responses",
		ProviderName:  targetName,
		ChannelName:   compositeName,
		ChannelID:     4,
		Model:         "gpt-5.1-codex",
		HTTPStatus:    503,
		Endpoint:      "/v1/responses",
		Error:         "composite channel 'Codex Router' failover chain exhausted",
		UpstreamError: "Codex Upstream A returned 503",
		FailoverInfo:  "Codex Router -> Codex Upstream A",
		APIKeyID:      &userKey,
	})

	scoped := &RequestLogFilter{APIKeyIDs: []int64{userKey}, RedactChannel: true, Limit: 10}
	list, err := manager.GetRecent(scoped)
	if err != nil {
		t.Fatalf("GetRecent failed: %v", err)
	}
	if len(list.Requests) != 1 {
		t.Fatalf("scoped log count = %d, want 1", len(list.Requests))
	}

	record := list.Requests[0]
	assertNoCompositeDisclosure(t, "GetRecent", record, compositeName, targetName)
	if record.Model != "gpt-5.1-codex" {
		t.Fatalf("model = %q, want the authorized model preserved", record.Model)
	}

	detail, err := manager.GetByIDScoped(record.ID, scoped)
	if err != nil {
		t.Fatalf("GetByIDScoped failed: %v", err)
	}
	assertNoCompositeDisclosure(t, "GetByID", *detail, compositeName, targetName)

	// Live SSE payloads go through the same scope redaction.
	event := &LogEvent{
		Type: EventLogCreated,
		Data: LogCreatedPayload{
			ID:           record.ID,
			Type:         "responses",
			ProviderName: targetName,
			ChannelName:  compositeName,
			ChannelID:    4,
			Endpoint:     "/v1/responses",
			Model:        "gpt-5.1-codex",
		},
	}
	redactedEvent := RedactEventForScope(event, scoped)
	payload, ok := redactedEvent.Data.(LogCreatedPayload)
	if !ok {
		t.Fatalf("redacted SSE payload type = %T, want LogCreatedPayload", redactedEvent.Data)
	}
	if payload.ChannelName != "" || strings.Contains(payload.ProviderName, targetName) {
		t.Fatalf("SSE payload leaked composite routing: channel=%q provider=%q", payload.ChannelName, payload.ProviderName)
	}
	if payload.ChannelID != 0 {
		t.Fatalf("SSE payload leaked channel id %d", payload.ChannelID)
	}

	// Admin scope keeps the diagnostics useful.
	adminList, err := manager.GetRecent(&RequestLogFilter{Limit: 10})
	if err != nil {
		t.Fatalf("admin GetRecent failed: %v", err)
	}
	if len(adminList.Requests) != 1 {
		t.Fatalf("admin log count = %d, want 1", len(adminList.Requests))
	}
	if adminList.Requests[0].ChannelName != compositeName {
		t.Fatalf("admin channelName = %q, want %q", adminList.Requests[0].ChannelName, compositeName)
	}
	if adminList.Requests[0].ProviderName != targetName {
		t.Fatalf("admin providerName = %q, want %q", adminList.Requests[0].ProviderName, targetName)
	}
}

func assertNoCompositeDisclosure(t *testing.T, context string, record RequestLog, compositeName, targetName string) {
	t.Helper()

	if record.ChannelName != "" {
		t.Fatalf("%s: channelName = %q, want it redacted", context, record.ChannelName)
	}
	if record.ChannelID != 0 {
		t.Fatalf("%s: channelID = %d, want 0", context, record.ChannelID)
	}
	for field, value := range map[string]string{
		"providerName":  record.ProviderName,
		"error":         record.Error,
		"upstreamError": record.UpstreamError,
		"failoverInfo":  record.FailoverInfo,
	} {
		if strings.Contains(value, compositeName) {
			t.Fatalf("%s: %s = %q leaked the composite channel name", context, field, value)
		}
		if strings.Contains(value, targetName) {
			t.Fatalf("%s: %s = %q leaked the target channel name", context, field, value)
		}
	}
}
