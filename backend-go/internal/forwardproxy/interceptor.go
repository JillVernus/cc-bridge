package forwardproxy

import (
	"bufio"
	"bytes"
	"crypto/tls"
	"io"
	"log"
	"net"
	"net/http"
	"strings"
	"time"

	"github.com/JillVernus/cc-bridge/internal/utils"
)

// handleMITMConnect performs TLS MITM interception for configured domains.
func (s *Server) handleMITMConnect(w http.ResponseWriter, _ *http.Request, targetAddr, hostOnly string) {
	// Hijack client connection
	hijacker, ok := w.(http.Hijacker)
	if !ok {
		http.Error(w, "Hijacking not supported", http.StatusInternalServerError)
		return
	}

	clientRawConn, _, err := hijacker.Hijack()
	if err != nil {
		log.Printf("[fwd-proxy] hijack error: %v", err)
		return
	}
	defer clientRawConn.Close()

	// Send 200 Connection Established directly to hijacked connection
	if _, err := clientRawConn.Write([]byte("HTTP/1.1 200 Connection Established\r\n\r\n")); err != nil {
		log.Printf("[fwd-proxy] failed to send 200 to client: %v", err)
		return
	}

	// Get TLS cert for the target host
	tlsCert, err := s.certManager.GetCertForHost(hostOnly)
	if err != nil {
		log.Printf("[fwd-proxy] cert generation error for %s: %v", hostOnly, err)
		return
	}

	// TLS handshake with client (we act as server)
	clientTLSConn := tls.Server(clientRawConn, &tls.Config{
		Certificates: []tls.Certificate{*tlsCert},
	})
	if err := clientTLSConn.Handshake(); err != nil {
		log.Printf("[fwd-proxy] client TLS handshake error for %s: %v", hostOnly, err)
		return
	}
	defer clientTLSConn.Close()

	// TLS dial to real upstream
	upstreamTLSConn, err := tls.DialWithDialer(
		&net.Dialer{Timeout: 10 * time.Second},
		"tcp",
		targetAddr,
		&tls.Config{
			ServerName: hostOnly,
		},
	)
	if err != nil {
		log.Printf("[fwd-proxy] upstream TLS dial error for %s: %v", targetAddr, err)
		return
	}
	defer upstreamTLSConn.Close()

	// HTTP request loop (keep-alive) — break on any upstream error
	clientReader := bufio.NewReader(clientTLSConn)
	upstreamReader := bufio.NewReader(upstreamTLSConn)
	for {
		req, err := http.ReadRequest(clientReader)
		if err != nil {
			if err != io.EOF {
				log.Printf("[fwd-proxy] read request error: %v", err)
			}
			return
		}

		// Set the host for the upstream request
		req.URL.Scheme = "https"
		req.URL.Host = targetAddr
		req.RequestURI = "" // Must be empty for client requests

		// Capture path: forward the client's headers verbatim apart from the ones
		// addressed to the proxy hop. Accept-Encoding included — the tee decodes
		// whatever encoding the upstream picks instead of suppressing compression.
		stripProxyOnlyHeaders(req.Header)
		if requiresPlaintextCapture(req.URL.Path) {
			req.Header.Set("Accept-Encoding", "identity")
		}

		// A protocol upgrade (Codex opens a WebSocket on GET /v1/responses) cannot be
		// captured: after the 101 the connection carries frames, not HTTP messages, so
		// http.ReadResponse hands back an empty body and the request loop would choke on
		// the client's first frame. Hand the whole connection over to a blind relay.
		if isUpgradeRequest(req) {
			s.relayUpgradedConnection(clientTLSConn, upstreamTLSConn, clientReader, upstreamReader, req, hostOnly)
			return
		}

		if err := s.proxyRequest(clientTLSConn, upstreamTLSConn, upstreamReader, req, hostOnly); err != nil {
			log.Printf("[fwd-proxy] proxy request error, closing tunnel: %v", err)
			return
		}
	}
}

// isUpgradeRequest reports whether the request asks to switch protocols, per RFC 7230
// §6.7: a non-empty Upgrade header plus "upgrade" listed in Connection.
func isUpgradeRequest(req *http.Request) bool {
	if req == nil {
		return false
	}
	if strings.TrimSpace(req.Header.Get("Upgrade")) == "" {
		return false
	}
	return headerListContainsToken(req.Header, "Connection", "upgrade")
}

