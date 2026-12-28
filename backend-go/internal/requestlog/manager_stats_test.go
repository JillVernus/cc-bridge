package requestlog

import (
	"encoding/json"
	"math"
	"path/filepath"
	"slices"
	"testing"
	"time"
)

func TestGetStats_IncludesAverageTPSPerSummaryGroup(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "request_logs_stats.db")
	manager, err := NewManager(dbPath)
	if err != nil {
		t.Fatalf("failed to create manager: %v", err)
	}
	t.Cleanup(func() {
		_ = manager.Close()
	})

	apiKeyID := int64(7)
	base := time.Date(2026, 6, 13, 12, 0, 0, 0, time.UTC)
	records := []*RequestLog{
		{
			Status:       StatusCompleted,
			InitialTime:  base,
			Type:         "claude",
			ProviderName: "channel-a",
			Model:        "model-a",
			OutputTokens: 100,
			DurationMs:   10000,
			HTTPStatus:   200,
			ChannelID:    1,
			ChannelName:  "channel-a",
			Endpoint:     "/v1/messages",
			ClientID:     "client-a",
			SessionID:    "session-a",
			APIKeyID:     &apiKeyID,
		},
		{
			Status:       StatusCompleted,
			InitialTime:  base.Add(time.Second),
			Type:         "claude",
			ProviderName: "channel-a",
			Model:        "model-a",
			OutputTokens: 10,
			DurationMs:   100,
			HTTPStatus:   200,
			ChannelID:    1,
			ChannelName:  "channel-a",
			Endpoint:     "/v1/messages",
			ClientID:     "client-a",
			SessionID:    "session-a",
			APIKeyID:     &apiKeyID,
		},
		{
			Status:       StatusCompleted,
			InitialTime:  base.Add(2 * time.Second),
			Type:         "claude",
			ProviderName: "channel-a",
			Model:        "model-a",
			OutputTokens: 999,
			DurationMs:   0,
			HTTPStatus:   200,
			ChannelID:    1,
			ChannelName:  "channel-a",
			Endpoint:     "/v1/messages",
			ClientID:     "client-a",
			SessionID:    "session-a",
			APIKeyID:     &apiKeyID,
		},
	}
	for _, record := range records {
		mustAddLog(t, manager, record)
	}

	stats, err := manager.GetStats(&RequestLogFilter{})
	if err != nil {
		t.Fatalf("GetStats failed: %v", err)
	}

	payload, err := json.Marshal(stats)
	if err != nil {
		t.Fatalf("marshal stats failed: %v", err)
	}
	var decoded struct {
		AvgTPS            float64                       `json:"avgTps"`
		AvgTPSSampleCount int64                         `json:"avgTpsSampleCount"`
		ByProvider        map[string]map[string]float64 `json:"byProvider"`
		ByModel           map[string]map[string]float64 `json:"byModel"`
		ByClient          map[string]map[string]float64 `json:"byClient"`
		BySession         map[string]map[string]float64 `json:"bySession"`
		ByAPIKey          map[string]map[string]float64 `json:"byApiKey"`
	}
	if err := json.Unmarshal(payload, &decoded); err != nil {
		t.Fatalf("unmarshal stats failed: %v", err)
	}

	wantAvgTPS := 55.0
	if math.Abs(decoded.AvgTPS-wantAvgTPS) > 0.0001 {
		t.Fatalf("avgTps = %v, want %v", decoded.AvgTPS, wantAvgTPS)
	}
	if decoded.AvgTPSSampleCount != 2 {
		t.Fatalf("avgTpsSampleCount = %d, want 2", decoded.AvgTPSSampleCount)
	}

	assertAvgTPS := func(name string, group map[string]map[string]float64, key string) {
		t.Helper()
		got, ok := group[key]["avgTps"]
		if !ok {
			t.Fatalf("%s[%q] missing avgTps in JSON payload: %#v", name, key, group[key])
		}
		if math.Abs(got-wantAvgTPS) > 0.0001 {
			t.Fatalf("%s[%q].avgTps = %v, want %v", name, key, got, wantAvgTPS)
		}
	}

	assertAvgTPS("byProvider", decoded.ByProvider, "channel-a")
	assertAvgTPS("byModel", decoded.ByModel, "model-a")
	assertAvgTPS("byClient", decoded.ByClient, "client-a")
	assertAvgTPS("bySession", decoded.BySession, "session-a")
	assertAvgTPS("byApiKey", decoded.ByAPIKey, "7")
}

