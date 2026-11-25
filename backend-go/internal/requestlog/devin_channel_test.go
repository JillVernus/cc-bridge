package requestlog

import (
	"testing"
	"time"
)

func TestDevinChannelGrouping(t *testing.T) {
	manager, _ := newMigratedRequestLogManager(t)
	exerciseDevinChannelGrouping(t, manager)
}

func exerciseDevinChannelGrouping(t *testing.T, manager *Manager) {
	t.Helper()
	const (
		account = "devin:github|123"
		other   = "devin:github|456"
		rpc     = "/exa.api_server_pb.apiserverservice/getchatmessage"
	)
	now := time.Now().UTC()
	from := now.Add(-2 * time.Hour)
	for i, tc := range []struct {
		stored, group, client, session string
		at                             time.Time
	}{
		{account + ":work", account, "github|123", "session-work", now.Add(-75 * time.Minute)},
		{account + ":personal", account, "github|123", "session-personal", now.Add(-3 * time.Minute)},
		{account, account, "github|123", "session-new", now.Add(-2 * time.Minute)},
		{other + ":work", other, "github|456", "session-other", now.Add(-time.Minute)},
		{"", "", "", "session-unknown", now.Add(-time.Second)},
	} {
		row := &RequestLog{
			InitialTime: tc.at, CompleteTime: tc.at, Type: "codeium", Model: "swe-2",
			ChannelUID: ForwardProxyChannelUID, ChannelName: "Devin", Endpoint: rpc,
			SubscriptionAccountKey: tc.stored, ClientID: tc.client, SessionID: tc.session,
			InputTokens: 10, OutputTokens: 2, HTTPStatus: 200, Price: 1.25,
		}
		if err := manager.Add(row); err != nil {
			t.Fatal(err)
		}
		for _, read := range []func(string) (*RequestLog, error){
			manager.GetByID, manager.getPartialRecordForSSE, manager.getCompleteRecordForSSE,
		} {
			got, err := read(row.ID)
			if err != nil {
				t.Fatal(err)
			}
			if got.SubscriptionAccountKey != tc.group || got.SessionID != tc.session {
				t.Fatalf("row %d: account/session = %q/%q; want %q/%q", i, got.SubscriptionAccountKey, got.SessionID, tc.group, tc.session)
			}
		}
		var stored string
		if err := manager.db.QueryRow(manager.convertQuery("SELECT COALESCE(subscription_account_key, '') FROM request_logs WHERE id = ?"), row.ID).Scan(&stored); err != nil || stored != tc.stored {
			t.Fatalf("row %d: stored key = %q, want %q (err %v)", i, stored, tc.stored, err)
		}
	}

	list, err := manager.GetRecent(&RequestLogFilter{Channel: account, From: &from, To: &now})
	if err != nil || list.Total != 3 || len(list.Requests) != 3 {
		t.Fatalf("account filter: %+v, %v", list, err)
	}
	for _, row := range list.Requests {
		if row.SubscriptionAccountKey != account {
			t.Fatalf("list key = %q", row.SubscriptionAccountKey)
		}
	}
	list, err = manager.GetRecent(&RequestLogFilter{Channel: account, SessionID: "session-work"})
	if err != nil || list.Total != 1 {
		t.Fatalf("account and session filter: %+v, %v", list, err)
	}
	list, err = manager.GetRecent(&RequestLogFilter{Channel: account + ":personal"})
	if err != nil || list.Total != 1 {
		t.Fatalf("legacy exact filter: %+v, %v", list, err)
	}

	stats, err := manager.GetStats(&RequestLogFilter{Endpoint: rpc, From: &from, To: &now})
	if err != nil {
		t.Fatal(err)
	}
	group := stats.ByProvider[account]
	if len(stats.ByProvider) != 3 || group.Count != 3 || group.InputTokens != 30 || group.Cost != 3.75 ||
		stats.ByProvider[other].Count != 1 || stats.ByProvider["Devin"].Count != 1 ||
		stats.TotalRequests != 5 || stats.TotalTokens.InputTokens != 50 || stats.TotalCost != 6.25 {
		t.Fatalf("unexpected grouping or totals: %+v", stats)
	}
	history, err := manager.GetProviderStatsHistoryRange("1h", from, now, rpc)
	if err != nil {
		t.Fatal(err)
	}
	for _, series := range history.Providers {
		if series.Provider == account {
			if series.BaselineCost != 1.25 || series.Summary.TotalRequests != 2 || series.Summary.TotalCost != 2.5 {
				t.Fatalf("unexpected account history: %+v", series.Summary)
			}
			return
		}
	}
	t.Fatalf("history missing merged account: %+v", history.Providers)
}
