package forwardproxy

import (
	"bufio"
	"bytes"
	"crypto/tls"
	"errors"
	"io"
	"log"
	"net"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/JillVernus/cc-bridge/internal/requestlog"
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

		// A protocol upgrade cannot be handled by this request loop: after the 101 the
		// connection carries frames, not HTTP messages, so http.ReadResponse hands back an
		// empty body and the loop would choke on the client's first frame. Hand the whole
		// connection over to the relay, which parses frames instead of HTTP messages.
		if prepareCapturedRequestHeaders(req) {
			s.relayUpgradedConnection(clientTLSConn, upstreamTLSConn, clientReader, upstreamReader, req, hostOnly)
			return
		}

		watch := newClientLivenessWatch(clientReader, clientTLSConn, upstreamTLSConn)
		err = s.proxyRequest(clientTLSConn, upstreamTLSConn, upstreamReader, req, hostOnly, watch)
		clientDead := watch.finish()
		if err != nil {
			if clientDead {
				log.Printf("[fwd-proxy] client disconnected mid-request to %s, closing tunnel", hostOnly)
			} else {
				log.Printf("[fwd-proxy] proxy request error, closing tunnel: %v", err)
			}
			return
		}
		if clientDead {
			return
		}
	}
}

// clientLivenessPoll is how often the in-flight client watcher re-arms its
// read deadline while waiting for client activity.
const clientLivenessPoll = 2 * time.Second

// clientLivenessWatch detects the client connection dying while a request is
// in flight and aborts the exchange by closing the upstream connection.
//
// Construction is inert: the goroutine starts at arm(), which proxyRequest
// calls only after req.Write has fully consumed and forwarded the request
// body. Arming earlier is wrong twice over — clientReader.Peek races the
// main goroutine's req.Body reads on the shared buffer, and the poll's
// SetReadDeadline fails any body read that stalls longer than the interval.
// While armed, the request loop is blocked inside proxyRequest on upstream
// I/O, so the watcher is the only reader of clientReader: a Peek returns new
// client bytes (a pipelined request, left buffered for the loop) or the
// connection's failure. finish() retires it before the loop reads the next
// request. Without it, a dead client leaves proxyRequest parked in
// http.ReadResponse/resp.Write until upstream times out — the pending
// request log row never finalizes and the tunnel leaks.
type clientLivenessWatch struct {
	clientReader *bufio.Reader
	clientConn   net.Conn
	upstreamConn net.Conn
	stop         chan struct{}
	done         chan struct{} // closed when the watcher goroutine exits
	armed        atomic.Bool
	dead         atomic.Bool
	stopOnce     sync.Once
}

func newClientLivenessWatch(clientReader *bufio.Reader, clientConn, upstreamConn net.Conn) *clientLivenessWatch {
	return &clientLivenessWatch{
		clientReader: clientReader,
		clientConn:   clientConn,
		upstreamConn: upstreamConn,
		stop:         make(chan struct{}),
		done:         make(chan struct{}),
	}
}

// arm starts the liveness goroutine. Callers must guarantee nothing else will
// read clientReader or the client conn while the watch is armed — in
// proxyRequest that is true once req.Write(upstreamConn) has returned.
func (w *clientLivenessWatch) arm() {
	if w == nil || !w.armed.CompareAndSwap(false, true) {
		return
	}
	go func() {
		defer close(w.done)
		for {
			// The deadline makes Peek interruptible so finish() can retire the
			// watcher before the request loop reads again. A timeout does not
			// poison a tls.Conn, and the deadline is cleared by finish().
			_ = w.clientConn.SetReadDeadline(time.Now().Add(clientLivenessPoll))
			_, err := w.clientReader.Peek(1)
			select {
			case <-w.stop:
				return
			default:
			}
			if err == nil {
				// Buffered client bytes (e.g. a pipelined request): the client
				// is alive. Peek cannot see a later disconnect behind buffered
				// data, so keep polling rather than blocking again.
				select {
				case <-w.stop:
					return
				case <-time.After(clientLivenessPoll):
					continue
				}
			}
			var ne net.Error
			if errors.As(err, &ne) && ne.Timeout() {
				continue
			}
			w.dead.Store(true)
			_ = w.upstreamConn.Close()
			return
		}
	}()
}

