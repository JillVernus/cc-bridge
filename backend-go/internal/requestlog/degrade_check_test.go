package requestlog

import (
	"slices"
	"testing"
	"time"
)

func TestHealthySession(t *testing.T) {
	m, err := NewManager(t.TempDir() + "/logs.db")
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()

	now := time.Now()
	add := func(upstream, model, session, user string, age time.Duration, results ...string) {
		t.Helper()
		for i, result := range results { // oldest first, one second apart
			row := &RequestLog{InitialTime: now.Add(-age + time.Duration(i-len(results))*time.Second), Type: "responses",
				ProviderName: upstream, Model: model, SessionID: user, Endpoint: "/v1/responses", ChannelName: upstream}
			if err := m.Add(row); err != nil {
				t.Fatal(err)
			}
			if err := m.SetDegradeCheck(row.ID, DegradeResult{Label: result, Session: session}); err != nil {
				t.Fatal(err)
			}
		}
	}
	five := []string{"pass", "pass", "pass", "pass", "pass"}
	healthy := func(exclude ...string) string {
		t.Helper()
		session, err := m.HealthySession("up", "m", exclude)
		if err != nil {
			t.Fatal(err)
		}
		return session
	}

	add("up", "m", "short", "u1", time.Hour, "pass", "pass", "pass", "pass")
	add("up", "m", "broken", "u2", time.Hour, append(five, "wrong:unknown")...)
	add("up", "m", "silent", "u3", time.Hour, append(five, "none")...)
	add("up", "m", "stale", "u4", 25*time.Hour, five...)
	add("other", "m", "other-upstream", "u5", time.Hour, five...)
	add("up", "m2", "other-model", "u6", time.Hour, five...)
	if got := healthy(); got != "" {
		t.Fatalf("offered %q, but no session qualifies", got)
	}

	// Results that say nothing about the model do not end a streak.
	add("up", "m", "long", "u7", time.Hour, append([]string{"wrong:x", "pass"}, append(five, "skipped", "inconclusive")...)...)
	add("up", "m", "idle", "u8", time.Hour, five...)
	if got := healthy(); got != "long" {
		t.Errorf("got %q, want the longest streak", got)
	}
	add("up", "m", "long", "u7", 0, "pass")
	if got := healthy(); got != "idle" {
		t.Errorf("got %q, want the session nobody is using", got)
	}
	if got := healthy("idle"); got != "long" {
		t.Errorf("got %q, want the one that was not excluded", got)
	}
	if got := healthy("idle", "long"); got != "" {
		t.Errorf("got excluded session %q", got)
	}

	last := func(user string) string {
		t.Helper()
		session, err := m.LastPassedSession("up", "m", user)
		if err != nil {
			t.Fatal(err)
		}
		return session
	}
	add("up", "m", "long", "u2", 0, "pass")
	add("up", "m", "idle", "u2", 0, "wrong:unknown")
	if got := last("u2"); got != "long" {
		t.Errorf("last passed session %q, want long", got)
	}
	if got := last("nobody") + last(""); got != "" {
		t.Errorf("unknown client got session %q", got)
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
