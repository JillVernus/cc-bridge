package forwardproxy

import (
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"time"
)

// The proxy relays for anything that can reach its port and asks for no credentials, so "disabled"
// has to mean the port is gone — not that requests are answered with a refusal. A bound port that
// replies is still a service to probe, and a per-request check is one more thing to forget on a
// new code path. Closing the listener is the whole enforcement: there is nothing to connect to.
//
// This is a different switch from Config.Enabled, which only decides whether a matching domain is
// MITM-intercepted; with that off the proxy still tunnels everything.

// ListenAndServe opens the proxy listener and blocks while it serves. It returns nil when the
// listener was closed deliberately — either by the master switch, in which case the enable path
// reopens it on its own goroutine, or because forwarding was already off at startup.
func (s *Server) ListenAndServe() error {
	if !s.IsForwardingEnabled() {
		log.Printf("[fwd-proxy] not listening: forwarding is switched off in the forward proxy settings")
		return nil
	}
	return s.serve()
}

// serve binds the port and serves until the listener is closed. Returns nil for a deliberate
// close, so a caller cannot mistake the master switch for a failure.
func (s *Server) serve() error {
	addr := fmt.Sprintf("%s:%d", s.bindAddress, s.port)
	srv := &http.Server{
		Addr:         addr,
		Handler:      s,
		ReadTimeout:  5 * time.Minute,
		WriteTimeout: 10 * time.Minute,
		IdleTimeout:  2 * time.Minute,
	}

	// The listener is opened under the lock so two enables cannot race into two binds, one of
	// which would fail with "address already in use" and look like a port conflict.
	s.listenerMu.Lock()
	if s.httpServer != nil {
		s.listenerMu.Unlock()
		return nil
	}
	listener, err := net.Listen("tcp", addr)
	if err != nil {
		s.listenerMu.Unlock()
		return fmt.Errorf("listen on %s: %w", addr, err)
	}
	s.httpServer = srv
	s.listenerMu.Unlock()

	s.setRunning(true)
	log.Printf("✅ Forward proxy listening on %s", addr)

	err = srv.Serve(listener)

	s.listenerMu.Lock()
	// Only if it is still ours: stopForwarding may already have cleared it, and a later enable
	// may already have put its own server there.
	if s.httpServer == srv {
		s.httpServer = nil
	}
	s.listenerMu.Unlock()
	s.setRunning(false)

	if errors.Is(err, http.ErrServerClosed) {
		return nil
	}
	return err
}

// startForwarding reopens the listener after the master switch is turned back on. It returns
// immediately; serve blocks for the listener's whole life.
func (s *Server) startForwarding() {
	go func() {
		if err := s.serve(); err != nil {
			log.Printf("⚠️ Forward proxy failed to start listening: %v", err)
		}
	}()
}

// stopForwarding closes the listener and every connection running through it.
//
// Close, not Shutdown: a switch meant to cut off access has to take effect when it is flipped,
// and Shutdown waits for in-flight requests — here those are CONNECT tunnels that a Codex session
// holds open for hours, so it would wait about that long.
func (s *Server) stopForwarding() {
	s.listenerMu.Lock()
	srv := s.httpServer
	s.httpServer = nil
	s.listenerMu.Unlock()

	if srv == nil {
		return
	}
	if err := srv.Close(); err != nil {
		log.Printf("[fwd-proxy] closing the listener: %v", err)
	}
	log.Printf("[fwd-proxy] listener closed: forwarding is switched off, port %d is no longer bound", s.port)
}

func (s *Server) setRunning(running bool) {
	s.mu.Lock()
	s.running = running
	s.mu.Unlock()
}
