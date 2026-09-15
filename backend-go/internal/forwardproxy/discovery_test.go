package forwardproxy

import (
	"net/http"
	"path/filepath"
	"testing"
	"time"
)

func TestDiscoveryStore_RecordAndPersist(t *testing.T) {
	store, err := NewDiscoveryStore(filepath.Join(t.TempDir(), "forward-proxy-discovery.json"))
	if err != nil {
		t.Fatalf("NewDiscoveryStore failed: %v", err)
	}

	firstSeen := time.Date(2026, 3, 26, 8, 0, 0, 0, time.UTC)
	secondSeen := firstSeen.Add(2 * time.Minute)

	store.Record(DiscoveryEvent{
		Host:        "api.openai.com",
		Port:        "443",
		Transport:   DiscoveryTransportConnect,
		Intercepted: false,
		SeenAt:      firstSeen,
	})
	store.Record(DiscoveryEvent{
		Host:        "api.openai.com",
		Port:        "443",
		Transport:   DiscoveryTransportHTTPForward,
		Intercepted: true,
		Method:      "POST",
		Path:        "/v1/responses",
		RequestHeaders: http.Header{
			"Authorization":   []string{"Bearer super-secret-token"},
			"Content-Type":    []string{"application/json"},
			"X-Trace-Id":      []string{"trace-123"},
			"Set-Cookie":      []string{"abc=123"},
			"User-Agent":      []string{"codex_vscode"},
			"X-Forwarded-For": []string{"127.0.0.1"},
		},
		SeenAt: secondSeen,
	})

	entries := store.List()
	if len(entries) != 1 {
		t.Fatalf("expected 1 discovery entry, got %d", len(entries))
	}

	entry := entries[0]
	if entry.Host != "api.openai.com" {
		t.Fatalf("expected host api.openai.com, got %q", entry.Host)
	}
	if entry.Port != "443" {
		t.Fatalf("expected port 443, got %q", entry.Port)
	}
	if entry.SeenCount != 2 {
		t.Fatalf("expected seenCount 2, got %d", entry.SeenCount)
	}
	if !entry.Intercepted {
		t.Fatalf("expected intercepted=true after intercepted sighting")
	}
	if entry.LastMethod != "POST" {
		t.Fatalf("expected lastMethod POST, got %q", entry.LastMethod)
	}
	if entry.LastPath != "/v1/responses" {
		t.Fatalf("expected lastPath /v1/responses, got %q", entry.LastPath)
	}
	if entry.LastRequestHeaders["Content-Type"] != "application/json" {
		t.Fatalf("expected Content-Type preserved, got %#v", entry.LastRequestHeaders)
	}
	if got := entry.LastRequestHeaders["Authorization"]; got == "" || got == "Bearer super-secret-token" {
		t.Fatalf("expected Authorization masked, got %q", got)
	}
	if got := entry.LastRequestHeaders["Set-Cookie"]; got == "" || got == "abc=123" {
		t.Fatalf("expected Set-Cookie masked, got %q", got)
	}
	if got := entry.LastRequestHeadersRaw["Authorization"]; got != "Bearer super-secret-token" {
		t.Fatalf("expected raw Authorization preserved, got %q", got)
	}
	if got := entry.LastRequestHeadersRaw["Set-Cookie"]; got != "abc=123" {
		t.Fatalf("expected raw Set-Cookie preserved, got %q", got)
	}
	if !isSensitiveDiscoveryHeader("Authorization") || !isSensitiveDiscoveryHeader("X-API-Key") {
		t.Fatalf("expected sensitive header detection for auth headers")
	}
	if isSensitiveDiscoveryHeader("Content-Type") {
		t.Fatalf("did not expect Content-Type to be sensitive")
	}
	if !entry.FirstSeenAt.Equal(firstSeen) {
		t.Fatalf("expected firstSeenAt %v, got %v", firstSeen, entry.FirstSeenAt)
	}
	if !entry.LastSeenAt.Equal(secondSeen) {
		t.Fatalf("expected lastSeenAt %v, got %v", secondSeen, entry.LastSeenAt)
	}

	reloaded, err := NewDiscoveryStore(store.path)
	if err != nil {
		t.Fatalf("reloading discovery store failed: %v", err)
	}
	reloadedEntries := reloaded.List()
	if len(reloadedEntries) != 1 || reloadedEntries[0].SeenCount != 2 {
		t.Fatalf("expected persisted entry with seenCount 2, got %#v", reloadedEntries)
	}
}

