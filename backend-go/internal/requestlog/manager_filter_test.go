package requestlog

import (
	"path/filepath"
	"testing"
	"time"
)

func TestGetRecent_FilterByChannelMatchesChannelColumn(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "request_logs_filter.db")
	manager, err := NewManager(dbPath)
	if err != nil {
		t.Fatalf("failed to create manager: %v", err)
	}
	t.Cleanup(func() {
		_ = manager.Close()
	})

	base := time.Date(2026, 6, 13, 10, 0, 0, 0, time.UTC)
	mustAddLog(t, manager, &RequestLog{
		Status:       StatusCompleted,
		InitialTime:  base,
		Type:         "claude",
		ProviderName: "legacy-provider-a",
		Model:        "claude-sonnet-4",
		HTTPStatus:   200,
		Stream:       false,
		ChannelID:    1,
		ChannelName:  "messages-channel-a",
		Endpoint:     "/v1/messages",
	})
	mustAddLog(t, manager, &RequestLog{
		Status:       StatusCompleted,
		InitialTime:  base.Add(time.Second),
		Type:         "claude",
		ProviderName: "legacy-provider-b",
		Model:        "claude-sonnet-4",
		HTTPStatus:   200,
		Stream:       false,
		ChannelID:    2,
		ChannelName:  "messages-channel-b",
		Endpoint:     "/v1/messages",
	})

	recent, err := manager.GetRecent(&RequestLogFilter{
		Channel: "messages-channel-a",
		Limit:   10,
	})
	if err != nil {
		t.Fatalf("GetRecent failed: %v", err)
	}
	if recent.Total != 1 {
		t.Fatalf("filtered total = %d, want 1", recent.Total)
	}
	if len(recent.Requests) != 1 {
		t.Fatalf("filtered request count = %d, want 1", len(recent.Requests))
	}
	if got := recent.Requests[0].ChannelName; got != "messages-channel-a" {
		t.Fatalf("filtered channel = %q, want messages-channel-a", got)
	}
}

func TestGetRecent_APIKeyScopeFiltersIDsAndMasterRecords(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "request_logs_scope.db")
	manager, err := NewManager(dbPath)
	if err != nil {
		t.Fatalf("failed to create manager: %v", err)
	}
	t.Cleanup(func() {
		_ = manager.Close()
	})

	keyOne := int64(1)
	keyTwo := int64(2)
	master := int64(0)
	base := time.Date(2026, 6, 13, 11, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		id       string
		apiKeyID *int64
	}{
		{id: "key-one", apiKeyID: &keyOne},
		{id: "key-two", apiKeyID: &keyTwo},
		{id: "master", apiKeyID: &master},
		{id: "unknown", apiKeyID: nil},
	} {
		mustAddLog(t, manager, &RequestLog{
			ID:           tc.id,
			Status:       StatusCompleted,
			InitialTime:  base.Add(time.Duration(len(tc.id)) * time.Second),
			Type:         "claude",
			ProviderName: "messages-primary",
			Model:        "claude-sonnet-4",
			HTTPStatus:   200,
			ChannelID:    1,
			ChannelName:  "messages-primary",
			Endpoint:     "/v1/messages",
			APIKeyID:     tc.apiKeyID,
		})
	}

	recent, err := manager.GetRecent(&RequestLogFilter{
		APIKeyIDs:     []int64{keyOne},
		IncludeMaster: true,
		Limit:         10,
	})
	if err != nil {
		t.Fatalf("GetRecent failed: %v", err)
	}
	if recent.Total != 3 {
		t.Fatalf("scoped total = %d, want 3", recent.Total)
	}

	got := map[string]bool{}
	for _, req := range recent.Requests {
		got[req.ID] = true
	}
	for _, id := range []string{"key-one", "master", "unknown"} {
		if !got[id] {
			t.Fatalf("expected scoped results to include %s, got %#v", id, got)
		}
	}
	if got["key-two"] {
		t.Fatalf("did not expect key-two in scoped results: %#v", got)
	}
}

func TestGetByIDScoped_RejectsOutOfScopeRecord(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "request_logs_get_scoped.db")
	manager, err := NewManager(dbPath)
	if err != nil {
		t.Fatalf("failed to create manager: %v", err)
	}
	t.Cleanup(func() {
		_ = manager.Close()
	})

	keyOne := int64(1)
	keyTwo := int64(2)
	base := time.Date(2026, 6, 13, 12, 0, 0, 0, time.UTC)
	mustAddLog(t, manager, &RequestLog{
		ID:           "owned",
		Status:       StatusCompleted,
		InitialTime:  base,
		Type:         "claude",
		ProviderName: "messages-primary",
		Model:        "claude-sonnet-4",
		HTTPStatus:   200,
		ChannelID:    1,
		ChannelName:  "messages-primary",
		Endpoint:     "/v1/messages",
		APIKeyID:     &keyOne,
	})
	mustAddLog(t, manager, &RequestLog{
		ID:           "other",
		Status:       StatusCompleted,
		InitialTime:  base.Add(time.Second),
		Type:         "claude",
		ProviderName: "messages-secondary",
		Model:        "claude-sonnet-4",
		HTTPStatus:   200,
		ChannelID:    2,
		ChannelName:  "messages-secondary",
		Endpoint:     "/v1/messages",
		APIKeyID:     &keyTwo,
	})

	owned, err := manager.GetByIDScoped("owned", &RequestLogFilter{APIKeyIDs: []int64{keyOne}})
	if err != nil {
		t.Fatalf("GetByIDScoped owned failed: %v", err)
	}
	if owned == nil || owned.ID != "owned" {
		t.Fatalf("expected owned record, got %#v", owned)
	}

	other, err := manager.GetByIDScoped("other", &RequestLogFilter{APIKeyIDs: []int64{keyOne}})
	if err != nil {
		t.Fatalf("GetByIDScoped other failed: %v", err)
	}
	if other != nil {
		t.Fatalf("expected out-of-scope record to be hidden, got %#v", other)
	}
}
