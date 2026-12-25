package forwardproxy

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"maps"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/JillVernus/cc-bridge/internal/requestlog"
	"github.com/JillVernus/cc-bridge/internal/utils"
)

// Config holds proxy configuration; shared-storage account labels are persisted separately in the database.
type Config struct {
	Enabled bool `json:"enabled"`
	// ForwardingEnabled is the master switch. Enabled above only decides whether a matching
	// domain is MITM-intercepted — with it off the proxy still tunnels everything, which is why
	// the UI calls it "Intercept". This one closes the listener, so nothing can connect at all.
	//
	// Absent from configs written before it existed, where it must read as true: those
	// deployments were forwarding, and an upgrade is not the place to cut them off.
	ForwardingEnabled bool              `json:"forwardingEnabled"`
	DiscoveryEnabled  bool              `json:"discoveryEnabled"`
	InterceptDomains  []string          `json:"interceptDomains"`
	DomainAliases     map[string]string `json:"domainAliases"`
	// CodexAccountAliases gives each ChatGPT account ID a human label. The access token has no
	// name or email in it (those live in the id_token, which never leaves the client), so a
	// user-supplied alias is the only way to show "Personal" instead of a UUID.
	CodexAccountAliases  map[string]string        `json:"codexAccountAliases,omitempty"`
	ClaudeAccountAliases map[string]string        `json:"claudeAccountAliases,omitempty"`
	XInitiatorOverride   XInitiatorOverrideConfig `json:"xInitiatorOverride"`
}

// ServerConfig is passed to NewServer at startup.
type ServerConfig struct {
	Port             int
	BindAddress      string // e.g. "0.0.0.0" or "127.0.0.1"
	CertDir          string
	ConfigDir        string // directory for forward-proxy.json (e.g. ".config")
	InterceptDomains []string
	Enabled          bool
	// AllowPrivateDestinations relaxes the destination screen; see Server.allowPrivateDestinations.
	AllowPrivateDestinations bool
	RequestLogManager        *requestlog.Manager
	ConfigManager            ConfigProvider // for debug log config
}

// ConfigProvider is the interface needed for checking debug log config.
//
// The capture path deliberately does not consult the shared outbound header policy: that
// policy scrubs headers cc-bridge's own server picks up behind a reverse proxy, and here
// cc-bridge is not the origin. It stays available to the /v1* proxy handlers.
type ConfigProvider interface {
	IsDebugLogEnabled() bool
	GetDebugLogMaxBodySize() int
}

// Server is the HTTPS forward proxy.
type Server struct {
	certManager       *CertManager
	requestLogManager *requestlog.Manager
	configProvider    ConfigProvider
	discoveryStore    *DiscoveryStore
	httpClient        *http.Client // dedicated client for upstream requests (no proxy env vars)
	port              int
	bindAddress       string
	configPath        string

	configUpdateMu   sync.Mutex
	mu               sync.RWMutex
	interceptDomains map[string]bool
	domainAliases    map[string]string
	// codexAccountAliases maps a ChatGPT account ID to the label the operator gave it.
	codexAccountAliases     map[string]string
	subscriptionAliasesInDB bool
	enabled                 bool
	discoveryEnabled        bool
	running                 bool
	// forwardingEnabled is the master switch; see Config.ForwardingEnabled. It is read when
	// deciding whether to open the listener, never on the request path — a closed listener is
	// the enforcement, so there is no per-request check to forget.
	forwardingEnabled bool
	// allowPrivateDestinations switches off the destination screen for operators who genuinely
	// proxy to an internal host. Off by default: the screen is what stops this relay being used
	// as a pivot into loopback, RFC1918 and cloud metadata.
	allowPrivateDestinations bool

	// Subscription usage observed on intercepted traffic, keyed by ChatGPT account ID.
	// Guarded separately from mu: it is written from the capture path on every turn, while
	// mu is held across config reads and persistence.
	codexQuotaMu sync.RWMutex
	codexQuota   map[string]InterceptedCodexQuota

	// The same, for Claude traffic, keyed by Anthropic organization ID. Its own lock rather
	// than sharing the Codex one: the two are written independently, on responses from
	// different upstreams.
	claudeQuotaMu sync.RWMutex
	claudeQuota   map[string]InterceptedClaudeQuota

	// Listener lifecycle, guarded separately from mu: Serve blocks for as long as the listener
	// lives, and mu is taken on every request that passes through it.
	listenerMu sync.Mutex
	httpServer *http.Server

	xInitiatorOverride         XInitiatorOverrideConfig
	xInitiatorDomainState      map[string]time.Time
	xInitiatorQuotaDomainState map[string]xInitiatorQuotaState
	xInitiatorCostDomainState  map[string]xInitiatorCostState
	nextXInitiatorCostWindowID uint64
	now                        func() time.Time
}

type ConfigSnapshot struct {
	Config  Config
	Runtime XInitiatorOverrideRuntimeStatus
	Running bool
	Port    int
}

