package requestlog

import (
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

func TestSearchSeed(t *testing.T) {
	m, err := NewManager(t.TempDir() + "/logs.db")
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()

	now, n := time.Now().Add(-time.Hour), 0
	add := func(upstream, session, account string) {
		t.Helper()
		n++
		row := &RequestLog{InitialTime: now.Add(time.Duration(n) * time.Second), Type: "responses",
			ProviderName: upstream, Model: "m", Endpoint: "/v1/responses", ChannelName: upstream}
		if err := m.Add(row); err != nil {
			t.Fatal(err)
		}
		if err := m.SetDegradeCheck(row.ID, DegradeResult{Label: "pass", Account: account, Session: session}); err != nil {
			t.Fatal(err)
		}
	}
	want := func(session string) {
		t.Helper()
		if got, err := m.SearchSeed("up", "shared"); err != nil || got != session {
			t.Errorf("got %q, %v, want %q", got, err, session)
		}
	}

	add("other", "x", "pool-0")
	want("")
	add("up", "a", "shared")
	want("a")
	add("up", "p", "pool-0")
	add("up", "a", "shared")
	want("p") // both accounts have one ID, but the other one failed
	add("up", "q", "pool-0")
	add("up", "b", "shared")
	add("up", "b", "pool-1") // moved on
	add("up", "c", "shared")
	want("b")
	add("up", "b/k2", "pool-2") // the same ID again does not make an account look shared
	add("up", "b/k3", "pool-2")
	add("up", "d", "shared")
	want("b/k3")
	add("up", "b", "shared") // moved back
	add("up", "e", "pool-3")
	add("up", "f", "shared")
	want("e")
}