// headerListContainsToken reports whether a comma-separated header list holds token,
// compared case-insensitively.
func headerListContainsToken(h http.Header, name string, token string) bool {
	for _, value := range h.Values(name) {
		for _, part := range strings.Split(value, ",") {
			if strings.EqualFold(strings.TrimSpace(part), token) {
				return true
			}
		}
	}
	return false
}

// relayUpgradedConnection forwards an upgrade request verbatim and then pipes bytes both
// ways for the rest of the connection's life, with no parsing, capture, or rewriting.
//
// Reads come off the buffered readers rather than the raw conns so bytes already buffered
// by the request loop are not lost. Returning after either direction ends is deliberate:
// the caller's deferred Closes then unblock the other copy.
func (s *Server) relayUpgradedConnection(
	clientConn net.Conn,
	upstreamConn net.Conn,
	clientReader *bufio.Reader,
	upstreamReader *bufio.Reader,
	req *http.Request,
	hostOnly string,
) {
	s.recordDiscovery(DiscoveryEvent{
		Host:           hostOnly,
		Port:           extractPort(req.URL.Host, "443"),
		Transport:      DiscoveryTransportMITM,
		Intercepted:    false, // upgraded connections are relayed, never captured
		Method:         req.Method,
		Path:           req.URL.Path,
		RequestHeaders: req.Header.Clone(),
		SeenAt:         time.Now(),
	})

	log.Printf("[fwd-proxy] relaying %s upgrade for %s%s without capture", req.Header.Get("Upgrade"), hostOnly, req.URL.Path)

	if err := req.Write(upstreamConn); err != nil {
		log.Printf("[fwd-proxy] write upgrade request error: %v", err)
		return
	}

	done := make(chan struct{}, 2)
	go func() {
		_, _ = io.Copy(upstreamConn, clientReader)
		done <- struct{}{}
	}()
	go func() {
		_, _ = io.Copy(clientConn, upstreamReader)
		done <- struct{}{}
	}()
	<-done
}

// isAIEndpoint returns true if the request path looks like an AI API endpoint
// that should be captured for request logging and metric extraction.
// Non-AI paths (health checks, static assets, etc.) are forwarded raw through
// the MITM tunnel without body capture, reducing overhead.
func isAIEndpoint(path string) bool {
	lower := strings.ToLower(path)
	return strings.Contains(lower, "/v1/messages") ||
		strings.Contains(lower, "/chat/completions") ||
		strings.Contains(lower, "/v1/responses") ||
		strings.Contains(lower, "/v1/embeddings") ||
		strings.Contains(lower, "/v1/completions") ||
		strings.Contains(lower, ":generatecontent") ||
		strings.Contains(lower, ":streamgeneratecontent") ||
		strings.Contains(lower, "/v1/gemini")
}