// NewServer creates a new forward proxy server.
func NewServer(cfg ServerConfig) (*Server, error) {
	certMgr, err := NewCertManager(cfg.CertDir)
	if err != nil {
		return nil, fmt.Errorf("init cert manager: %w", err)
	}

	configDir := cfg.ConfigDir
	if configDir == "" {
		configDir = ".config"
	}
	configPath := filepath.Join(configDir, "forward-proxy.json")
	discoveryPath := filepath.Join(configDir, "forward-proxy-discovery.json")

	bindAddr := cfg.BindAddress
	if bindAddr == "" {
		bindAddr = "0.0.0.0"
	}

	s := &Server{
		certManager:       certMgr,
		requestLogManager: cfg.RequestLogManager,
		configProvider:    cfg.ConfigManager,
		httpClient: &http.Client{
			Timeout: 10 * time.Minute,
			Transport: &http.Transport{
				Proxy: nil, // never use proxy env vars (we ARE the proxy)
				// Without this the transport injects its own Accept-Encoding: gzip when the
				// client sent none, and transparently decodes the result. The capture path
				// forwards the client's Accept-Encoding verbatim and decodes only the tee'd
				// copy, so the transport has to stay out of it.
				DisableCompression:    true,
				MaxIdleConns:          100,
				MaxIdleConnsPerHost:   10,
				IdleConnTimeout:       90 * time.Second,
				TLSHandshakeTimeout:   10 * time.Second,
				ResponseHeaderTimeout: 30 * time.Second,
				ExpectContinueTimeout: 1 * time.Second,
				ForceAttemptHTTP2:     true,
			},
		},
		port:             cfg.Port,
		bindAddress:      bindAddr,
		configPath:       configPath,
		interceptDomains: make(map[string]bool),
		domainAliases:    make(map[string]string),
		enabled:          cfg.Enabled,
		// On by default: reaching here at all means FORWARD_PROXY_ENABLED was not false, and
		// that env var is what decides whether the proxy exists. A persisted config may switch
		// this off below.
		forwardingEnabled:          true,
		allowPrivateDestinations:   cfg.AllowPrivateDestinations,
		xInitiatorDomainState:      make(map[string]time.Time),
		xInitiatorQuotaDomainState: make(map[string]xInitiatorQuotaState),
		xInitiatorCostDomainState:  make(map[string]xInitiatorCostState),
		now:                        time.Now,
	}

	s.httpClient.Transport.(*http.Transport).DialContext = s.destinationDialer().DialContext

	discoveryStore, err := NewDiscoveryStore(discoveryPath)
	if err != nil {
		return nil, fmt.Errorf("init discovery store: %w", err)
	}
	s.discoveryStore = discoveryStore

	// Try to load persisted config, fall back to env defaults only when absent.
	if err := s.loadConfig(); err != nil {
		if !os.IsNotExist(err) {
			return nil, fmt.Errorf("load persisted config: %w", err)
		}

		// No persisted config yet — use startup defaults
		for _, d := range cfg.InterceptDomains {
			s.interceptDomains[strings.ToLower(strings.TrimSpace(d))] = true
		}
		s.enabled = cfg.Enabled
		// Persist the initial config
		if err := s.saveConfig(); err != nil {
			log.Printf("[fwd-proxy] failed to persist initial config: %v", err)
		}
	}

	// Standalone legacy managers retain their original file-based configuration contract.
	if s.requestLogManager != nil && s.requestLogManager.IsUsingSharedDB() {
		if err := s.requestLogManager.ImportLegacySubscriptionAliases(s.codexAccountAliases); err != nil {
			return nil, fmt.Errorf("import account labels: %w", err)
		}
		s.subscriptionAliasesInDB = true
	}

	// Subscription snapshots are observational, so a missing or unreadable row is not fatal:
	// the next intercepted turn repopulates it.
	if err := s.loadInterceptedCodexQuotas(); err != nil && !os.IsNotExist(err) {
		log.Printf("[fwd-proxy] failed to load Codex quota snapshots: %v", err)
	}
	if err := s.loadInterceptedClaudeQuotas(); err != nil && !os.IsNotExist(err) {
		log.Printf("[fwd-proxy] failed to load Claude quota snapshots: %v", err)
	}

	return s, nil
}

// ServeHTTP handles incoming proxy requests.
// Supports both CONNECT tunneling (standard HTTPS proxy) and
// plain HTTP forwarding (for clients that send absolute-URL requests to the proxy).
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodConnect {
		s.handleConnect(w, r)
		return
	}
	// Plain HTTP forward proxy — client sends full URL (e.g. POST https://host/path)
	if r.URL.IsAbs() {
		s.handleHTTPForward(w, r)
		return
	}
	http.Error(w, "Not a proxy request", http.StatusBadRequest)
}

func (s *Server) handleConnect(w http.ResponseWriter, r *http.Request) {
	targetHost := r.Host
	// Ensure host:port format
	if !strings.Contains(targetHost, ":") {
		targetHost = targetHost + ":443"
	}

	hostOnly := targetHost
	if h, _, err := net.SplitHostPort(targetHost); err == nil {
		hostOnly = h
	}

	// Screened before anything is dialled: an unauthenticated proxy that will connect anywhere
	// is a pivot into loopback, RFC1918 and the cloud metadata service.
	if err := s.checkDestinationAllowed(r.Context(), hostOnly); err != nil {
		log.Printf("[fwd-proxy] refused CONNECT to %s: %v", targetHost, err)
		http.Error(w, "Destination not allowed", http.StatusForbidden)
		return
	}

	s.mu.RLock()
	intercept := s.enabled && s.interceptDomains[strings.ToLower(hostOnly)]
	enabled := s.enabled
	s.mu.RUnlock()

	if intercept {
		log.Printf("[fwd-proxy] MITM intercept for %s", hostOnly)
		s.recordDiscovery(DiscoveryEvent{
			Host:        hostOnly,
			Port:        extractPort(targetHost, "443"),
			Transport:   DiscoveryTransportConnect,
			Intercepted: true,
			Method:      http.MethodConnect,
		})
		s.handleMITMConnect(w, r, targetHost, hostOnly)
	} else {
		log.Printf("[fwd-proxy] blind tunnel for %s (enabled=%v, domainMatch=%v)", hostOnly, enabled, s.interceptDomains[strings.ToLower(hostOnly)])
		s.recordDiscovery(DiscoveryEvent{
			Host:        hostOnly,
			Port:        extractPort(targetHost, "443"),
			Transport:   DiscoveryTransportConnect,
			Intercepted: false,
			Method:      http.MethodConnect,
		})
		s.handleBlindTunnel(w, r, targetHost)
	}
}

