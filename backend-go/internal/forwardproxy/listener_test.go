package forwardproxy

import (
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"
)

// newListenerTestServer builds a Server with just enough state for the listener lifecycle: a
// config path to persist to, a free port, and forwarding on.
func newListenerTestServer(t *testing.T) *Server {
	t.Helper()

	// A port the OS picked and then released, so the test does not collide with anything.
	probe, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("probe listen: %v", err)
	}
	port := probe.Addr().(*net.TCPAddr).Port
	if err := probe.Close(); err != nil {
		t.Fatalf("close probe: %v", err)
	}

	return &Server{
		port:              port,
		bindAddress:       "127.0.0.1",
		configPath:        filepath.Join(t.TempDir(), "forward-proxy.json"),
		interceptDomains:  make(map[string]bool),
		domainAliases:     make(map[string]string),
		forwardingEnabled: true,
		now:               time.Now,
	}
}

func dialProxy(t *testing.T, s *Server) (net.Conn, error) {
	t.Helper()
	return net.DialTimeout("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(s.port)), 2*time.Second)
}

// waitForListening polls until the port is accepting, so the test does not race the goroutine
// that opens it.
func waitForListening(t *testing.T, s *Server) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		conn, err := dialProxy(t, s)
		if err == nil {
			_ = conn.Close()
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("the proxy never started accepting connections")
}

func waitForRefused(t *testing.T, s *Server) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		conn, err := dialProxy(t, s)
		if err != nil {
			return
		}
		_ = conn.Close()
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("the port was still accepting connections after forwarding was switched off")
}

// The point of the master switch: "disabled" has to mean nothing can connect, not that requests
// are answered with a refusal.
func TestSwitchingForwardingOffClosesTheListener(t *testing.T) {
	s := newListenerTestServer(t)
	go func() {
		_ = s.ListenAndServe()
	}()
	waitForListening(t, s)

	if !s.IsRunning() {
		t.Fatal("IsRunning() is false while the listener is accepting")
	}

	if err := s.UpdateConfig(Config{ForwardingEnabled: false}); err != nil {
		t.Fatalf("switch forwarding off: %v", err)
	}

	waitForRefused(t, s)
	if s.IsRunning() {
		t.Error("IsRunning() still reports true after the listener closed")
	}
	if s.IsForwardingEnabled() {
		t.Error("IsForwardingEnabled() still reports true")
	}

	t.Run("switching it back on reopens the port", func(t *testing.T) {
		if err := s.UpdateConfig(Config{ForwardingEnabled: true}); err != nil {
			t.Fatalf("switch forwarding on: %v", err)
		}
		waitForListening(t, s)
		if !s.IsRunning() {
			t.Error("IsRunning() is false after the listener reopened")
		}
	})

	if err := s.UpdateConfig(Config{ForwardingEnabled: false}); err != nil {
		t.Fatalf("final switch off: %v", err)
	}
	waitForRefused(t, s)
}

// Forwarding off at startup must not bind the port at all, and must not look like a failure.
func TestListenAndServeDoesNothingWhenForwardingIsOff(t *testing.T) {
	s := newListenerTestServer(t)
	s.forwardingEnabled = false

	done := make(chan error, 1)
	go func() {
		done <- s.ListenAndServe()
	}()

	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("ListenAndServe returned an error for a deliberate off state: %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("ListenAndServe blocked instead of returning immediately")
	}

	if conn, err := dialProxy(t, s); err == nil {
		_ = conn.Close()
		t.Fatal("the port was bound even though forwarding is off")
	}
	if s.IsRunning() {
		t.Error("IsRunning() reports true without a listener")
	}
}

// Two enables in a row must not race into two binds; the second would fail with "address already
// in use" and read as a port conflict.
func TestConcurrentStartsBindOnlyOnce(t *testing.T) {
	s := newListenerTestServer(t)
	for range 5 {
		s.startForwarding()
	}
	waitForListening(t, s)

	s.stopForwarding()
	waitForRefused(t, s)
}

// An operator who had the proxy forwarding before this switch existed must still be forwarding
// after the upgrade: their persisted config has no such key.
func TestForwardingDefaultsToOnForConfigsWrittenBeforeTheSwitch(t *testing.T) {
	s := newListenerTestServer(t)
	s.forwardingEnabled = false

	legacy := `{
		"enabled": true,
		"discoveryEnabled": false,
		"interceptDomains": ["api.anthropic.com"],
		"xInitiatorOverride": {"enabled": false, "mode": "fixed_window", "durationSeconds": 300}
	}`
	if err := os.WriteFile(s.configPath, []byte(legacy), 0o644); err != nil {
		t.Fatalf("write legacy config: %v", err)
	}

	if err := s.loadConfig(); err != nil {
		t.Fatalf("load legacy config: %v", err)
	}
	if !s.IsForwardingEnabled() {
		t.Fatal("a config without the key came back as forwarding disabled")
	}

	t.Run("a stored false is still honoured", func(t *testing.T) {
		stored := `{"enabled": true, "forwardingEnabled": false, "interceptDomains": []}`
		if err := os.WriteFile(s.configPath, []byte(stored), 0o644); err != nil {
			t.Fatalf("write config: %v", err)
		}
		if err := s.loadConfig(); err != nil {
			t.Fatalf("load config: %v", err)
		}
		if s.IsForwardingEnabled() {
			t.Fatal("a stored false was read as true")
		}
	})
}

// The switch has to survive a restart, which means it has to reach the file.
func TestForwardingSwitchIsPersisted(t *testing.T) {
	s := newListenerTestServer(t)
	if err := s.UpdateConfig(Config{ForwardingEnabled: false}); err != nil {
		t.Fatalf("switch forwarding off: %v", err)
	}

	data, err := os.ReadFile(s.configPath)
	if err != nil {
		t.Fatalf("read persisted config: %v", err)
	}
	var persisted struct {
		ForwardingEnabled *bool `json:"forwardingEnabled"`
	}
	if err := json.Unmarshal(data, &persisted); err != nil {
		t.Fatalf("unmarshal persisted config: %v", err)
	}
	if persisted.ForwardingEnabled == nil {
		t.Fatal("the persisted config has no forwardingEnabled key")
	}
	if *persisted.ForwardingEnabled {
		t.Fatal("the persisted config says forwarding is on")
	}
}