func TestGetStats_RedactedScopeOmitsProviderBreakdownAndScopesAPIKeys(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "request_logs_stats_scope.db")
	manager, err := NewManager(dbPath)
	if err != nil {
		t.Fatalf("failed to create manager: %v", err)
	}
	t.Cleanup(func() {
		_ = manager.Close()
	})

	userKey := int64(101)
	otherKey := int64(202)
	base := time.Date(2026, 6, 13, 12, 0, 0, 0, time.UTC)
	mustAddLog(t, manager, &RequestLog{
		Status:       StatusCompleted,
		InitialTime:  base,
		Type:         "claude",
		ProviderName: "secret-user-channel",
		Model:        "model-a",
		HTTPStatus:   200,
		ChannelID:    1,
		ChannelName:  "secret-user-channel",
		Endpoint:     "/v1/messages",
		APIKeyID:     &userKey,
	})
	mustAddLog(t, manager, &RequestLog{
		Status:       StatusCompleted,
		InitialTime:  base.Add(time.Second),
		Type:         "claude",
		ProviderName: "secret-other-channel",
		Model:        "model-b",
		HTTPStatus:   200,
		ChannelID:    2,
		ChannelName:  "secret-other-channel",
		Endpoint:     "/v1/messages",
		APIKeyID:     &otherKey,
	})

	stats, err := manager.GetStats(&RequestLogFilter{
		APIKeyIDs:     []int64{userKey},
		RedactChannel: true,
	})
	if err != nil {
		t.Fatalf("GetStats failed: %v", err)
	}
	if stats.TotalRequests != 1 {
		t.Fatalf("TotalRequests = %d, want 1", stats.TotalRequests)
	}
	if len(stats.ByProvider) != 0 {
		t.Fatalf("expected redacted stats to omit provider breakdown, got %#v", stats.ByProvider)
	}
	if len(stats.ByAPIKey) != 1 || stats.ByAPIKey["101"].Count != 1 {
		t.Fatalf("expected stats to include only own API key 101, got %#v", stats.ByAPIKey)
	}
}