func (s *Server) handleBlindTunnel(w http.ResponseWriter, _ *http.Request, targetAddr string) {
	upstreamConn, err := s.destinationDialer().Dial("tcp", targetAddr)
	if err != nil {
		http.Error(w, fmt.Sprintf("Failed to connect to %s: %v", targetAddr, err), http.StatusBadGateway)
		return
	}
	defer upstreamConn.Close()

	// Hijack client connection first to avoid buffer flushing issues
	hijacker, ok := w.(http.Hijacker)
	if !ok {
		http.Error(w, "Hijacking not supported", http.StatusInternalServerError)
		return
	}

	clientConn, _, err := hijacker.Hijack()
	if err != nil {
		log.Printf("[fwd-proxy] hijack error: %v", err)
		return
	}
	defer clientConn.Close()

	// Send 200 Connection Established directly to hijacked connection
	if _, err := clientConn.Write([]byte("HTTP/1.1 200 Connection Established\r\n\r\n")); err != nil {
		log.Printf("[fwd-proxy] failed to send 200 to client (blind tunnel): %v", err)
		return
	}

	// Bidirectional copy — wait for both directions to finish
	done := make(chan struct{}, 2)
	go func() {
		io.Copy(upstreamConn, clientConn)
		// Signal upstream we're done writing
		if tc, ok := upstreamConn.(*net.TCPConn); ok {
			tc.CloseWrite()
		}
		done <- struct{}{}
	}()
	go func() {
		io.Copy(clientConn, upstreamConn)
		// Signal client we're done writing
		if tc, ok := clientConn.(*net.TCPConn); ok {
			tc.CloseWrite()
		}
		done <- struct{}{}
	}()
	<-done
	<-done
}

