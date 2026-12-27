package requestlog

import (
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

	now := time.Now()
	add := func(age time.Duration, client, conversation, session, label string) {
		t.Helper()
		row := &RequestLog{InitialTime: now.Add(-age), Type: "responses", ProviderName: "up", Model: "m", Endpoint: "/v1/responses", ChannelName: "up", ClientID: client, SessionID: conversation}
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