func TestGetDailyStats_IncludesAverageTPSPerDay(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "request_logs_daily_tps.db")
	manager, err := NewManager(dbPath)
	if err != nil {
		t.Fatalf("failed to create manager: %v", err)
	}
	t.Cleanup(func() {
		_ = manager.Close()
	})

	base := time.Date(2026, 6, 11, 10, 0, 0, 0, time.UTC)
	records := []*RequestLog{
		{
			Status:       StatusCompleted,
			InitialTime:  base,
			Type:         "claude",
			ProviderName: "channel-a",
			Model:        "model-a",
			OutputTokens: 100,
			DurationMs:   10000,
			HTTPStatus:   200,
			ChannelID:    1,
			ChannelName:  "channel-a",
			Endpoint:     "/v1/messages",
		},
		{
			Status:       StatusCompleted,
			InitialTime:  base.Add(time.Hour),
			Type:         "claude",
			ProviderName: "channel-a",
			Model:        "model-a",
			OutputTokens: 10,
			DurationMs:   100,
			HTTPStatus:   200,
			ChannelID:    1,
			ChannelName:  "channel-a",
			Endpoint:     "/v1/messages",
		},
		{
			Status:       StatusCompleted,
			InitialTime:  base.Add(2 * time.Hour),
			Type:         "claude",
			ProviderName: "channel-a",
			Model:        "model-a",
			OutputTokens: 999,
			DurationMs:   0,
			HTTPStatus:   200,
			ChannelID:    1,
			ChannelName:  "channel-a",
			Endpoint:     "/v1/messages",
		},
		{
			Status:       StatusCompleted,
			InitialTime:  base.AddDate(0, 0, 1),
			Type:         "claude",
			ProviderName: "channel-a",
			Model:        "model-a",
			OutputTokens: 20,
			DurationMs:   1000,
			HTTPStatus:   200,
			ChannelID:    1,
			ChannelName:  "channel-a",
			Endpoint:     "/v1/messages",
		},
	}
	for _, record := range records {
		mustAddLog(t, manager, record)
	}

	resp, err := manager.GetDailyStats(base.Add(-time.Minute), base.AddDate(0, 0, 2), "/v1/messages")
	if err != nil {
		t.Fatalf("GetDailyStats failed: %v", err)
	}
	if len(resp.DataPoints) != 2 {
		t.Fatalf("expected 2 daily data points, got %d", len(resp.DataPoints))
	}

	payload, err := json.Marshal(resp)
	if err != nil {
		t.Fatalf("marshal daily stats failed: %v", err)
	}
	var decoded struct {
		DataPoints []struct {
			Date              string  `json:"date"`
			AvgTPS            float64 `json:"avgTps"`
			AvgTPSSampleCount int64   `json:"avgTpsSampleCount"`
		} `json:"dataPoints"`
	}
	if err := json.Unmarshal(payload, &decoded); err != nil {
		t.Fatalf("unmarshal daily stats failed: %v", err)
	}

	if math.Abs(decoded.DataPoints[0].AvgTPS-55.0) > 0.0001 {
		t.Fatalf("%s avgTps = %v, want 55", decoded.DataPoints[0].Date, decoded.DataPoints[0].AvgTPS)
	}
	if decoded.DataPoints[0].AvgTPSSampleCount != 2 {
		t.Fatalf("%s avgTpsSampleCount = %d, want 2", decoded.DataPoints[0].Date, decoded.DataPoints[0].AvgTPSSampleCount)
	}
	if math.Abs(decoded.DataPoints[1].AvgTPS-20.0) > 0.0001 {
		t.Fatalf("%s avgTps = %v, want 20", decoded.DataPoints[1].Date, decoded.DataPoints[1].AvgTPS)
	}
	if decoded.DataPoints[1].AvgTPSSampleCount != 1 {
		t.Fatalf("%s avgTpsSampleCount = %d, want 1", decoded.DataPoints[1].Date, decoded.DataPoints[1].AvgTPSSampleCount)
	}
}