// handleHTTPForward handles plain HTTP proxy requests where the client sends an absolute URL.
// The client sends "POST https://host/path HTTP/1.1" directly to the proxy.
// We forward the request over HTTPS to the upstream and stream the response back.
func (s *Server) handleHTTPForward(w http.ResponseWriter, r *http.Request) {
	hostOnly := r.URL.Hostname()
	port := r.URL.Port()
	if port == "" {
		port = "443"
	}

	if err := s.checkDestinationAllowed(r.Context(), hostOnly); err != nil {
		log.Printf("[fwd-proxy] refused HTTP forward to %s: %v", hostOnly, err)
		http.Error(w, "Destination not allowed", http.StatusForbidden)
		return
	}

	s.mu.RLock()
	intercept := s.enabled && s.interceptDomains[strings.ToLower(hostOnly)]
	s.mu.RUnlock()

	log.Printf("[fwd-proxy] HTTP forward (absolute URL) for %s (intercept=%v)", hostOnly, intercept)
	capturable := intercept && isAIEndpoint(r.URL.Path)
	s.recordDiscovery(DiscoveryEvent{
		Host:           hostOnly,
		Port:           port,
		Transport:      DiscoveryTransportHTTPForward,
		Intercepted:    intercept,
		Captured:       capturable,
		Method:         r.Method,
		Path:           r.URL.Path,
		RequestHeaders: r.Header.Clone(),
		SeenAt:         time.Now(),
	})

	startTime := time.Now()

	// Non-AI paths on intercepted domains: forward raw without body capture or logging.
	if intercept && !capturable {
		stripProxyOnlyHeaders(r.Header)
		suppressDefaultUserAgent(r.Header)
		stripUpgradeHeadersForTransport(r.Header)
		upstreamURL := r.URL.String()
		upstreamReq, err := http.NewRequestWithContext(r.Context(), r.Method, upstreamURL, r.Body)
		if err != nil {
			http.Error(w, "Bad request: "+err.Error(), http.StatusBadRequest)
			return
		}
		upstreamReq.Header = r.Header.Clone()
		upstreamReq.ContentLength = r.ContentLength

		resp, err := s.httpClient.Do(upstreamReq)
		if err != nil {
			http.Error(w, "Upstream error: "+err.Error(), http.StatusBadGateway)
			return
		}
		defer resp.Body.Close()

		for key, values := range resp.Header {
			if isHopByHopHeader(key) {
				continue
			}
			for _, v := range values {
				w.Header().Add(key, v)
			}
		}
		w.WriteHeader(resp.StatusCode)
		io.Copy(w, resp.Body)
		return
	}

	// Read request body eagerly for metadata extraction (same as normal proxy path).
	// This ensures the body is fully captured before forwarding.
	var reqBody []byte
	var bodyReader io.Reader
	if r.Body != nil && intercept {
		bodyBytes, err := io.ReadAll(r.Body)
		r.Body.Close()
		if err != nil {
			log.Printf("[fwd-proxy] read request body error: %v", err)
			http.Error(w, "Failed to read request body", http.StatusBadRequest)
			return
		}
		reqBody = bodyBytes
		bodyReader = bytes.NewReader(bodyBytes)
	} else {
		bodyReader = r.Body
	}

	// Capture path: forward the client's headers verbatim apart from the ones addressed
	// to the proxy hop. Accept-Encoding included — the tee decodes whatever encoding the
	// upstream picks instead of suppressing compression.
	// Done on r.Header directly so both the forwarded clone and debug logs match.
	stripProxyOnlyHeaders(r.Header)
	suppressDefaultUserAgent(r.Header)
	stripUpgradeHeadersForTransport(r.Header)
	if intercept && requiresPlaintextCapture(r.URL.Path) {
		r.Header.Set("Accept-Encoding", "identity")
	}

	originalXInitiator := strings.TrimSpace(r.Header.Get("X-Initiator"))
	var windowedCostWindow xInitiatorCostWindowRef
	if intercept {
		_, windowedCostWindow = s.applyXInitiatorOverrideWithWindow(hostOnly, r.Header)
	}
	effectiveXInitiator := strings.TrimSpace(r.Header.Get("X-Initiator"))

	captureReqBody := decodedNonCodeiumRequestBody(r, reqBody)

	// Create pending log entry before forwarding (makes request visible in UI immediately)
	var pendingLogID string
	var reqInfo *codeiumRequestInfo
	if s.requestLogManager != nil && intercept {
		providerDisplayName := s.resolveInterceptedProviderName(hostOnly)
		var pendingLog *requestlog.RequestLog
		pendingLog, reqInfo = createInterceptedPendingLog(r, startTime, providerDisplayName, captureReqBody, originalXInitiator, effectiveXInitiator, hostOnly)
		if err := s.requestLogManager.Add(pendingLog); err != nil {
			log.Printf("[fwd-proxy] failed to create pending log: %v", err)
		} else {
			pendingLogID = pendingLog.ID
		}
	}

	// Build upstream request
	upstreamURL := r.URL.String()
	upstreamReq, err := http.NewRequestWithContext(r.Context(), r.Method, upstreamURL, bodyReader)
	if err != nil {
		http.Error(w, "Bad request: "+err.Error(), http.StatusBadRequest)
		return
	}
	upstreamReq.Header = r.Header.Clone()
	upstreamReq.ContentLength = r.ContentLength

	// Forward to upstream (use dedicated client — no proxy env vars, HTTP/2 enabled)
	resp, err := s.httpClient.Do(upstreamReq)
	if err != nil {
		http.Error(w, "Upstream error: "+err.Error(), http.StatusBadGateway)
		return
	}
	defer resp.Body.Close()

	// Copy response headers (excluding hop-by-hop)
	for key, values := range resp.Header {
		if isHopByHopHeader(key) {
			continue
		}
		for _, v := range values {
			w.Header().Add(key, v)
		}
	}

	if !intercept {
		// Not intercepted — forward as-is
		w.WriteHeader(resp.StatusCode)
		io.Copy(w, resp.Body)
		return
	}

	s.observeSubscriptionIdentity(r, resp.Header, pendingLogID)
	s.observeCodexQuotaHeaders(r.Header, resp.Header, hostOnly)
	s.observeAnthropicQuotaHeaders(resp.Header, hostOnly)

	// Intercepted — tee the response for metric extraction
	isSSE := strings.Contains(resp.Header.Get("Content-Type"), "text/event-stream")
	// Capture response body for debug logging
	var respCapture bytes.Buffer
	const maxCapture = 10 * 1024 * 1024

	if isSSE {
		kind := detectInterceptedRequestKind(r.URL.Path)
		requestModel, _ := extractInterceptedRequestMeta(kind.logType, r.URL.Path, captureReqBody)
		parser := newInterceptedStreamParser(r.URL.Path, requestModel)
		resp.Body = wrapTerminalSSEResponseBody(r.URL.Path, resp.Body)

		w.WriteHeader(resp.StatusCode)

		// Tee to parser for metrics, and capture for debug
		var respWriter io.Writer
		if parser != nil && s.isDebugEnabled() {
			respWriter = io.MultiWriter(parser, &limitedWriter{w: &respCapture, remaining: maxCapture})
		} else if parser != nil {
			respWriter = parser
		} else if s.isDebugEnabled() {
			respWriter = &limitedWriter{w: &respCapture, remaining: maxCapture}
		}
		// The client receives the raw upstream bytes; only the tee'd copy is decoded.
		decoder := newDecodingTee(responseContentEncoding(resp.Header), respWriter)
		tee := io.Reader(resp.Body)
		if respWriter != nil {
			tee = io.TeeReader(resp.Body, decoder)
		}

		// Flush SSE data as it arrives if the writer supports it
		if flusher, ok := w.(http.Flusher); ok {
			buf := make([]byte, 4096)
			for {
				n, readErr := tee.Read(buf)
				if n > 0 {
					w.Write(buf[:n])
					flusher.Flush()
				}
				if readErr != nil {
					break
				}
			}
		} else {
			io.Copy(w, tee)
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

		record := createInterceptedCompletionRecord(r.URL.Path, forwardProxyChannelNameForRequest(r), usage, resp.StatusCode, startTime, endTime, s.resolveInterceptedProviderName(hostOnly), firstTokenTime)
		record.SubscriptionAccountKey = subscriptionAccountKey(r, resp.Header)
		s.finalizeInterceptedCompletionRecord(pendingLogID, hostOnly, windowedCostWindow, record)
		if s.requestLogManager != nil && pendingLogID != "" {
			s.saveDebugLog(pendingLogID, r, reqBody, resp.StatusCode, debugLogResponseHeaders(resp.Header), respCapture.Bytes(), reqInfo)
		}
	} else {
		// The client receives the raw upstream bytes; only the tee'd copy is decoded.
		decoder := newDecodingTee(responseContentEncoding(resp.Header), &limitedWriter{w: &respCapture, remaining: maxCapture})
		tee := io.TeeReader(resp.Body, decoder)

		w.WriteHeader(resp.StatusCode)
		io.Copy(w, tee)
		// Flush the decoder before reading the capture buffer.
		_ = decoder.Close()

		endTime := time.Now()
		kind := detectInterceptedRequestKind(r.URL.Path)
		var requestModel string
		if kind.logType != codeiumLogType {
			requestModel, _ = extractInterceptedRequestMeta(kind.logType, r.URL.Path, captureReqBody)
		}
		usage := parseInterceptedJSONResponse(r.URL.Path, requestModel, respCapture.Bytes())

		record := createInterceptedCompletionRecord(r.URL.Path, forwardProxyChannelNameForRequest(r), usage, resp.StatusCode, startTime, endTime, s.resolveInterceptedProviderName(hostOnly), nil)
		record.SubscriptionAccountKey = subscriptionAccountKey(r, resp.Header)
		record.Stream = false
		s.finalizeInterceptedCompletionRecord(pendingLogID, hostOnly, windowedCostWindow, record)
		if s.requestLogManager != nil && pendingLogID != "" {
			s.saveDebugLog(pendingLogID, r, reqBody, resp.StatusCode, debugLogResponseHeaders(resp.Header), respCapture.Bytes(), reqInfo)
		}
	}
}

// GetConfig returns the current forward proxy configuration.
func (s *Server) GetConfig() Config {
	if s == nil {
		return Config{}
	}

	s.mu.RLock()
	defer s.mu.RUnlock()

	return s.getConfigLocked()
}

func (s *Server) GetConfigSnapshot() ConfigSnapshot {
	if s == nil {
		return ConfigSnapshot{}
	}

	s.mu.RLock()
	defer s.mu.RUnlock()

	return ConfigSnapshot{
		Config:  s.getConfigLocked(),
		Runtime: s.getXInitiatorOverrideRuntimeStatusLocked(),
		Running: s.running,
		Port:    s.port,
	}
}

func (s *Server) getConfigLocked() Config {
	domains := make([]string, 0, len(s.interceptDomains))
	for d := range s.interceptDomains {
		domains = append(domains, d)
	}
	sort.Strings(domains)
	overrideCfg := normalizeXInitiatorOverrideConfig(s.xInitiatorOverride)
	codexAliases, claudeAliases := s.subscriptionAliasMaps()
	return Config{
		Enabled:              s.enabled,
		ForwardingEnabled:    s.forwardingEnabled,
		DiscoveryEnabled:     s.discoveryEnabled,
		InterceptDomains:     domains,
		DomainAliases:        cloneAliasMap(s.domainAliases),
		CodexAccountAliases:  codexAliases,
		ClaudeAccountAliases: claudeAliases,
		XInitiatorOverride:   overrideCfg,
	}
}

func (s *Server) GetDiscoveryEntries() []DiscoveryEntry {
	if s == nil || s.discoveryStore == nil {
		return nil
	}
	return s.discoveryStore.List()
}

func (s *Server) ClearDiscoveryEntries() error {
	if s == nil || s.discoveryStore == nil {
		return nil
	}
	return s.discoveryStore.Clear()
}

// UpdateConfig updates the forward proxy configuration and persists it.
// Persists first from the new config; only applies in-memory changes on successful save.
func (s *Server) UpdateConfig(cfg Config) error {
	s.configUpdateMu.Lock()
	defer s.configUpdateMu.Unlock()
	// Build the new domain set
	newDomains := make(map[string]bool)
	cleanedDomains := make([]string, 0, len(cfg.InterceptDomains))
	for _, d := range cfg.InterceptDomains {
		trimmed := strings.ToLower(strings.TrimSpace(d))
		if trimmed != "" {
			newDomains[trimmed] = true
			cleanedDomains = append(cleanedDomains, trimmed)
		}
	}
	sort.Strings(cleanedDomains)
	normalizedAliases := normalizeDomainAliases(cfg.DomainAliases)
	normalizedAccountAliases := normalizeCodexAccountAliases(cfg.CodexAccountAliases)

	// Persist the new config to disk first (from immutable snapshot, no lock needed)
	persistCfg := Config{
		Enabled:             cfg.Enabled,
		ForwardingEnabled:   cfg.ForwardingEnabled,
		DiscoveryEnabled:    cfg.DiscoveryEnabled,
		InterceptDomains:    cleanedDomains,
		DomainAliases:       normalizedAliases,
		CodexAccountAliases: normalizedAccountAliases,
		XInitiatorOverride:  cfg.XInitiatorOverride,
	}
	if err := validateXInitiatorOverrideConfig(persistCfg.XInitiatorOverride); err != nil {
		return err
	}
	persistCfg.XInitiatorOverride = normalizeXInitiatorOverrideConfig(persistCfg.XInitiatorOverride)
	aliasChanges := make(map[string]map[string]string)
	if s.subscriptionAliasesInDB && (cfg.CodexAccountAliases != nil || cfg.ClaudeAccountAliases != nil) {
		aliases, err := s.requestLogManager.SubscriptionAccountAliases()
		if err != nil {
			return err
		}
		previousCodex, previousClaude := SplitSubscriptionAliases(aliases)
		if cfg.CodexAccountAliases != nil && !maps.Equal(previousCodex, normalizedAccountAliases) {
			aliasChanges["codex"] = normalizedAccountAliases
		}
		if cfg.ClaudeAccountAliases != nil {
			cleaned := normalizeCodexAccountAliases(cfg.ClaudeAccountAliases)
			if !maps.Equal(previousClaude, cleaned) {
				aliasChanges["claude"] = cleaned
			}
		}
	}
	if len(aliasChanges) == 0 {
		if err := s.persistConfig(persistCfg); err != nil {
			return err
		}
	} else {
		previousConfig := s.GetConfig()
		fileSaved := false
		err := s.requestLogManager.ReplaceSubscriptionAccountAliases(aliasChanges, func() error {
			if err := s.persistConfig(persistCfg); err != nil {
				return err
			}
			fileSaved = true
			return nil
		})
		if err != nil {
			if fileSaved {
				if restoreErr := s.persistConfig(previousConfig); restoreErr != nil {
					return fmt.Errorf("save account labels: %w; restore proxy config: %v", err, restoreErr)
				}
			}
			return err
		}
	}

	// Persist succeeded — now swap in-memory state
	s.mu.Lock()
	forwardingChanged := s.forwardingEnabled != cfg.ForwardingEnabled
	s.enabled = cfg.Enabled
	s.forwardingEnabled = cfg.ForwardingEnabled
	s.discoveryEnabled = cfg.DiscoveryEnabled
	s.interceptDomains = newDomains
	s.domainAliases = cloneAliasMap(normalizedAliases)
	s.codexAccountAliases = cloneAliasMap(normalizedAccountAliases)
	s.xInitiatorOverride = persistCfg.XInitiatorOverride
	s.xInitiatorDomainState = make(map[string]time.Time)
	s.xInitiatorQuotaDomainState = make(map[string]xInitiatorQuotaState)
	s.xInitiatorCostDomainState = make(map[string]xInitiatorCostState)
	s.mu.Unlock()

	// Outside the lock: opening a listener and closing one both block, and stopForwarding waits
	// on connections that are themselves taking mu.
	if forwardingChanged {
		if cfg.ForwardingEnabled {
			s.startForwarding()
		} else {
			s.stopForwarding()
		}
	}
	return nil
}

func (s *Server) recordDiscovery(event DiscoveryEvent) {
	if s == nil || s.discoveryStore == nil {
		return
	}
	if !s.IsDiscoveryEnabled() {
		return
	}
	// Single chokepoint for every discovery event, so the sentinel is filtered once rather
	// than at each call site — the MITM path records after header prep, the absolute-URL path
	// before it, and both must render the client's headers identically.
	if cleaned, changed := headersWithoutBlankUserAgent(event.RequestHeaders); changed {
		event.RequestHeaders = cleaned
	}
	s.discoveryStore.Record(event)
}

func extractPort(hostport string, fallback string) string {
	if _, port, err := net.SplitHostPort(hostport); err == nil && strings.TrimSpace(port) != "" {
		return port
	}
	return fallback
}

func normalizeForwardProxyHost(host string) string {
	return strings.ToLower(strings.TrimSpace(host))
}

func normalizeDomainAliases(aliases map[string]string) map[string]string {
	normalized := make(map[string]string)
	for host, alias := range aliases {
		normalizedHost := normalizeForwardProxyHost(host)
		normalizedAlias := strings.TrimSpace(alias)
		if normalizedHost == "" || normalizedAlias == "" {
			continue
		}
		normalized[normalizedHost] = normalizedAlias
	}
	return normalized
}

// normalizeCodexAccountAliases keeps account IDs verbatim (they are opaque UUIDs, not hosts, so
// lower-casing them would be wrong) and drops blank entries, which is how the UI deletes one.
func normalizeCodexAccountAliases(aliases map[string]string) map[string]string {
	normalized := make(map[string]string)
	for accountID, alias := range aliases {
		trimmedID := strings.TrimSpace(accountID)
		trimmedAlias := strings.TrimSpace(alias)
		if trimmedID == "" || trimmedAlias == "" {
			continue
		}
		// Cut by runes, not bytes: a byte cut can split a multi-byte character and leave
		// invalid UTF-8 in the config file.
		if runes := []rune(trimmedAlias); len(runes) > maxCodexAccountAliasLength {
			trimmedAlias = string(runes[:maxCodexAccountAliasLength])
		}
		normalized[trimmedID] = trimmedAlias
	}
	return normalized
}

// cloneAliasMap copies any string map used for labels — domains and Codex account IDs alike.
func cloneAliasMap(aliases map[string]string) map[string]string {
	if len(aliases) == 0 {
		return map[string]string{}
	}
	cloned := make(map[string]string, len(aliases))
	for host, alias := range aliases {
		cloned[host] = alias
	}
	return cloned
}

func (s *Server) resolveInterceptedProviderName(hostOnly string) string {
	s.mu.RLock()
	resolved := resolveInterceptedProviderNameFromAliases(s.domainAliases, hostOnly)
	s.mu.RUnlock()
	return resolved
}

func resolveInterceptedProviderNameFromAliases(domainAliases map[string]string, hostOnly string) string {
	normalizedHost := normalizeForwardProxyHost(hostOnly)
	if normalizedHost == "" {
		return ""
	}
	alias := strings.TrimSpace(domainAliases[normalizedHost])
	if alias != "" {
		return alias
	}
	return normalizedHost
}

// GetCertManager returns the certificate manager for CA cert download.
func (s *Server) GetCertManager() *CertManager {
	return s.certManager
}

// isDebugEnabled checks if debug logging is enabled via the config provider.
func (s *Server) isDebugEnabled() bool {
	if s.configProvider == nil {
		return false
	}
	return s.configProvider.IsDebugLogEnabled()
}

// saveDebugLog saves request/response data for debug inspection. reqInfo is
// the once-decoded Codeium request when the capture path already decoded it;
// nil for other protocols (and then a Codeium body would be decoded here).
func (s *Server) saveDebugLog(requestID string, req *http.Request, reqBody []byte, respStatus int, respHeaders http.Header, respBody []byte, reqInfo *codeiumRequestInfo) {
	if s.requestLogManager == nil {
		return
	}

	maxBodySize := -1 // Header-only by default; bodies require debug logging to be enabled.
	if s.isDebugEnabled() {
		maxBodySize = 1024 * 1024 // 1MB default
	}
	if maxBodySize >= 0 && s.configProvider != nil {
		if size := s.configProvider.GetDebugLogMaxBodySize(); size > 0 {
			maxBodySize = size
		}
	}

	// Same reasoning as recordDiscovery: the debug log must show what the client sent, not the
	// sentinel. Copy rather than mutate — the caller's request is still in flight.
	if cleaned, changed := headersWithoutBlankUserAgent(req.Header); changed {
		reqCopy := *req
		reqCopy.Header = cleaned
		req = &reqCopy
	}

	// Protobuf bodies are stored as a decoded JSON rendering so the debug view
	// stays readable; the raw wire bytes are not JSON-safe to store verbatim.
	// The decoded document carries the wire sizes itself (wire_bytes), and the
	// entry's size fields are corrected to the wire sizes below.
	isCodeium := detectInterceptedRequestKind(req.URL.Path).logType == codeiumLogType
	var reqWireBytes, respWireBytes int
	if isCodeium {
		reqWireBytes = len(reqBody)
		respWireBytes = len(respBody)
		if reqInfo != nil {
			if decoded := codeiumRequestDebugDoc(reqInfo); decoded != nil {
				reqBody = decoded
			}
		} else if decoded := codeiumRequestDebugJSON(reqBody, req.Header.Get("Content-Encoding")); decoded != nil {
			reqBody = decoded
		}
		if decoded := codeiumResponseDebugJSON(respBody, respHeaders.Get("Content-Type")); decoded != nil {
			respBody = decoded
		}
	} else if maxBodySize >= 0 {
		req, reqBody = decodeRequestForCapture(req, reqBody)
	}

	entry := requestlog.CreateDebugLogEntry(requestID, req, reqBody, respStatus, respHeaders, respBody, maxBodySize)
	if isCodeium {
		entry.RequestBodySize = reqWireBytes
		entry.ResponseBodySize = respWireBytes
	}
	if err := s.requestLogManager.AddDebugLog(entry); err != nil {
		log.Printf("[fwd-proxy] failed to save debug log: %v", err)
	}
}

// UsesDatabaseAccountAliases identifies the shared-storage label contract; nil maps mean unchanged.
func (s *Server) UsesDatabaseAccountAliases() bool {
	return s.subscriptionAliasesInDB
}

// IsEnabled returns whether the proxy intercept is currently enabled.
func (s *Server) IsEnabled() bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.enabled
}

