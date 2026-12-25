package forwardproxy

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

// The name check runs before the connection and can be out of date, or skipped when the lookup
// fails, so the address being connected to has to be screened as well.
func TestDestinationDialerScreensTheDialedAddress(t *testing.T) {
	var reached atomic.Bool
	internal := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { reached.Store(true) }))
	defer internal.Close()
	_, port, err := net.SplitHostPort(strings.TrimPrefix(internal.URL, "http://"))
	if err != nil {
		t.Fatal(err)
	}

	s := &Server{}
	client := &http.Client{Transport: &http.Transport{DialContext: s.destinationDialer().DialContext}}
	for _, host := range []string{"127.0.0.1", "localhost"} { // localhost stands in for a name that now resolves inside
		if resp, err := client.Get("http://" + net.JoinHostPort(host, port)); err == nil {
			resp.Body.Close()
			t.Errorf("connected to %s", host)
		} else if !strings.Contains(err.Error(), "blocked network") {
			t.Errorf("%s: unexpected error %v", host, err)
		}
	}

	recorder := httptest.NewRecorder()
	s.handleBlindTunnel(recorder, nil, net.JoinHostPort("localhost", port))
	if recorder.Code != http.StatusBadGateway || reached.Load() {
		t.Errorf("tunnel: status %d, reached %v", recorder.Code, reached.Load())
	}

	s.allowPrivateDestinations = true
	conn, err := s.destinationDialer().DialContext(context.Background(), "tcp", net.JoinHostPort("127.0.0.1", port))
	if err != nil {
		t.Fatalf("the operator's opt-out was ignored: %v", err)
	}
	conn.Close()
}

func TestNewServerDialsThroughTheScreen(t *testing.T) {
	internal := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	defer internal.Close()
	dir := t.TempDir()
	s, err := NewServer(ServerConfig{CertDir: dir})
	if err != nil {
		t.Fatalf("new server: %v", err)
	}
	if resp, err := s.httpClient.Get(internal.URL); err == nil {
		resp.Body.Close()
		t.Fatal("the upstream client connected to loopback")
	} else if !strings.Contains(err.Error(), "blocked network") {
		t.Fatalf("unexpected error: %v", err)
	}
}