func TestGetStats_ExcludesRetryWaitAuditRows(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "request_logs_stats.db")
	manager, err := NewManager(dbPath)
	if err != nil {
		t.Fatalf("failed to create manager: %v", err)
	}
	t.Cleanup(func() {
		_ = manager.Close()
	})

	base := time.Date(2026, 3, 12, 10, 0, 0, 0, time.UTC)

	mustAddLog(t, manager, &RequestLog{
		Status:                   StatusCompleted,
		InitialTime:              base,
		DurationMs:               1200,
		Type:                     "responses",
		ProviderName:             "messages-primary",
		Model:                    "gpt-5",
		InputTokens:              100,
		OutputTokens:             50,
		CacheCreationInputTokens: 20,
		CacheReadInputTokens:     10,
		Price:                    1.25,
		HTTPStatus:               200,
		ChannelID:                1,
		ChannelName:              "messages-primary",
		Endpoint:                 "/v1/messages",
	})
	mustAddLog(t, manager, &RequestLog{
		Status:       StatusError,
		InitialTime:  base.Add(1 * time.Hour),
		DurationMs:   2400,
		Type:         "responses",
		ProviderName: "messages-primary",
		Model:        "gpt-5",
		InputTokens:  30,
		OutputTokens: 5,
		Price:        0.75,
		HTTPStatus:   429,
		ChannelID:    1,
		ChannelName:  "messages-primary",
		Endpoint:     "/v1/messages",
	})
	mustAddLog(t, manager, &RequestLog{
		Status:       StatusRetryWait,
		InitialTime:  base.Add(2 * time.Hour),
		DurationMs:   9999,
		Type:         "responses",
		ProviderName: "messages-primary",
		Model:        "gpt-5",
		InputTokens:  999,
		OutputTokens: 999,
		Price:        9.99,
		HTTPStatus:   429,
		ChannelID:    1,
		ChannelName:  "messages-primary",
		Endpoint:     "/v1/messages",
	})

	stats, err := manager.GetStats(&RequestLogFilter{Endpoint: "/v1/messages"})
	if err != nil {
		t.Fatalf("GetStats failed: %v", err)
	}

	if stats.TotalRequests != 2 {
		t.Fatalf("expected 2 terminal requests, got %d", stats.TotalRequests)
	}
	if stats.TotalSuccess != 1 {
		t.Fatalf("expected 1 success, got %d", stats.TotalSuccess)
	}
	if stats.TotalFailure != 1 {
		t.Fatalf("expected 1 failure, got %d", stats.TotalFailure)
	}
	if stats.TotalTokens.InputTokens != 130 {
		t.Fatalf("expected input tokens to exclude retry_wait row, got %d", stats.TotalTokens.InputTokens)
	}
	if stats.TotalTokens.OutputTokens != 55 {
		t.Fatalf("expected output tokens to exclude retry_wait row, got %d", stats.TotalTokens.OutputTokens)
	}
	if stats.TotalCost != 2.0 {
		t.Fatalf("expected total cost 2.0, got %v", stats.TotalCost)
	}

	provider := stats.ByProvider["messages-primary"]
	if provider.Count != 2 || provider.Success != 1 || provider.Failure != 1 {
		t.Fatalf("unexpected provider stats: %+v", provider)
	}
}

func TestGetStats_UsesAPIKeyScope(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "request_logs_stats_scope.db")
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
	base := time.Date(2026, 3, 12, 10, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		id       string
		apiKeyID *int64
		price    float64
	}{
		{id: "key-one", apiKeyID: &keyOne, price: 1},
		{id: "key-two", apiKeyID: &keyTwo, price: 10},
		{id: "master", apiKeyID: &master, price: 2},
		{id: "unknown", apiKeyID: nil, price: 3},
	} {
		mustAddLog(t, manager, &RequestLog{
			ID:           tc.id,
			Status:       StatusCompleted,
			InitialTime:  base.Add(time.Duration(len(tc.id)) * time.Second),
			DurationMs:   1000,
			Type:         "claude",
			ProviderName: "messages-primary",
			Model:        "claude-sonnet",
			InputTokens:  10,
			OutputTokens: 20,
			Price:        tc.price,
			HTTPStatus:   200,
			ChannelID:    1,
			ChannelName:  "messages-primary",
			Endpoint:     "/v1/messages",
			APIKeyID:     tc.apiKeyID,
		})
	}

	stats, err := manager.GetStats(&RequestLogFilter{
		APIKeyIDs:     []int64{keyOne},
		IncludeMaster: true,
	})
	if err != nil {
		t.Fatalf("GetStats failed: %v", err)
	}

	if stats.TotalRequests != 3 {
		t.Fatalf("total requests = %d, want 3", stats.TotalRequests)
	}
	if stats.TotalCost != 6 {
		t.Fatalf("total cost = %v, want 6", stats.TotalCost)
	}
	if _, ok := stats.ByAPIKey["2"]; ok {
		t.Fatalf("did not expect key 2 stats in scoped result: %#v", stats.ByAPIKey)
	}
}