// IsForwardingEnabled returns whether the master switch is on, i.e. whether the proxy should be
// listening at all. IsEnabled above is about interception, not about forwarding.
func (s *Server) IsForwardingEnabled() bool {
	if s == nil {
		return false
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.forwardingEnabled
}

// IsDiscoveryEnabled returns whether discovery recording is enabled.
func (s *Server) IsDiscoveryEnabled() bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.discoveryEnabled
}

// IsRunning returns whether the proxy listener is actually running.
func (s *Server) IsRunning() bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.running
}

// GetPort returns the configured proxy port.
func (s *Server) GetPort() int {
	return s.port
}

func (s *Server) loadConfig() error {
	data, err := os.ReadFile(s.configPath)
	if err != nil {
		return err
	}
	var raw struct {
		XInitiatorOverride json.RawMessage `json:"xInitiatorOverride"`
		// A pointer, so an absent key is distinguishable from a stored false. Configs written
		// before the master switch existed have no key and must come back as enabled.
		ForwardingEnabled *bool `json:"forwardingEnabled"`
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	var cfg Config
	if err := json.Unmarshal(data, &cfg); err != nil {
		return err
	}
	s.enabled = cfg.Enabled
	s.forwardingEnabled = raw.ForwardingEnabled == nil || *raw.ForwardingEnabled
	s.discoveryEnabled = cfg.DiscoveryEnabled
	s.interceptDomains = make(map[string]bool)
	for _, d := range cfg.InterceptDomains {
		trimmed := normalizeForwardProxyHost(d)
		if trimmed != "" {
			s.interceptDomains[trimmed] = true
		}
	}
	s.domainAliases = normalizeDomainAliases(cfg.DomainAliases)
	s.codexAccountAliases = normalizeCodexAccountAliases(cfg.CodexAccountAliases)
	if shouldDefaultLegacyQuotaOverrideTimes(cfg.XInitiatorOverride, raw.XInitiatorOverride) {
		cfg.XInitiatorOverride.OverrideTimes = 1
	}
	if shouldDefaultLegacyCostTotalCost(cfg.XInitiatorOverride, raw.XInitiatorOverride) {
		cfg.XInitiatorOverride.TotalCost = 1
	}
	if err := validateXInitiatorOverrideConfig(cfg.XInitiatorOverride); err != nil {
		return err
	}
	s.xInitiatorOverride = cfg.XInitiatorOverride
	// Don't reset state maps — load persisted state instead
	if err := s.loadState(); err != nil {
		if !os.IsNotExist(err) {
			log.Printf("[fwd-proxy] failed to load state: %v", err)
		}
		// Initialize empty if no state file
		s.xInitiatorDomainState = make(map[string]time.Time)
		s.xInitiatorQuotaDomainState = make(map[string]xInitiatorQuotaState)
		s.xInitiatorCostDomainState = make(map[string]xInitiatorCostState)
	}
	return nil
}

const xInitiatorStateSettingsKey = "forward_proxy_state"

type xInitiatorPersistedState struct {
	DomainState      map[string]time.Time            `json:"domainState"`
	QuotaDomainState map[string]xInitiatorQuotaState `json:"quotaDomainState"`
	CostDomainState  map[string]xInitiatorCostState  `json:"costDomainState"`
	NextCostWindowID uint64                          `json:"nextCostWindowID"`
}

func (s *Server) loadState() error {
	if s.requestLogManager == nil {
		return fmt.Errorf("requestLogManager not initialized")
	}

	db := s.requestLogManager.GetDB()
	var stateJSON string
	err := db.QueryRow(
		loadSettingsRowQuery(s.requestLogManager.Dialect()), xInitiatorStateSettingsKey,
	).Scan(&stateJSON)
	if err == sql.ErrNoRows {
		// No state yet, initialize empty
		return os.ErrNotExist
	}
	if err != nil {
		return err
	}

	var state xInitiatorPersistedState
	if err := json.Unmarshal([]byte(stateJSON), &state); err != nil {
		return err
	}
	s.xInitiatorDomainState = state.DomainState
	s.xInitiatorQuotaDomainState = state.QuotaDomainState
	s.xInitiatorCostDomainState = state.CostDomainState
	s.nextXInitiatorCostWindowID = state.NextCostWindowID
	if s.xInitiatorDomainState == nil {
		s.xInitiatorDomainState = make(map[string]time.Time)
	}
	if s.xInitiatorQuotaDomainState == nil {
		s.xInitiatorQuotaDomainState = make(map[string]xInitiatorQuotaState)
	}
	if s.xInitiatorCostDomainState == nil {
		s.xInitiatorCostDomainState = make(map[string]xInitiatorCostState)
	}
	return nil
}

func (s *Server) saveState() error {
	if s.requestLogManager == nil {
		return fmt.Errorf("requestLogManager not initialized")
	}

	state := xInitiatorPersistedState{
		DomainState:      s.xInitiatorDomainState,
		QuotaDomainState: s.xInitiatorQuotaDomainState,
		CostDomainState:  s.xInitiatorCostDomainState,
		NextCostWindowID: s.nextXInitiatorCostWindowID,
	}
	data, err := json.Marshal(state)
	if err != nil {
		return err
	}

	if err := s.saveSettingsRow(xInitiatorStateSettingsKey, string(data)); err != nil {
		// Every caller fires and forgets, so this log is the only signal that the state is not
		// actually surviving a restart.
		log.Printf("[fwd-proxy] failed to persist x-initiator state: %v", err)
		return err
	}
	return nil
}

func shouldDefaultLegacyQuotaOverrideTimes(cfg XInitiatorOverrideConfig, raw json.RawMessage) bool {
	if cfg.Mode != XInitiatorOverrideModeWindowedQuota {
		return false
	}
	return isMissingXInitiatorOverrideField(raw, "overrideTimes")
}

func shouldDefaultLegacyCostTotalCost(cfg XInitiatorOverrideConfig, raw json.RawMessage) bool {
	if cfg.Mode != XInitiatorOverrideModeWindowedCost {
		return false
	}
	return isMissingXInitiatorOverrideField(raw, "totalCost")
}

func isMissingXInitiatorOverrideField(raw json.RawMessage, fieldName string) bool {
	if len(raw) == 0 {
		return false
	}

	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil {
		return false
	}
	_, exists := fields[fieldName]
	return !exists
}

func (s *Server) saveConfig() error {
	cfg := s.GetConfig()
	return s.persistConfig(cfg)
}

// persistConfig writes the given config to disk without touching in-memory state.
func (s *Server) persistConfig(cfg Config) error {
	if s.requestLogManager != nil && s.requestLogManager.IsUsingSharedDB() {
		cfg.CodexAccountAliases = nil
		cfg.ClaudeAccountAliases = nil
	}
	data, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}
	dir := filepath.Dir(s.configPath)
	if err := os.MkdirAll(dir, 0755); err != nil {
		return err
	}
	return os.WriteFile(s.configPath, data, 0644)
}