// proxyRequest forwards a single HTTP request and its response, optionally parsing the response.
// Returns an error if the tunnel should be closed (upstream I/O failure).
// upstreamReader must be reused across the keep-alive connection lifecycle.
func (s *Server) proxyRequest(clientConn io.Writer, upstreamConn net.Conn, upstreamReader *bufio.Reader, req *http.Request, hostOnly string) error {
	startTime := time.Now()
	s.recordDiscovery(DiscoveryEvent{
		Host:           hostOnly,
		Port:           extractPort(req.URL.Host, "443"),
		Transport:      DiscoveryTransportMITM,
		Intercepted:    true,
		Method:         req.Method,
		Path:           req.URL.Path,
		RequestHeaders: req.Header.Clone(),
		SeenAt:         startTime,
	})

	// Non-AI paths: forward raw through the MITM tunnel without body capture or logging.
	if !isAIEndpoint(req.URL.Path) {
		if err := req.Write(upstreamConn); err != nil {
			return err
		}
		resp, err := http.ReadResponse(upstreamReader, req)
		if err != nil {
			return err
		}
		defer resp.Body.Close()
		s.forwardResponse(clientConn, resp)
		return nil
	}

	// Read request body eagerly for metadata extraction (matches normal proxy path).
	// metadata.user_id is at the end of the JSON body, after tool schemas and system
	// prompts that can exceed 64KB, so we must capture the full body.
	var reqBody []byte
	if req.Body != nil {
		bodyBytes, err := io.ReadAll(req.Body)
		req.Body.Close()
		if err != nil {
			return err
		}
		reqBody = bodyBytes
		req.Body = io.NopCloser(bytes.NewReader(bodyBytes))
	}

	originalXInitiator := strings.TrimSpace(req.Header.Get("X-Initiator"))
	_, windowedCostWindow := s.applyXInitiatorOverrideWithWindow(hostOnly, req.Header)
	effectiveXInitiator := strings.TrimSpace(req.Header.Get("X-Initiator"))

	// Create pending log entry before forwarding (makes request visible in UI immediately)
	var pendingLogID string
	if s.requestLogManager != nil {
		providerDisplayName := s.resolveInterceptedProviderName(hostOnly)
		pendingLog := createInterceptedPendingLog(req, startTime, providerDisplayName, reqBody, originalXInitiator, effectiveXInitiator, hostOnly)
		if err := s.requestLogManager.Add(pendingLog); err != nil {
			log.Printf("[fwd-proxy] failed to create pending log: %v", err)
		} else {
			pendingLogID = pendingLog.ID
		}
	}

	if err := req.Write(upstreamConn); err != nil {
		return err
	}

	// Read response from upstream (reuse persistent reader)
	resp, err := http.ReadResponse(upstreamReader, req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	isSSE := strings.Contains(resp.Header.Get("Content-Type"), "text/event-stream")

	s.mu.RLock()
	proxyEnabled := s.enabled
	s.mu.RUnlock()

	if isSSE && proxyEnabled {
		s.proxySSEResponse(clientConn, resp, req, hostOnly, windowedCostWindow, startTime, reqBody, pendingLogID)
	} else if proxyEnabled {
		s.proxyJSONResponse(clientConn, resp, req, hostOnly, windowedCostWindow, startTime, reqBody, pendingLogID)
	} else {
		s.forwardResponse(clientConn, resp)
	}
	return nil
}

// proxySSEResponse tees an SSE response through a best-effort parser while forwarding to the client.
// Uses resp.Write() to preserve correct HTTP transfer framing (chunked encoding, etc.).
func (s *Server) proxySSEResponse(clientConn io.Writer, resp *http.Response, req *http.Request, hostOnly string, windowedCostWindow xInitiatorCostWindowRef, startTime time.Time, reqBody []byte, pendingLogID string) {
	kind := detectInterceptedRequestKind(req.URL.Path)
	requestModel, _ := extractInterceptedRequestMeta(kind.logType, req.URL.Path, reqBody)
	parser := newInterceptedStreamParser(req.URL.Path, requestModel)
	resp.Body = wrapTerminalSSEResponseBody(req.URL.Path, resp.Body)

	// Tee the response body: resp.Write reads and forwards to client,
	// TeeReader copies bytes to parser for metric extraction.
	// Also capture response bytes for debug logging.
	var respCapture bytes.Buffer
	const maxCapture = 10 * 1024 * 1024
	var teeWriter io.Writer
	if parser != nil && s.isDebugEnabled() {
		teeWriter = io.MultiWriter(parser, &limitedWriter{w: &respCapture, remaining: maxCapture})
	} else if parser != nil {
		teeWriter = parser
	} else if s.isDebugEnabled() {
		teeWriter = &limitedWriter{w: &respCapture, remaining: maxCapture}
	}
	// The client receives the raw upstream bytes; only the tee'd copy is decoded.
	decoder := newDecodingTee(responseContentEncoding(resp.Header), teeWriter)
	if teeWriter != nil {
		resp.Body = &teeReadCloser{Reader: io.TeeReader(resp.Body, decoder), Closer: resp.Body}
	}

	if err := resp.Write(clientConn); err != nil {
		log.Printf("[fwd-proxy] write SSE response error: %v", err)
	}
	// Flush the decoder before reading parser usage or the capture buffer.
	_ = decoder.Close()

	endTime := time.Now()
	var usage *utils.StreamUsage
	var firstTokenTime *time.Time
	if parser != nil {
		usage = parser.GetUsage()
		firstTokenTime = parser.GetFirstTokenTime()
	}

	record := createInterceptedCompletionRecord(req.URL.Path, usage, resp.StatusCode, startTime, endTime, s.resolveInterceptedProviderName(hostOnly), firstTokenTime)
	s.finalizeInterceptedCompletionRecord(pendingLogID, hostOnly, windowedCostWindow, record)
	if s.requestLogManager != nil && pendingLogID != "" {
		s.saveDebugLog(pendingLogID, req, reqBody, resp.StatusCode, debugLogResponseHeaders(resp.Header), respCapture.Bytes())
	}
}

// proxyJSONResponse handles non-streaming intercepted responses.
// Forwards the complete response to the client, captures up to 10MB for metric parsing.
func (s *Server) proxyJSONResponse(clientConn io.Writer, resp *http.Response, req *http.Request, hostOnly string, windowedCostWindow xInitiatorCostWindowRef, startTime time.Time, reqBody []byte, pendingLogID string) {
	// Tee the response body: resp.Write reads and forwards to client,
	// TeeReader copies bytes to limitedWriter for metric extraction
	var captureBuf bytes.Buffer
	const maxCapture = 10 * 1024 * 1024
	// The client receives the raw upstream bytes; only the tee'd copy is decoded.
	decoder := newDecodingTee(responseContentEncoding(resp.Header), &limitedWriter{w: &captureBuf, remaining: maxCapture})
	resp.Body = &teeReadCloser{Reader: io.TeeReader(resp.Body, decoder), Closer: resp.Body}

	if err := resp.Write(clientConn); err != nil {
		log.Printf("[fwd-proxy] write JSON response error: %v", err)
	}
	// Flush the decoder before reading the capture buffer.
	_ = decoder.Close()

	endTime := time.Now()
	kind := detectInterceptedRequestKind(req.URL.Path)
	requestModel, _ := extractInterceptedRequestMeta(kind.logType, req.URL.Path, reqBody)
	usage := parseInterceptedJSONResponse(req.URL.Path, requestModel, captureBuf.Bytes())

	record := createInterceptedCompletionRecord(req.URL.Path, usage, resp.StatusCode, startTime, endTime, s.resolveInterceptedProviderName(hostOnly), nil)
	record.Stream = false
	s.finalizeInterceptedCompletionRecord(pendingLogID, hostOnly, windowedCostWindow, record)
	if s.requestLogManager != nil && pendingLogID != "" {
		s.saveDebugLog(pendingLogID, req, reqBody, resp.StatusCode, debugLogResponseHeaders(resp.Header), captureBuf.Bytes())
	}
}

// forwardResponse writes a response as-is to the client without parsing.
// Uses resp.Write() to preserve correct HTTP transfer framing.
func (s *Server) forwardResponse(clientConn io.Writer, resp *http.Response) {
	if err := resp.Write(clientConn); err != nil {
		log.Printf("[fwd-proxy] write response error: %v", err)
	}
}

func isAnthropicEndpoint(path string) bool {
	return strings.HasPrefix(path, "/v1/messages") ||
		strings.HasPrefix(path, "/v1/complete") ||
		strings.HasSuffix(path, "/messages") ||
		strings.HasSuffix(path, "/complete")
}

// teeReadCloser wraps an io.Reader (typically a TeeReader) with the original body's Close method.
// This ensures the original response body is properly closed/drained after reading.
type teeReadCloser struct {
	io.Reader
	io.Closer
}

// limitedWriter writes up to `remaining` bytes to the underlying writer, then silently discards.
type limitedWriter struct {
	w         io.Writer
	remaining int64
}

func (lw *limitedWriter) Write(p []byte) (int, error) {
	if lw.remaining <= 0 {
		return len(p), nil // silently discard
	}
	n := int64(len(p))
	if n > lw.remaining {
		n = lw.remaining
	}
	written, err := lw.w.Write(p[:n])
	lw.remaining -= int64(written)
	if err != nil {
		return written, err
	}
	return len(p), nil // report full length consumed (discard overflow)
}
