package httpclient

import (
	"crypto/tls"
	"fmt"
	"io"
	"net/http"
	"sync"
	"time"
)

// MaxBufferedResponseBytes bounds the decoded size of a response that is read into memory in full.
// It leaves room for several base64-encoded images in one response.
const MaxBufferedResponseBytes = 64 << 20

// cappedTransport applies MaxBufferedResponseBytes to every body handlers read in full: all
// responses of the standard client, and the error responses of the stream client. A successful
// stream is relayed piece by piece and stays unlimited. Reading past the limit returns an error.
type cappedTransport struct {
	base   http.RoundTripper
	stream bool
}

func (t cappedTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	resp, err := t.base.RoundTrip(req)
	if err != nil {
		return nil, err
	}
	if !t.stream || resp.StatusCode < 200 || resp.StatusCode >= 300 {
		resp.Body = LimitBody(resp.Body)
	}
	return resp, nil
}

// LimitBody applies MaxBufferedResponseBytes to a body about to be buffered in full.
func LimitBody(body io.ReadCloser) io.ReadCloser {
	return http.MaxBytesReader(nil, body, MaxBufferedResponseBytes)
}

// refuseRedirect returns a 3xx to the caller as it is, so an upstream cannot make the bridge
// fetch an address of its choosing. A channel's base URL must therefore be its final URL.
func refuseRedirect(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }

type ClientManager struct {
	mu      sync.RWMutex
	clients map[string]*http.Client
}

var globalManager = &ClientManager{
	clients: make(map[string]*http.Client),
}

func GetManager() *ClientManager {
	return globalManager
}

func (cm *ClientManager) GetStandardClient(timeout time.Duration, insecure bool, responseHeaderTimeout int) *http.Client {
	if responseHeaderTimeout <= 0 {
		responseHeaderTimeout = 30
	}
	key := fmt.Sprintf("standard-%d-%t-%d", timeout, insecure, responseHeaderTimeout)

	cm.mu.RLock()
	if client, ok := cm.clients[key]; ok {
		cm.mu.RUnlock()
		return client
	}
	cm.mu.RUnlock()

	cm.mu.Lock()
	defer cm.mu.Unlock()

	if client, ok := cm.clients[key]; ok {
		return client
	}

	transport := &http.Transport{
		MaxIdleConns:          100,
		MaxIdleConnsPerHost:   10,
		IdleConnTimeout:       90 * time.Second,
		DisableCompression:    false,
		TLSHandshakeTimeout:   10 * time.Second,
		ResponseHeaderTimeout: time.Duration(responseHeaderTimeout) * time.Second,
		ExpectContinueTimeout: 1 * time.Second,
		ForceAttemptHTTP2:     true,
	}

	if insecure {
		transport.TLSClientConfig = &tls.Config{InsecureSkipVerify: true}
	}

	client := &http.Client{
		Transport:     cappedTransport{base: transport},
		Timeout:       timeout,
		CheckRedirect: refuseRedirect,
	}

	cm.clients[key] = client
	return client
}

func (cm *ClientManager) GetStreamClient(insecure bool, responseHeaderTimeout int) *http.Client {
	if responseHeaderTimeout <= 0 {
		responseHeaderTimeout = 30
	}
	key := fmt.Sprintf("stream-%t-%d", insecure, responseHeaderTimeout)

	cm.mu.RLock()
	if client, ok := cm.clients[key]; ok {
		cm.mu.RUnlock()
		return client
	}
	cm.mu.RUnlock()

	cm.mu.Lock()
	defer cm.mu.Unlock()

	if client, ok := cm.clients[key]; ok {
		return client
	}

	transport := &http.Transport{
		MaxIdleConns:          200,
		MaxIdleConnsPerHost:   20,
		IdleConnTimeout:       120 * time.Second,
		DisableCompression:    false,
		TLSHandshakeTimeout:   10 * time.Second,
		ResponseHeaderTimeout: time.Duration(responseHeaderTimeout) * time.Second,
		ExpectContinueTimeout: 1 * time.Second,
		ForceAttemptHTTP2:     true,
	}

	if insecure {
		transport.TLSClientConfig = &tls.Config{InsecureSkipVerify: true}
	}

	client := &http.Client{
		Transport:     cappedTransport{base: transport, stream: true},
		Timeout:       0,
		CheckRedirect: refuseRedirect,
	}

	cm.clients[key] = client
	return client
}