// finish retires the watcher, restores the client read deadline and reports
// whether the client connection was observed dead. Safe on a watch that was
// never armed, so non-watched paths can call it unconditionally.
func (w *clientLivenessWatch) finish() (clientDead bool) {
	if w == nil {
		return false
	}
	w.stopOnce.Do(func() { close(w.stop) })
	if w.armed.Load() {
		<-w.done
		_ = w.clientConn.SetReadDeadline(time.Time{})
	}
	return w.dead.Load()
}

// prepareCapturedRequestHeaders applies the capture path's header handling to a client request
// and reports whether it is a protocol upgrade, which must be relayed rather than captured.
//
// Headers are forwarded verbatim apart from the ones addressed to the proxy hop.
// Accept-Encoding included — the tee decodes whatever encoding the upstream picks instead of
// suppressing compression — except on the responses family, where the terminal-SSE cut needs
// plaintext (see requiresPlaintextCapture).
//
// The upgrade check comes first deliberately. A handshake has no response body for the
// decoding tee to read, so forcing "identity" on one buys nothing and only adds a header the
// client never sent. Codex opens its WebSocket on /backend-api/codex/responses, which
// requiresPlaintextCapture matches, so this ordering is what keeps that handshake faithful.
func prepareCapturedRequestHeaders(req *http.Request) (isUpgrade bool) {
	stripProxyOnlyHeaders(req.Header)
	suppressDefaultUserAgent(req.Header)

	if isUpgradeRequest(req) {
		return true
	}

	if requiresPlaintextCapture(req.URL.Path) {
		req.Header.Set("Accept-Encoding", "identity")
	}
	return false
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

// relayUpgradedConnection forwards an upgrade request and then pipes bytes both ways for the
// rest of the connection's life. Bytes are always relayed verbatim; when the upgrade is a
// WebSocket carrying a protocol we understand, a read-only tee parses frames alongside the
// copy so the exchange can be logged.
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
	capture := isCapturableWebSocketUpgrade(req) && s.requestLogManager != nil && s.IsEnabled()
	var costWindow xInitiatorCostWindowRef
	if capture {
		declinePermessageDeflate(req.Header)
		// Must happen before the handshake is forwarded: the override rewrites a header
		// the upstream is about to receive.
		_, costWindow = s.applyXInitiatorOverrideWithWindow(hostOnly, req.Header)
	}

	if err := req.Write(upstreamConn); err != nil {
		s.recordUpgradeDiscovery(req, hostOnly, false)
		log.Printf("[fwd-proxy] write upgrade request error: %v", err)
		return
	}

	// Reading the handshake response is only safe when we intend to capture: it must be
	// forwarded verbatim, and a blind relay has no reason to touch it at all.
	if capture {
		raw, resp, err := readHandshakeResponse(upstreamReader, req)
		if len(raw) > 0 {
			if _, werr := clientConn.Write(raw); werr != nil {
				s.recordUpgradeDiscovery(req, hostOnly, false)
				log.Printf("[fwd-proxy] write upgrade response error: %v", werr)
				return
			}
		}
		if err != nil {
			log.Printf("[fwd-proxy] %s%s: %v; relaying without capture", hostOnly, req.URL.Path, err)
			capture = false
		} else if reason := webSocketCaptureBlocker(resp); reason != "" {
			log.Printf("[fwd-proxy] not capturing %s%s: %s", hostOnly, req.URL.Path, reason)
			capture = false
		}
	}

	s.recordUpgradeDiscovery(req, hostOnly, capture)

	// Bytes are relayed from these readers either way. When capturing, an io.TeeReader
	// feeds a copy to the frame parser; the bytes written onward are unchanged.
	clientSource, upstreamSource := io.Reader(clientReader), io.Reader(upstreamReader)
	if capture {
		log.Printf("[fwd-proxy] capturing %s upgrade for %s%s", req.Header.Get("Upgrade"), hostOnly, req.URL.Path)
		tracker := newWSCaptureTracker(s, req, hostOnly, costWindow)
		defer tracker.finish()
		clientSource = io.TeeReader(clientReader, newWSFrameTee(tracker.observeClientMessage))
		upstreamSource = io.TeeReader(upstreamReader, newWSFrameTee(tracker.observeUpstreamMessage))
	} else {
		log.Printf("[fwd-proxy] relaying %s upgrade for %s%s without capture", req.Header.Get("Upgrade"), hostOnly, req.URL.Path)
	}

	done := make(chan struct{}, 2)
	go func() {
		_, _ = io.Copy(upstreamConn, clientSource)
		done <- struct{}{}
	}()
	go func() {
		_, _ = io.Copy(clientConn, upstreamSource)
		done <- struct{}{}
	}()
	<-done
}