func TestDiscoveryStore_Clear(t *testing.T) {
	store, err := NewDiscoveryStore(filepath.Join(t.TempDir(), "forward-proxy-discovery.json"))
	if err != nil {
		t.Fatalf("NewDiscoveryStore failed: %v", err)
	}

	store.Record(DiscoveryEvent{
		Host:        "api.anthropic.com",
		Port:        "443",
		Transport:   DiscoveryTransportConnect,
		Intercepted: false,
		SeenAt:      time.Now().UTC(),
	})
	if len(store.List()) != 1 {
		t.Fatalf("expected entry before clear")
	}

	if err := store.Clear(); err != nil {
		t.Fatalf("Clear failed: %v", err)
	}
	if got := len(store.List()); got != 0 {
		t.Fatalf("expected 0 entries after clear, got %d", got)
	}
}

func TestDiscoveryStore_LastCapturedTracksRequestLevelEvents(t *testing.T) {
	store, err := NewDiscoveryStore(filepath.Join(t.TempDir(), "forward-proxy-discovery.json"))
	if err != nil {
		t.Fatalf("NewDiscoveryStore failed: %v", err)
	}

	base := time.Date(2026, 9, 15, 9, 0, 0, 0, time.UTC)
	record := func(offset time.Duration, event DiscoveryEvent) {
		event.Host = "chatgpt.com"
		event.Port = "443"
		event.SeenAt = base.Add(offset)
		store.Record(event)
	}
	lastEntry := func(t *testing.T) DiscoveryEntry {
		t.Helper()
		entries := store.List()
		if len(entries) != 1 {
			t.Fatalf("expected 1 discovery entry, got %d", len(entries))
		}
		return entries[0]
	}

	// The CONNECT that opens the MITM tunnel carries no path.
	record(0, DiscoveryEvent{Transport: DiscoveryTransportConnect, Intercepted: true, Method: http.MethodConnect})
	if entry := lastEntry(t); entry.LastCaptured {
		t.Error("LastCaptured = true after a bare CONNECT, want false")
	}

	// A relayed WebSocket upgrade: TLS intercepted, payload not captured.
	record(time.Second, DiscoveryEvent{
		Transport:   DiscoveryTransportMITM,
		Intercepted: true,
		Captured:    false,
		Method:      http.MethodGet,
		Path:        "/backend-api/codex/responses",
	})
	entry := lastEntry(t)
	if !entry.Intercepted {
		t.Error("Intercepted = false, want true: the TLS session was MITM'd")
	}
	if entry.LastCaptured {
		t.Error("LastCaptured = true for a blind-relayed upgrade, want false")
	}

	// A captured request flips it on.
	record(2*time.Second, DiscoveryEvent{
		Transport:   DiscoveryTransportMITM,
		Intercepted: true,
		Captured:    true,
		Method:      http.MethodPost,
		Path:        "/backend-api/codex/responses",
	})
	if entry := lastEntry(t); !entry.LastCaptured {
		t.Error("LastCaptured = false after a captured request, want true")
	}

	// A later CONNECT must not mask the capture that came through the tunnel.
	record(3*time.Second, DiscoveryEvent{Transport: DiscoveryTransportConnect, Intercepted: true, Method: http.MethodConnect})
	if entry := lastEntry(t); !entry.LastCaptured {
		t.Error("LastCaptured = false after a trailing CONNECT, want the request-level value preserved")
	}
}