func TestGetActiveSessions_UsesAPIKeyScope(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "request_logs_sessions_scope.db")
	manager, err := NewManager(dbPath)
	if err != nil {
		t.Fatalf("failed to create manager: %v", err)
	}
	t.Cleanup(func() {
		_ = manager.Close()
	})

	keyOne := int64(1)
	keyTwo := int64(2)
	// Local time, as every caller records it: SQLite compares times as text, so mixed zones do not match.
	now := time.Now()
	for _, tc := range []struct {
		id       string
		session  string
		apiKeyID *int64
	}{
		{id: "session-one", session: "s-one", apiKeyID: &keyOne},
		{id: "session-two", session: "s-two", apiKeyID: &keyTwo},
		{id: "session-master", session: "s-master", apiKeyID: nil},
	} {
		mustAddLog(t, manager, &RequestLog{
			ID:           tc.id,
			Status:       StatusCompleted,
			InitialTime:  now.Add(-time.Duration(len(tc.id)) * time.Minute),
			DurationMs:   1000,
			Type:         "claude",
			ProviderName: "messages-primary",
			Model:        "claude-sonnet",
			InputTokens:  10,
			OutputTokens: 20,
			Price:        1,
			HTTPStatus:   200,
			ChannelID:    1,
			ChannelName:  "messages-primary",
			Endpoint:     "/v1/messages",
			SessionID:    tc.session,
			APIKeyID:     tc.apiKeyID,
		})
	}

	sessions, err := manager.GetActiveSessions(30*time.Minute, &RequestLogFilter{
		APIKeyIDs:     []int64{keyOne},
		IncludeMaster: true,
	})
	if err != nil {
		t.Fatalf("GetActiveSessions failed: %v", err)
	}

	got := map[string]bool{}
	for _, s := range sessions {
		got[s.SessionID] = true
	}
	if !got["s-one"] || !got["s-master"] {
		t.Fatalf("expected scoped sessions s-one and s-master, got %#v", got)
	}
	if got["s-two"] {
		t.Fatalf("did not expect s-two in scoped sessions: %#v", got)
	}
}

func TestGetDailyStats_ExcludesRetryWaitAndRespectsEndpoint(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "request_logs_daily_stats.db")
	manager, err := NewManager(dbPath)
	if err != nil {
		t.Fatalf("failed to create manager: %v", err)
	}
	t.Cleanup(func() {
		_ = manager.Close()
	})

	base := time.Date(2026, 3, 10, 8, 0, 0, 0, time.UTC)

	mustAddLog(t, manager, &RequestLog{
		Status:       StatusCompleted,
		InitialTime:  base,
		DurationMs:   1000,
		Type:         "claude",
		ProviderName: "messages-primary",
		Model:        "claude-sonnet",
		InputTokens:  10,
		OutputTokens: 20,
		Price:        0.25,
		HTTPStatus:   200,
		ChannelID:    1,
		ChannelName:  "messages-primary",
		Endpoint:     "/v1/messages",
	})
	mustAddLog(t, manager, &RequestLog{
		Status:       StatusRetryWait,
		InitialTime:  base.Add(2 * time.Hour),
		DurationMs:   5000,
		Type:         "claude",
		ProviderName: "messages-primary",
		Model:        "claude-sonnet",
		InputTokens:  777,
		OutputTokens: 0,
		Price:        7.77,
		HTTPStatus:   429,
		ChannelID:    1,
		ChannelName:  "messages-primary",
		Endpoint:     "/v1/messages",
	})
	mustAddLog(t, manager, &RequestLog{
		Status:       StatusError,
		InitialTime:  base.Add(26 * time.Hour),
		DurationMs:   3000,
		Type:         "claude",
		ProviderName: "messages-primary",
		Model:        "claude-sonnet",
		InputTokens:  15,
		OutputTokens: 5,
		Price:        0.5,
		HTTPStatus:   500,
		ChannelID:    1,
		ChannelName:  "messages-primary",
		Endpoint:     "/v1/messages",
	})
	mustAddLog(t, manager, &RequestLog{
		Status:       StatusCompleted,
		InitialTime:  base.Add(30 * time.Hour),
		DurationMs:   1500,
		Type:         "responses",
		ProviderName: "responses-primary",
		Model:        "gpt-5",
		InputTokens:  99,
		OutputTokens: 1,
		Price:        1.5,
		HTTPStatus:   200,
		ChannelID:    2,
		ChannelName:  "responses-primary",
		Endpoint:     "/v1/responses",
	})

	resp, err := manager.GetDailyStats(base.Add(-1*time.Hour), base.Add(48*time.Hour), "/v1/messages")
	if err != nil {
		t.Fatalf("GetDailyStats failed: %v", err)
	}

	if len(resp.DataPoints) != 2 {
		t.Fatalf("expected 2 daily data points for messages endpoint, got %d", len(resp.DataPoints))
	}

	day1 := resp.DataPoints[0]
	if day1.Date != "2026-03-10" || day1.Requests != 1 || day1.Success != 1 || day1.Failure != 0 {
		t.Fatalf("unexpected day1 aggregate: %+v", day1)
	}
	if day1.InputTokens != 10 || day1.Cost != 0.25 {
		t.Fatalf("expected day1 totals to exclude retry_wait row, got %+v", day1)
	}

	day2 := resp.DataPoints[1]
	if day2.Date != "2026-03-11" || day2.Requests != 1 || day2.Success != 0 || day2.Failure != 1 {
		t.Fatalf("unexpected day2 aggregate: %+v", day2)
	}
	if day2.InputTokens != 15 || day2.Cost != 0.5 {
		t.Fatalf("expected day2 totals for messages endpoint only, got %+v", day2)
	}
}