// recordUpgradeDiscovery records a protocol upgrade. Intercepted is always true — the TLS
// session was MITM'd to see the request at all — while captured reports whether the frames
// that follow are actually being parsed into the request log.
func (s *Server) recordUpgradeDiscovery(req *http.Request, hostOnly string, captured bool) {
	s.recordDiscovery(DiscoveryEvent{
		Host:           hostOnly,
		Port:           extractPort(req.URL.Host, "443"),
		Transport:      DiscoveryTransportMITM,
		Intercepted:    true,
		Captured:       captured,
		Method:         req.Method,
		Path:           req.URL.Path,
		RequestHeaders: req.Header.Clone(),
		SeenAt:         time.Now(),
	})
}

// isAIEndpoint returns true if the request path looks like an AI API endpoint
// that should be captured for request logging and metric extraction.
// Non-AI paths (health checks, static assets, etc.) are forwarded raw through
// the MITM tunnel without body capture, reducing overhead.
//
// Anything detectInterceptedRequestKind can classify is capturable by definition — deferring
// to it keeps the two in lockstep. A hand-maintained copy of the patterns previously drifted:
// the gate matched only "/v1/responses" while the classifier matched "/responses", so Codex's
// ChatGPT endpoint (/backend-api/codex/responses) was classified but never captured.
func isAIEndpoint(path string) bool {
	if detectInterceptedRequestKind(path).logType != forwardProxyLogType {
		return true
	}

	// Capturable, but carry no usage protocol of their own, so the classifier has no
	// kind to report for them.
	lower := strings.ToLower(path)
	return strings.Contains(lower, "/v1/embeddings") ||
		strings.Contains(lower, "/v1/completions")
}

