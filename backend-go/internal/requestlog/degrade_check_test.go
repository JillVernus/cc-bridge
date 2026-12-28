package requestlog

import (
	"path/filepath"
	"slices"
	"testing"
	"time"
)

func TestCheckedAndRoutedSessions(t *testing.T) {
	m, err := NewManager(t.TempDir() + "/logs.db")
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()

	now, purpose := time.Now(), ""
	add := func(age time.Duration, client, conversation, session, label string) {
		t.Helper()
		row := &RequestLog{InitialTime: now.Add(-age), Type: "responses", ProviderName: "up", Model: "m", Endpoint: "/v1/responses", ChannelName: "up", ClientID: client, SessionID: conversation, FailoverInfo: purpose}
		if purpose != "" {
			row.Model = "cheap"
		}
		if err := m.Add(row); err != nil {
			t.Fatal(err)
		}
		if err := m.SetDegradeCheck(row.ID, DegradeResult{Label: label, Account: "a-" + session, Session: session}); err != nil {
			t.Fatal(err)
		}
	}
	add(50*time.Minute, DegradeCheckClient, "", "went-bad", DegradePass)
	add(40*time.Minute, DegradeCheckClient, "", "went-bad", DegradeFail)
	add(40*time.Minute, DegradeCheckClient, "", "now-and-then", DegradeFail)
	add(30*time.Minute, DegradeCheckClient, "", "now-and-then", DegradePass)
	add(20*time.Minute, DegradeCheckClient, "", "good", DegradePass)
	add(10*time.Minute, DegradeCheckClient, "", "good", DegradeInconclusive)
	add(2*time.Hour, DegradeCheckClient, "", "old", DegradePass)
	add(20*time.Minute, DegradeCheckClient, "", "first-probe-failed", DegradePass)
	purpose = DegradeSearchFor + "m"
	add(30*time.Minute, DegradeCheckClient, "", "first-probe-failed", DegradeFail)
	add(5*time.Minute, DegradeCheckClient, "", "first-probe-only", DegradePass)
	purpose = ""
	add(10*time.Minute, "codex", "c1", "good", DegradeRouted)
	add(5*time.Minute, "codex", "c1", "client-row", "pass") // from an older version

	checked, err := m.CheckedSessions("up", "m", now.Add(-time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if len(checked) != 1 || checked[0].Session != "good" || checked[0].Account != "a-good" || !checked[0].CheckedAt.Equal(now.Add(-20*time.Minute)) {
		t.Errorf("checked sessions %+v", checked)
	}
	for conversation, want := range map[string]string{"c1": "good", "c2": "", "": ""} {
		if got, err := m.LastRoutedSession("up", "m", conversation); err != nil || got != want {
			t.Errorf("%q was routed to %q, %v, want %q", conversation, got, err, want)
		}
	}
	if other, err := m.CheckedSessions("up", "other", now.Add(-time.Hour)); err != nil || len(other) != 0 {
		t.Errorf("another model got %+v, %v", other, err)
	}
}

func TestSearchSeeds(t *testing.T) {
	m, err := NewManager(t.TempDir() + "/logs.db")
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()

	n := 0
	start := time.Now().Add(-time.Hour)
	add := func(upstream, session, account string) {
		t.Helper()
		n++
		row := &RequestLog{InitialTime: start.Add(time.Duration(n) * time.Second), Type: "responses",
			ProviderName: upstream, Model: "m", Endpoint: "/v1/responses", ChannelName: upstream}
		if err := m.Add(row); err != nil {
			t.Fatal(err)
		}
		if err := m.SetDegradeCheck(row.ID, DegradeResult{Label: "pass", Account: account, Session: session}); err != nil {
			t.Fatal(err)
		}
	}
	want := func(sessions ...string) []SearchSeed {
		t.Helper()
		seeds, err := m.SearchSeeds("up")
		if err != nil {
			t.Fatal(err)
		}
		got := []string{}
		for _, seed := range seeds {
			got = append(got, seed.Session)
		}
		if !slices.Equal(got, sessions) {
			t.Errorf("got %q, want %q", got, sessions)
		}
		return seeds
	}

	add("other", "x", "pool-0")
	want()
	add("up", "b", "shared")
	add("up", "b", "pool-1") // moved on
	add("up", "a", "shared")
	// The ID seen on more accounts comes first although "a" was used later.
	seeds := want("b", "a")
	if seeds[0].Accounts != 2 || seeds[0].Account != "pool-1" || seeds[0].Model != "m" || !seeds[0].LastUsed.Equal(start.Add(3*time.Second)) {
		t.Errorf("seed %+v", seeds[0])
	}
	add("up", "c", "shared")
	add("up", "d", "shared")
	want("b") // several IDs settled there: shared
	add("up", "b/k2", "pool-2")
	add("up", "e", "pool-3")
	add("up", "e/k3", "pool-2") // two seeds on one account do not make it shared
	want("b/k2", "e/k3")
	add("up", "f", "pool-4") // started there
	want("b/k2", "e/k3", "f")
	add("up", "b/k4", "shared") // moved back
	want("e/k3", "f")
}

func TestChecksAreHiddenFromUsers(t *testing.T) {
	m, err := NewManager(filepath.Join(t.TempDir(), "logs.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = m.Close() })
	key := int64(7)
	for id, client := range map[string]string{"request": "codex", "no-client": "", "check": DegradeCheckClient} {
		if err := m.Add(&RequestLog{ID: id, InitialTime: time.Now(), Status: StatusCompleted, Model: "m", ClientID: client, SessionID: id, APIKeyID: &key, Price: 1}); err != nil {
			t.Fatal(err)
		}
	}
	for name, tt := range map[string]struct {
		filter RequestLogFilter
		want   int
	}{
		"user":  {RequestLogFilter{APIKeyIDs: []int64{key}, RedactChannel: true}, 2},
		"admin": {RequestLogFilter{APIKeyIDs: []int64{key}, IncludeMaster: true}, 3},
		"all":   {RequestLogFilter{}, 3},
	} {
		t.Run(name, func(t *testing.T) {
			recent, err := m.GetRecent(&tt.filter)
			if err != nil {
				t.Fatal(err)
			}
			stats, err := m.GetStats(&tt.filter)
			if err != nil {
				t.Fatal(err)
			}
			sessions, err := m.GetActiveSessions(time.Hour, &tt.filter)
			if err != nil {
				t.Fatal(err)
			}
			check, err := m.GetByIDScoped("check", &tt.filter)
			if err != nil {
				t.Fatal(err)
			}
			if len(recent.Requests) != tt.want || int(stats.TotalRequests) != tt.want || len(sessions) != tt.want || (check != nil) != (tt.want == 3) {
				t.Errorf("%d requests, %d in stats, %d sessions, check %v, want %d", len(recent.Requests), stats.TotalRequests, len(sessions), check, tt.want)
			}
		})
	}
}

func TestUsersSeeWhyARequestWasStopped(t *testing.T) {
	user := &RequestLogFilter{APIKeyIDs: []int64{7}, RedactChannel: true}
	for text, want := range map[string]string{DegradeStopMessage: DegradeStopMessage, "secret upstream text": "upstream_502"} {
		record := RequestLog{Status: StatusError, HTTPStatus: 502, Error: text, UpstreamError: "secret", FailoverInfo: "secret"}
		updated := RedactEventForScope(NewLogUpdatedEvent("id", &record), user).Data.(LogUpdatedPayload)
		redactLogForScope(&record, user)
		if record.Error != want || record.UpstreamError != "" || record.FailoverInfo != "" {
			t.Errorf("%q: log shows %q, %q, %q", text, record.Error, record.UpstreamError, record.FailoverInfo)
		}
		if updated.Error != want || updated.UpstreamError != "" || updated.FailoverInfo != "" {
			t.Errorf("%q: event shows %q, %q, %q", text, updated.Error, updated.UpstreamError, updated.FailoverInfo)
		}
	}
}