// The summary card's whole purpose here is separating one subscription from another. Both ChatGPT
// accounts relay through the same intercepted domain, so grouping on the provider name — the
// domain's display label — reported them as one row that could not be split.
func TestGetStats_GroupsForwardProxiedRowsByChannelName(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "request_logs_forward_proxy_stats.db")
	manager, err := NewManager(dbPath)
	if err != nil {
		t.Fatalf("failed to create manager: %v", err)
	}
	t.Cleanup(func() {
		_ = manager.Close()
	})

	base := time.Date(2026, 9, 18, 12, 0, 0, 0, time.UTC)
	forwardProxied := func(offset time.Duration, channelName string, price float64) *RequestLog {
		return &RequestLog{
			Status:      StatusCompleted,
			InitialTime: base.Add(offset),
			Type:        "responses",
			// Every forward-proxied row shares this: it is the intercepted domain's display name.
			ProviderName: "ChatGPT",
			Model:        "gpt-6-astra",
			OutputTokens: 10,
			DurationMs:   1000,
			HTTPStatus:   200,
			ChannelID:    0,
			ChannelUID:   ForwardProxyChannelUID,
			ChannelName:  channelName,
			Endpoint:     "/backend-api/codex/responses",
			Price:        price,
		}
	}

	records := []*RequestLog{
		forwardProxied(0, "ChatGPT (plus)", 0.10),
		forwardProxied(time.Second, "ChatGPT (team)", 0.20),
		forwardProxied(2*time.Second, "ChatGPT (team)", 0.05),
		forwardProxied(3*time.Second, "Official Claude", 0.40),
		{
			// A normal channel keeps grouping by its provider name.
			Status:       StatusCompleted,
			InitialTime:  base.Add(4 * time.Second),
			Type:         "claude",
			ProviderName: "messages-primary",
			Model:        "claude-opus-5",
			OutputTokens: 10,
			DurationMs:   1000,
			HTTPStatus:   200,
			ChannelID:    3,
			ChannelUID:   "channel-3",
			ChannelName:  "messages-primary",
			Endpoint:     "/v1/messages",
			Price:        0.80,
		},
	}
	for _, record := range records {
		if err := manager.Add(record); err != nil {
			t.Fatalf("failed to add record: %v", err)
		}
	}

	stats, err := manager.GetStats(&RequestLogFilter{})
	if err != nil {
		t.Fatalf("GetStats: %v", err)
	}

	team, ok := stats.ByProvider["ChatGPT (team)"]
	if !ok {
		t.Fatalf("expected a row per subscription, got %#v", stats.ByProvider)
	}
	if team.Count != 2 {
		t.Errorf("team count = %d, want 2", team.Count)
	}
	if math.Abs(team.Cost-0.25) > 1e-9 {
		t.Errorf("team cost = %f, want 0.25", team.Cost)
	}

	plus, ok := stats.ByProvider["ChatGPT (plus)"]
	if !ok || plus.Count != 1 {
		t.Fatalf("plus row = %#v, want one request of its own", plus)
	}

	if anthropic, ok := stats.ByProvider["Official Claude"]; !ok || anthropic.Count != 1 {
		t.Fatalf("Anthropic row = %#v, want one request of its own", anthropic)
	}

	// The provider name every forward-proxied row shares must not survive as a bucket of its own.
	if shared, ok := stats.ByProvider["ChatGPT"]; ok {
		t.Errorf("forward-proxied rows still collapsed under the domain label: %#v", shared)
	}

	if channel, ok := stats.ByProvider["messages-primary"]; !ok || channel.Count != 1 {
		t.Fatalf("a normal channel must still group by provider name, got %#v", channel)
	}
}

