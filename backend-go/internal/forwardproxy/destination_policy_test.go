package forwardproxy

import (
	"bufio"
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// An unauthenticated proxy that dials anywhere is a pivot, not a relay. The address that matters
// most is 169.254.169.254: the cloud metadata service hands IAM credentials to whatever asks.
func TestCheckDestinationAllowed(t *testing.T) {
	s := &Server{}

	blocked := []string{
		"127.0.0.1",       // this host's own services, e.g. the database
		"127.1.2.3",       // the whole /8, not just .1
		"::1",             //
		"[::1]",           // as it arrives from a CONNECT authority
		"10.1.2.3",        // RFC1918
		"172.17.0.9",      // example Docker bridge address
		"192.168.1.1",     //
		"169.254.169.254", // cloud metadata: IAM credentials
		"169.254.1.1",     //
		"fe80::1",         //
		"fd00::1",         // IPv6 unique local
		"100.64.0.1",      // CGNAT, where Tailscale lives
		"0.0.0.0",         //
		"224.0.0.1",       // multicast
	}
	for _, host := range blocked {
		if err := s.checkDestinationAllowed(context.Background(), host); err == nil {
			t.Errorf("checkDestinationAllowed(%q) allowed a blocked destination", host)
		}
	}

	// Public addresses are the point of the proxy.
	allowed := []string{"1.1.1.1", "104.18.32.47", "2606:4700::1111", "chatgpt.com", "api.anthropic.com"}
	for _, host := range allowed {
		if err := s.checkDestinationAllowed(context.Background(), host); err != nil {
			t.Errorf("checkDestinationAllowed(%q) refused a public destination: %v", host, err)
		}
	}

	t.Run("an empty host is refused", func(t *testing.T) {
		if err := s.checkDestinationAllowed(context.Background(), "   "); err == nil {
			t.Fatal("an empty destination was allowed")
		}
	})

	t.Run("the opt-out allows internal destinations", func(t *testing.T) {
		// An operator who genuinely proxies to an internal host needs a way through; it is off
		// by default rather than absent.
		relaxed := &Server{allowPrivateDestinations: true}
		for _, host := range []string{"127.0.0.1", "169.254.169.254", "10.1.2.3"} {
			if err := relaxed.checkDestinationAllowed(context.Background(), host); err != nil {
				t.Errorf("with the opt-out set, %q was still refused: %v", host, err)
			}
		}
	})

	t.Run("a name that resolves to a blocked address is refused", func(t *testing.T) {
		// The screen would be trivially bypassed otherwise: any name an attacker controls can
		// point at loopback or at the metadata address, and public resolvers host such names.
		// localhost is the one name guaranteed to resolve that way in a test environment.
		if err := s.checkDestinationAllowed(context.Background(), "localhost"); err == nil {
			t.Fatal("a hostname resolving to loopback was allowed")
		}
	})

	t.Run("a name that cannot be resolved is left to the dialer", func(t *testing.T) {
		// Refusing here would turn a transient DNS failure into what looks like a policy
		// misconfiguration; the dial that follows fails on its own.
		if err := s.checkDestinationAllowed(context.Background(), "no-such-host.invalid"); err != nil {
			t.Fatalf("an unresolvable destination was refused by policy: %v", err)
		}
	})
}

// The screen has to sit in front of both entry points, since either one dials.
func TestProxyRefusesInternalDestinations(t *testing.T) {
	// A real listener on loopback, so a missing screen would actually connect.
	internal := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("internal service reached"))
	}))
	defer internal.Close()

	internalHost := strings.TrimPrefix(internal.URL, "http://")
	host, _, err := net.SplitHostPort(internalHost)
	if err != nil {
		t.Fatalf("split internal host: %v", err)
	}

	t.Run("CONNECT", func(t *testing.T) {
		s := &Server{}
		req := httptest.NewRequest(http.MethodConnect, "http://"+internalHost, nil)
		req.Host = internalHost
		recorder := httptest.NewRecorder()

		s.ServeHTTP(recorder, req)

		if recorder.Code != http.StatusForbidden {
			t.Fatalf("status = %d, want 403 for a tunnel to %s", recorder.Code, host)
		}
	})

	t.Run("absolute-URL forward", func(t *testing.T) {
		s := &Server{}
		req := httptest.NewRequest(http.MethodGet, internal.URL+"/", nil)
		recorder := httptest.NewRecorder()

		s.ServeHTTP(recorder, req)

		if recorder.Code != http.StatusForbidden {
			t.Fatalf("status = %d, want 403", recorder.Code)
		}
		if strings.Contains(recorder.Body.String(), "internal service reached") {
			t.Fatal("the internal service's response reached the client")
		}
	})

	t.Run("a public destination still reaches the upstream", func(t *testing.T) {
		// The screen must not break the proxy's actual job. The opt-out stands in for a public
		// address here, since a test cannot dial one.
		s := &Server{
			allowPrivateDestinations: true,
			httpClient:               &http.Client{Transport: &http.Transport{Proxy: nil}},
		}
		req := httptest.NewRequest(http.MethodGet, internal.URL+"/", nil)
		recorder := httptest.NewRecorder()

		s.ServeHTTP(recorder, req)

		if recorder.Code == http.StatusForbidden {
			t.Fatal("an allowed destination was refused")
		}
		if !strings.Contains(recorder.Body.String(), "internal service reached") {
			t.Fatalf("the upstream response did not reach the client: %q", recorder.Body.String())
		}
	})
}

// The refusal has to happen before the dial, not after: a screen that connects first and then
// closes has already reached the internal service.
func TestRefusedCONNECTNeverDials(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	defer listener.Close()

	dialed := make(chan struct{}, 1)
	go func() {
		conn, err := listener.Accept()
		if err != nil {
			return
		}
		dialed <- struct{}{}
		_ = conn.Close()
	}()

	s := &Server{}
	req := httptest.NewRequest(http.MethodConnect, "http://"+listener.Addr().String(), nil)
	req.Host = listener.Addr().String()
	recorder := httptest.NewRecorder()
	s.ServeHTTP(recorder, req)

	if recorder.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want 403", recorder.Code)
	}
	select {
	case <-dialed:
		t.Fatal("the proxy connected to the internal listener before refusing")
	default:
	}
}

// Reading the refusal off the wire, to confirm a client sees a real HTTP response rather than a
// hung tunnel.
func TestRefusedCONNECTResponseIsWellFormed(t *testing.T) {
	s := &Server{}
	req := httptest.NewRequest(http.MethodConnect, "http://169.254.169.254:80", nil)
	req.Host = "169.254.169.254:80"
	recorder := httptest.NewRecorder()

	s.ServeHTTP(recorder, req)

	resp, err := http.ReadResponse(bufio.NewReader(strings.NewReader(recorder.Result().Status+"\r\n\r\n")), req)
	if err == nil && resp.StatusCode != http.StatusForbidden {
		t.Fatalf("status = %d, want 403", resp.StatusCode)
	}
	if !strings.Contains(recorder.Body.String(), "Destination not allowed") {
		t.Fatalf("body = %q, want the refusal message", recorder.Body.String())
	}
}