// hopByHopHeaders are HTTP/1.1 hop-by-hop headers that must not be forwarded by proxies (RFC 2616 §13.5.1).
var hopByHopHeaders = map[string]bool{
	"Connection":          true,
	"Keep-Alive":          true,
	"Proxy-Authenticate":  true,
	"Proxy-Authorization": true,
	"Proxy-Connection":    true,
	"Te":                  true,
	"Trailer":             true,
	"Transfer-Encoding":   true,
	"Upgrade":             true,
}

// proxyOnlyHeaders are addressed to the proxy itself rather than the upstream.
// Forwarding Proxy-Authorization would leak the client's proxy credential upstream.
var proxyOnlyHeaders = []string{"Proxy-Authorization", "Proxy-Connection"}

// stripUpgradeHeadersForTransport drops upgrade negotiation from a request that is about
// to go out through net/http, which cannot carry it: the client hands back the 101 with an
// empty body and the frames are stranded, and a stray Upgrade header with no matching
// Connection token makes the HTTP/2 transport fail the request outright ("http2: invalid
// Upgrade request header"), turning it into a 502.
//
// Only the absolute-URL path needs this. HTTPS clients reach upstreams through CONNECT,
// and that path relays upgrades properly via relayUpgradedConnection.
func stripUpgradeHeadersForTransport(h http.Header) {
	if strings.TrimSpace(h.Get("Upgrade")) == "" {
		return
	}
	h.Del("Upgrade")
	h.Del("Connection")
}