func TestGetStats_GroupsPlaceholderForwardProxiedRowsByDomainOrProvider(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "request_logs_forward_proxy_placeholder_stats.db")
	manager, err := NewManager(dbPath)
	if err != nil {
		t.Fatalf("failed to create manager: %v", err)
	}
	t.Cleanup(func() {
		_ = manager.Close()
	})

	base := time.Date(2026, 11, 14, 12, 0, 0, 0, time.UTC)
	records := []*RequestLog{
		{
			Status:       StatusCompleted,
			InitialTime:  base,
			Type:         "gemini",
			ProviderName: "daily-cloudcode-pa.googleapis.com",
			Domain:       "daily-cloudcode-pa.googleapis.com",
			Model:        "gemini-2.5-pro",
			OutputTokens: 10,
			DurationMs:   1000,
			HTTPStatus:   200,
			ChannelID:    0,
			ChannelUID:   ForwardProxyChannelUID,
			ChannelName:  ForwardProxyChannelName,
			Endpoint:     "/v1internal:generateContent",
			Price:        0.15,
		},
		{
			// Logged after a domain alias was configured; must stay in the same domain bucket.
			Status:       StatusCompleted,
			InitialTime:  base.Add(time.Second),
			Type:         "gemini",
			ProviderName: "Antigravity",
			Domain:       "daily-cloudcode-pa.googleapis.com",
			Model:        "gemini-2.5-pro",
			OutputTokens: 10,
			DurationMs:   1000,
			HTTPStatus:   200,
			ChannelID:    0,
			ChannelUID:   ForwardProxyChannelUID,
			ChannelName:  ForwardProxyChannelName,
			Endpoint:     "/v1internal:generateContent",
			Price:        0.25,
		},
		{
			// Legacy row without domain or channel_uid.
			Status:       StatusCompleted,
			InitialTime:  base.Add(2 * time.Second),
			Type:         "forward-proxy",
			ProviderName: "api.example.com",
			Model:        "custom-model",
			OutputTokens: 10,
			DurationMs:   1000,
			HTTPStatus:   200,
			ChannelID:    0,
			ChannelName:  ForwardProxyChannelNameLegacy,
			Endpoint:     "/v1/messages",
			Price:        0.10,
		},
		{
			// Placeholder provider_name without domain falls back to request type.
			Status:       StatusCompleted,
			InitialTime:  base.Add(3 * time.Second),
			Type:         "claude",
			ProviderName: ForwardProxyChannelName,
			Model:        "claude-sonnet-4-5",
			OutputTokens: 10,
			DurationMs:   1000,
			HTTPStatus:   200,
			ChannelID:    0,
			ChannelUID:   ForwardProxyChannelUID,
			ChannelName:  ForwardProxyChannelName,
			Endpoint:     "/v1/messages",
			Price:        0.30,
		},
	}
	for _, record := range records {
		if err := manager.Add(record); err != nil {
			t.Fatalf("failed to add record: %v", err)
		}
	}

	stats, err := manager.GetStats(&RequestLogFilter{})
	if err != nil {
		t.Fatalf("GetStats: %v", err)
	}

	if _, ok := stats.ByProvider[ForwardProxyChannelName]; ok {
		t.Fatalf("placeholder %q leaked into ByProvider: %#v", ForwardProxyChannelName, stats.ByProvider)
	}
	if _, ok := stats.ByProvider[ForwardProxyChannelNameLegacy]; ok {
		t.Fatalf("legacy placeholder %q leaked into ByProvider: %#v", ForwardProxyChannelNameLegacy, stats.ByProvider)
	}

	antigravity, ok := stats.ByProvider["daily-cloudcode-pa.googleapis.com"]
	if !ok || antigravity.Count != 2 || math.Abs(antigravity.Cost-0.40) > 1e-9 {
		t.Fatalf("expected combined domain bucket for daily-cloudcode-pa.googleapis.com, got %#v (all=%#v)", antigravity, stats.ByProvider)
	}
	if legacy, ok := stats.ByProvider["api.example.com"]; !ok || legacy.Count != 1 {
		t.Fatalf("expected legacy provider bucket api.example.com, got %#v", stats.ByProvider)
	}
	if fallback, ok := stats.ByProvider["claude"]; !ok || fallback.Count != 1 {
		t.Fatalf("expected type fallback bucket claude, got %#v", stats.ByProvider)
	}

	filtered, err := manager.GetRecent(&RequestLogFilter{Channel: "daily-cloudcode-pa.googleapis.com"})
	if err != nil {
		t.Fatalf("GetRecent by domain channel filter: %v", err)
	}
	if filtered.Total != 2 {
		t.Fatalf("expected 2 rows matching domain filter even when one captured an alias, got %d", filtered.Total)
	}
}