// proxyRequest forwards a single HTTP request and its response, optionally parsing the response.
// Returns an error if the tunnel should be closed (upstream I/O failure).
// upstreamReader must be reused across the keep-alive connection lifecycle.
func (s *Server) proxyRequest(clientConn io.Writer, upstreamConn net.Conn, upstreamReader *bufio.Reader, req *http.Request, hostOnly string, watch *clientLivenessWatch) error {
	startTime := time.Now()
	capturable := isAIEndpoint(req.URL.Path)
	s.recordDiscovery(DiscoveryEvent{
		Host:           hostOnly,
		Port:           extractPort(req.URL.Host, "443"),
		Transport:      DiscoveryTransportMITM,
		Intercepted:    true,
		Captured:       capturable,
		Method:         req.Method,
		Path:           req.URL.Path,
		RequestHeaders: req.Header.Clone(),
		SeenAt:         startTime,
	})

	// Non-AI paths: forward raw through the MITM tunnel without body capture or logging.
	if !capturable {
		if err := req.Write(upstreamConn); err != nil {
			return err
		}
		resp, err := http.ReadResponse(upstreamReader, req)
		if err != nil {
			return err
		}
		defer resp.Body.Close()

		// One exception: ChatGPT's quota endpoints are the only source of banked rate-limit
		// reset credits, and they are small JSON. Read them off a tee so the client still gets
		// the bytes verbatim. Never the /consume endpoint — see detectCodexUsageEndpoint.
		//
		// Re-checked against s.enabled for the same reason the capture path below does: a
		// tunnel opened while interception was on outlives the switch being turned off.
		usageKind := codexUsageEndpointNone
		if s.IsEnabled() {
			usageKind = detectCodexUsageEndpoint(req.URL.Path)
		}
		if usageKind == codexUsageEndpointNone {
			s.forwardResponse(clientConn, resp)
			return nil
		}

		var usageBody bytes.Buffer
		decoder := newDecodingTee(responseContentEncoding(resp.Header),
			&limitedWriter{w: &usageBody, remaining: maxCodexUsageEndpointBody})
		resp.Body = &teeReadCloser{Reader: io.TeeReader(resp.Body, decoder), Closer: resp.Body}
		s.forwardResponse(clientConn, resp)
		_ = decoder.Close()
		s.observeCodexUsageEndpointResponse(usageKind, req.Header, hostOnly, req.URL.Path, resp.StatusCode, usageBody.Bytes())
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

	captureReqBody := decodedNonCodeiumRequestBody(req, reqBody)

	// Create pending log entry before forwarding (makes request visible in UI immediately)
	var pendingLogID string
	var reqInfo *codeiumRequestInfo
	if s.requestLogManager != nil {
		providerDisplayName := s.resolveInterceptedProviderName(hostOnly)
		var pendingLog *requestlog.RequestLog
		pendingLog, reqInfo = createInterceptedPendingLog(req, startTime, providerDisplayName, captureReqBody, originalXInitiator, effectiveXInitiator, hostOnly)
		if err := s.requestLogManager.Add(pendingLog); err != nil {
			log.Printf("[fwd-proxy] failed to create pending log: %v", err)
		} else {
			pendingLogID = pendingLog.ID
		}
	}

	if err := req.Write(upstreamConn); err != nil {
		s.finalizeAbortedPendingLog(req, pendingLogID, reqInfo, hostOnly, windowedCostWindow, startTime, err, watch)
		return err
	}

	kind := detectInterceptedRequestKind(req.URL.Path)

	// The request (headers + body) is fully forwarded: nothing in this loop
	// reads clientReader again until the next request. Only the Codeium chat
	// path arms the client-liveness watcher — the observed failure mode is a
	// Devin stream whose client is gone while upstream holds the turn open
	// (its abort never reaches http.ReadResponse). Other providers keep the
	// disconnect semantics they have always had.
	if kind.logType == codeiumLogType {
		watch.arm()
	}

	// Read response from upstream (reuse persistent reader)
	resp, err := http.ReadResponse(upstreamReader, req)
	if err != nil {
		s.finalizeAbortedPendingLog(req, pendingLogID, reqInfo, hostOnly, windowedCostWindow, startTime, err, watch)
		return err
	}
	defer resp.Body.Close()

	isSSE := strings.Contains(resp.Header.Get("Content-Type"), "text/event-stream")

	s.mu.RLock()
	proxyEnabled := s.enabled
	s.mu.RUnlock()

	switch {
	case proxyEnabled && kind.logType == codeiumLogType && isCodeiumContentType(resp.Header.Get("Content-Type")):
		s.proxyCodeiumResponse(clientConn, resp, req, hostOnly, windowedCostWindow, startTime, reqBody, pendingLogID, reqInfo)
	case isSSE && proxyEnabled:
		s.proxySSEResponse(clientConn, resp, req, hostOnly, windowedCostWindow, startTime, reqBody, pendingLogID)
	case proxyEnabled:
		s.proxyJSONResponse(clientConn, resp, req, hostOnly, windowedCostWindow, startTime, reqBody, pendingLogID, reqInfo)
	default:
		s.forwardResponse(clientConn, resp)
	}
	return nil
}

// proxySSEResponse tees an SSE response through a best-effort parser while forwarding to the client.
// Uses resp.Write() to preserve correct HTTP transfer framing (chunked encoding, etc.).
func (s *Server) proxySSEResponse(clientConn io.Writer, resp *http.Response, req *http.Request, hostOnly string, windowedCostWindow xInitiatorCostWindowRef, startTime time.Time, reqBody []byte, pendingLogID string) {
	s.observeSubscriptionIdentity(req, resp.Header, pendingLogID)
	s.observeCodexQuotaHeaders(req.Header, resp.Header, hostOnly)
	s.observeAnthropicQuotaHeaders(resp.Header, hostOnly)

	kind := detectInterceptedRequestKind(req.URL.Path)
	requestModel, _ := extractInterceptedRequestMeta(kind.logType, req.URL.Path, decodedNonCodeiumRequestBody(req, reqBody))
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

	record := createInterceptedCompletionRecord(req.URL.Path, forwardProxyChannelNameForRequest(req), usage, resp.StatusCode, startTime, endTime, s.resolveInterceptedProviderName(hostOnly), firstTokenTime)
	record.SubscriptionAccountKey = subscriptionAccountKey(req, resp.Header)
	s.finalizeInterceptedCompletionRecord(pendingLogID, hostOnly, windowedCostWindow, record)
	if s.requestLogManager != nil && pendingLogID != "" {
		s.saveDebugLog(pendingLogID, req, reqBody, resp.StatusCode, debugLogResponseHeaders(resp.Header), respCapture.Bytes(), nil)
	}
}

// proxyJSONResponse handles non-streaming intercepted responses.
// Forwards the complete response to the client, captures up to 10MB for metric parsing.
func (s *Server) proxyJSONResponse(clientConn io.Writer, resp *http.Response, req *http.Request, hostOnly string, windowedCostWindow xInitiatorCostWindowRef, startTime time.Time, reqBody []byte, pendingLogID string, reqInfo *codeiumRequestInfo) {
	s.observeSubscriptionIdentity(req, resp.Header, pendingLogID)
	s.observeCodexQuotaHeaders(req.Header, resp.Header, hostOnly)
	s.observeAnthropicQuotaHeaders(resp.Header, hostOnly)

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
	var requestModel string
	if kind.logType != codeiumLogType {
		requestModel, _ = extractInterceptedRequestMeta(kind.logType, req.URL.Path, decodedNonCodeiumRequestBody(req, reqBody))
	}
	usage := parseInterceptedJSONResponse(req.URL.Path, requestModel, captureBuf.Bytes())

	record := createInterceptedCompletionRecord(req.URL.Path, forwardProxyChannelNameForRequest(req), usage, resp.StatusCode, startTime, endTime, s.resolveInterceptedProviderName(hostOnly), nil)
	record.SubscriptionAccountKey = subscriptionAccountKey(req, resp.Header)
	// A Codeium chat request that got a non-Connect response (an upstream
	// error page) still attributes its account from the protobuf body.
	if record.SubscriptionAccountKey == "" {
		record.SubscriptionAccountKey = reqInfo.subscriptionKey()
	}
	record.Stream = false
	s.finalizeInterceptedCompletionRecord(pendingLogID, hostOnly, windowedCostWindow, record)
	if s.requestLogManager != nil && pendingLogID != "" {
		s.saveDebugLog(pendingLogID, req, reqBody, resp.StatusCode, debugLogResponseHeaders(resp.Header), captureBuf.Bytes(), reqInfo)
	}
}

// finalizeAbortedPendingLog records Codeium exchanges that fail before response
// headers. Other providers' rows age out as timeouts so a retry after an idle
// upstream keep-alive closes doesn't inflate their error-rate statistics.
func (s *Server) finalizeAbortedPendingLog(req *http.Request, pendingLogID string, reqInfo *codeiumRequestInfo, hostOnly string, window xInitiatorCostWindowRef, startTime time.Time, cause error, watch *clientLivenessWatch) {
	if pendingLogID == "" || s.requestLogManager == nil || detectInterceptedRequestKind(req.URL.Path).logType != codeiumLogType {
		return
	}
	record := createInterceptedCompletionRecord(req.URL.Path, forwardProxyChannelNameForRequest(req), nil, 0, startTime, time.Now(), s.resolveInterceptedProviderName(hostOnly), nil)
	record.SubscriptionAccountKey = reqInfo.subscriptionKey()
	record.Status = requestlog.StatusError
	if watch != nil && watch.dead.Load() {
		record.Error = "client disconnected before upstream response"
	} else {
		record.Error = cause.Error()
	}
	if reqInfo != nil && reqInfo.err != nil {
		record.UpstreamError = "codeium decode: request decode failed: " + reqInfo.err.Error()
	}
	s.finalizeInterceptedCompletionRecord(pendingLogID, hostOnly, window, record)
}

// proxyCodeiumResponse tees a Connect-RPC/protobuf response (Devin CLI on
// server.codeium.com) through the Codeium stream parser while forwarding to the
// client. Structurally the same as proxySSEResponse — the client always
// receives the untouched wire bytes; only the tee'd copy is decoded.
//
// reqInfo is the once-decoded chat request from createInterceptedPendingLog;
// it may be nil when request logging is disabled, in which case the request
// side simply has nothing recorded.
func (s *Server) proxyCodeiumResponse(clientConn io.Writer, resp *http.Response, req *http.Request, hostOnly string, windowedCostWindow xInitiatorCostWindowRef, startTime time.Time, reqBody []byte, pendingLogID string, reqInfo *codeiumRequestInfo) {
	// The Codex/Anthropic quota-header and subscription observers are not
	// called here: Codeium responses carry none of those headers, so the
	// calls would be no-ops.

	parser := newCodeiumStreamParser(resp.Header.Get("Content-Type"))

	var respCapture bytes.Buffer
	const maxCapture = 10 * 1024 * 1024
	var teeWriter io.Writer = parser
	if s.isDebugEnabled() {
		teeWriter = io.MultiWriter(parser, &limitedWriter{w: &respCapture, remaining: maxCapture})
	}
	// The client receives the raw upstream bytes; only the tee'd copy is decoded.
	decoder := newDecodingTee(responseContentEncoding(resp.Header), teeWriter)
	resp.Body = &teeReadCloser{Reader: io.TeeReader(resp.Body, decoder), Closer: resp.Body}

	if err := resp.Write(clientConn); err != nil {
		log.Printf("[fwd-proxy] write connect response error: %v", err)
	}
	// Flush the decoder before reading parser usage or the capture buffer.
	_ = decoder.Close()
	parser.finish()

	endTime := time.Now()
	record := createInterceptedCompletionRecord(req.URL.Path, forwardProxyChannelNameForRequest(req), parser.GetUsage(), resp.StatusCode, startTime, endTime, s.resolveInterceptedProviderName(hostOnly), parser.GetFirstTokenTime())
	record.SubscriptionAccountKey = reqInfo.subscriptionKey()
	record.Stream = true
	record.Transport = "connect"
	// A Connect end-of-stream trailer can fail the RPC while HTTP still says
	// 200 — the log must show the failure, not just a green status.
	if msg := parser.EOSError(); msg != "" {
		record.Status = requestlog.StatusError
		record.Error = msg
	}
	// Decode failures never change the row's status — the RPC may have
	// succeeded from the client's point of view — but they must not be
	// silent either: the server log gets the details and the row carries a
	// marker explaining why its fields may be missing.
	var decodeNotes []string
	if reqInfo != nil && reqInfo.err != nil {
		decodeNotes = append(decodeNotes, "request decode failed: "+reqInfo.err.Error())
	}
	if err := parser.DecodeError(); err != nil {
		log.Printf("[fwd-proxy] codeium response decode failed path=%s wire_bytes=%d frames=%d: %v",
			req.URL.Path, parser.wireBytes, parser.frameCount, err)
		decodeNotes = append(decodeNotes, "response decode failed: "+err.Error())
	}
	if len(decodeNotes) > 0 {
		record.UpstreamError = "codeium decode: " + strings.Join(decodeNotes, "; ")
	}
	s.finalizeInterceptedCompletionRecord(pendingLogID, hostOnly, windowedCostWindow, record)
	if s.requestLogManager != nil && pendingLogID != "" {
		s.saveDebugLog(pendingLogID, req, reqBody, resp.StatusCode, debugLogResponseHeaders(resp.Header), respCapture.Bytes(), reqInfo)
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