// stripProxyOnlyHeaders removes the headers meant for the proxy hop in place.
//
// The capture path deliberately forwards everything else verbatim, including the
// remaining hop-by-hop headers: Connection/Keep-Alive/Te/Upgrade are genuine client
// headers, and the MITM tunnel holds one upstream connection per client connection, so
// passing them through matches reality. Transfer-Encoding and Trailer need no handling
// because http.ReadRequest moves them out of the header map into req.TransferEncoding
// and req.Write re-derives the framing.
func stripProxyOnlyHeaders(h http.Header) {
	for _, header := range proxyOnlyHeaders {
		h.Del(header)
	}
}

// suppressDefaultUserAgent stops net/http from inventing a User-Agent for a client that sent
// none. Both http.Request.Write (MITM path) and http.Transport (absolute-URL path) substitute
// "Go-http-client/1.1" for an absent User-Agent, which adds a header the client never sent and
// announces the proxy as a Go program.
//
// Go's Request.write consults Header.has("User-Agent") rather than the value, so an entry with
// a blank value suppresses the header entirely. A User-Agent the client actually sent is left
// alone.
func suppressDefaultUserAgent(h http.Header) {
	if h == nil {
		return
	}
	if _, ok := h["User-Agent"]; !ok {
		h.Set("User-Agent", "")
	}
}

// headersWithoutBlankUserAgent returns h without the blank User-Agent sentinel that
// suppressDefaultUserAgent inserts, and reports whether anything was removed.
//
// The sentinel is a net/http wire-level artifact: it exists only to stop the default being
// written, and is never sent. Recording it would put a header in the audit trail that the
// client never sent — the same injection this change removes from the wire, relocated to the
// log. Anything else under User-Agent, including a genuinely empty value the client sent as
// one of several, is left alone.
func headersWithoutBlankUserAgent(h http.Header) (http.Header, bool) {
	values, ok := h["User-Agent"]
	if !ok || len(values) != 1 || values[0] != "" {
		return h, false
	}
	clone := h.Clone()
	clone.Del("User-Agent")
	return clone, true
}

// isHopByHopHeader returns true if the header name is a hop-by-hop header.
func isHopByHopHeader(name string) bool {
	return hopByHopHeaders[http.CanonicalHeaderKey(name)]
}