func TestGetDailyStats_DaysFollowTheOffsetOfFrom(t *testing.T) {
	manager, err := NewManager(filepath.Join(t.TempDir(), "request_logs_daily_offset.db"))
	if err != nil {
		t.Fatalf("failed to create manager: %v", err)
	}
	t.Cleanup(func() { _ = manager.Close() })

	// 23:30 and 00:30 in Singapore, on the same day in UTC.
	for _, at := range []time.Time{
		time.Date(2026, 6, 11, 15, 30, 0, 0, time.UTC),
		time.Date(2026, 6, 11, 16, 30, 0, 0, time.UTC),
	} {
		mustAddLog(t, manager, &RequestLog{Status: StatusCompleted, InitialTime: at, Endpoint: "/v1/messages"})
	}

	tests := []struct {
		name     string
		from, to string
		want     []string
	}{
		{"utc", "2026-06-11T00:00:00Z", "2026-06-11T23:59:59Z", []string{"2026-06-11"}},
		{"singapore", "2026-06-11T00:00:00+08:00", "2026-06-12T23:59:59+08:00", []string{"2026-06-11", "2026-06-12"}},
		{"one day in singapore", "2026-06-12T00:00:00+08:00", "2026-06-12T23:59:59+08:00", []string{"2026-06-12"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			from, _ := time.Parse(time.RFC3339, tt.from)
			to, _ := time.Parse(time.RFC3339, tt.to)
			stats, err := manager.GetDailyStats(from, to, "")
			if err != nil {
				t.Fatalf("GetDailyStats: %v", err)
			}
			var days []string
			for _, point := range stats.DataPoints {
				days = append(days, point.Date)
			}
			if !slices.Equal(days, tt.want) {
				t.Fatalf("days = %v, want %v", days, tt.want)
			}
		})
	}
}
