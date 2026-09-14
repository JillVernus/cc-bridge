package forwardproxy

import (
	"bytes"
	"compress/flate"
	"compress/gzip"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
)

func rawDeflateBytes(t *testing.T, s string) []byte {
	t.Helper()
	var buf bytes.Buffer
	w, err := flate.NewWriter(&buf, flate.DefaultCompression)
	if err != nil {
		t.Fatalf("flate writer: %v", err)
	}
	if _, err := w.Write([]byte(s)); err != nil {
		t.Fatalf("flate write: %v", err)
	}
	if err := w.Close(); err != nil {
		t.Fatalf("flate close: %v", err)
	}
	return buf.Bytes()
}

func drainThroughTee(t *testing.T, tee io.WriteCloser, raw []byte) {
	t.Helper()
	if _, err := tee.Write(raw); err != nil {
		t.Fatalf("tee write: %v", err)
	}
	if err := tee.Close(); err != nil {
		t.Fatalf("tee close: %v", err)
	}
}

// Content-Encoding: deflate is nominally zlib but is served as raw DEFLATE by plenty of
// servers, so both have to decode or metrics silently vanish for those responses.
func TestDeflateAcceptsZlibAndRawStreams(t *testing.T) {
	tests := []struct {
		name string
		body func(*testing.T, string) []byte
	}{
		{name: "zlib wrapped", body: zlibBytes},
		{name: "raw deflate", body: rawDeflateBytes},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var decoded bytes.Buffer
			drainThroughTee(t, newDecodingTee("deflate", &decoded), tc.body(t, decodeTestPayload))

			if got := decoded.String(); got != decodeTestPayload {
				t.Errorf("decoded = %q, want %q", got, decodeTestPayload)
			}
		})
	}
}

func TestIsZlibHeader(t *testing.T) {
	tests := []struct {
		name   string
		header []byte
		want   bool
	}{
		{name: "standard zlib", header: []byte{0x78, 0x9c}, want: true},
		{name: "zlib best compression", header: []byte{0x78, 0xda}, want: true},
		{name: "wrong compression method", header: []byte{0x79, 0x9c}, want: false},
		{name: "bad checksum", header: []byte{0x78, 0x9d}, want: false},
		{name: "too short", header: []byte{0x78}, want: false},
		{name: "empty", header: nil, want: false},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := isZlibHeader(tc.header); got != tc.want {
				t.Errorf("isZlibHeader(%v) = %v, want %v", tc.header, got, tc.want)
			}
		})
	}
}

// A stacked Content-Encoding must not be half-decoded: one layer of output would be
// binary garbage in the parser and the debug log.
func TestSoleContentCoding(t *testing.T) {
	tests := []struct {
		name  string
		value string
		want  string
	}{
		{name: "single", value: "gzip", want: "gzip"},
		{name: "padded and mixed case", value: "  GZip ", want: "gzip"},
		{name: "identity is not a layer", value: "gzip, identity", want: "gzip"},
		{name: "only identity", value: "identity", want: ""},
		{name: "empty", value: "", want: ""},
		{name: "empty members", value: " , , ", want: ""},
		{name: "stacked is refused", value: "gzip, br", want: ""},
		{name: "stacked three is refused", value: "gzip, br, zstd", want: ""},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := soleContentCoding(tc.value); got != tc.want {
				t.Errorf("soleContentCoding(%q) = %q, want %q", tc.value, got, tc.want)
			}
		})
	}
}

// A response carrying two separate Content-Encoding headers must be treated as a stack,
// not just its first value.
func TestResponseContentEncodingJoinsRepeatedHeaders(t *testing.T) {
	headers := http.Header{}
	headers.Add("Content-Encoding", "gzip")
	headers.Add("Content-Encoding", "br")

	joined := responseContentEncoding(headers)
	if !strings.Contains(joined, "gzip") || !strings.Contains(joined, "br") {
		t.Fatalf("responseContentEncoding = %q, want both values", joined)
	}
	if decoderFor(joined) != nil {
		t.Error("decoderFor on a stacked encoding returned a decoder, want nil so raw bytes pass through")
	}

	if got := responseContentEncoding(nil); got != "" {
		t.Errorf("responseContentEncoding(nil) = %q, want empty", got)
	}
}

// Without a ceiling, a compression bomb inflates forever: every destination discards past
// its own cap, so nothing else stops the decoder, while Close waits on it.
func TestDecodingTeeStopsAtDecodeCeiling(t *testing.T) {
	if testing.Short() {
		t.Skip("allocates a large compressed payload")
	}

	// ~80MB of zeroes compresses to a few hundred KB and exceeds maxDecodedBytes.
	var compressed bytes.Buffer
	w := gzip.NewWriter(&compressed)
	chunk := make([]byte, 1024*1024)
	for i := 0; i < 80; i++ {
		if _, err := w.Write(chunk); err != nil {
			t.Fatalf("gzip write: %v", err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatalf("gzip close: %v", err)
	}

	counter := &countingWriter{}
	tee := newDecodingTee("gzip", counter)

	done := make(chan struct{})
	go func() {
		defer close(done)
		drainThroughTee(t, tee, compressed.Bytes())
	}()

	select {
	case <-done:
	case <-time.After(60 * time.Second):
		t.Fatal("decode did not terminate at the ceiling")
	}

	if counter.n > maxDecodedBytes {
		t.Errorf("decoded %d bytes, want no more than the %d byte ceiling", counter.n, int64(maxDecodedBytes))
	}
	if counter.n == 0 {
		t.Error("decoded nothing; the ceiling should cap the stream, not discard it")
	}
}

type countingWriter struct {
	n int64
}

func (c *countingWriter) Write(p []byte) (int, error) {
	c.n += int64(len(p))
	return len(p), nil
}

// A panic in a usage parser now happens on the decoder goroutine, where net/http's
// per-connection recovery cannot reach it, so it must be contained here or it kills the
// process.
func TestDecodingTeeContainsParserPanic(t *testing.T) {
	tee := newDecodingTee("gzip", panicWriter{})

	done := make(chan struct{})
	go func() {
		defer close(done)
		drainThroughTee(t, tee, gzipBytes(t, decodeTestPayload))
	}()

	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("Close blocked after the destination panicked")
	}
}

type panicWriter struct{}

func (panicWriter) Write([]byte) (int, error) {
	panic("parser exploded")
}

// The debug log stores a decoded body, so the recorded headers must not keep advertising
// a compressed encoding and a compressed length.
func TestDebugLogResponseHeadersDropsStaleEncoding(t *testing.T) {
	compressed := http.Header{}
	compressed.Set("Content-Encoding", "gzip")
	compressed.Set("Content-Length", "1234")
	compressed.Set("Content-Type", "text/event-stream")

	adjusted := debugLogResponseHeaders(compressed)

	if got := adjusted.Get("Content-Encoding"); got != "" {
		t.Errorf("Content-Encoding = %q, want it dropped alongside a decoded body", got)
	}
	if got := adjusted.Get("Content-Length"); got != "" {
		t.Errorf("Content-Length = %q, want it dropped alongside a decoded body", got)
	}
	if got := adjusted.Get("Content-Type"); got != "text/event-stream" {
		t.Errorf("Content-Type = %q, want it preserved", got)
	}
	// The caller's headers must not be mutated — they still describe the wire response.
	if got := compressed.Get("Content-Encoding"); got != "gzip" {
		t.Errorf("source headers were mutated: Content-Encoding = %q, want gzip", got)
	}

	// Nothing was decoded, so nothing should be rewritten.
	plain := http.Header{}
	plain.Set("Content-Length", "99")
	if got := debugLogResponseHeaders(plain).Get("Content-Length"); got != "99" {
		t.Errorf("Content-Length = %q, want 99 preserved for an undecoded body", got)
	}
	// A stacked encoding is not decoded either, so its headers stay truthful.
	stacked := http.Header{}
	stacked.Set("Content-Encoding", "gzip, br")
	if got := debugLogResponseHeaders(stacked).Get("Content-Encoding"); got != "gzip, br" {
		t.Errorf("Content-Encoding = %q, want it preserved when nothing was decoded", got)
	}
}

// net/http cannot relay an upgrade, and a stray Upgrade header makes the h2 transport
// fail the request outright, so the absolute-URL path has to drop it.
func TestStripUpgradeHeadersForTransport(t *testing.T) {
	t.Run("strays and handshakes are both removed", func(t *testing.T) {
		for _, connection := range []string{"", "Upgrade", "keep-alive, Upgrade"} {
			headers := http.Header{}
			headers.Set("Upgrade", "websocket")
			if connection != "" {
				headers.Set("Connection", connection)
			}
			headers.Set("Authorization", "Bearer token")

			stripUpgradeHeadersForTransport(headers)

			if got := headers.Get("Upgrade"); got != "" {
				t.Errorf("Connection=%q: Upgrade = %q, want removed", connection, got)
			}
			if got := headers.Get("Connection"); got != "" {
				t.Errorf("Connection=%q: Connection = %q, want removed", connection, got)
			}
			if got := headers.Get("Authorization"); got != "Bearer token" {
				t.Errorf("Connection=%q: Authorization = %q, want preserved", connection, got)
			}
		}
	})

	t.Run("ordinary requests keep Connection", func(t *testing.T) {
		headers := http.Header{}
		headers.Set("Connection", "keep-alive")

		stripUpgradeHeadersForTransport(headers)

		if got := headers.Get("Connection"); got != "keep-alive" {
			t.Errorf("Connection = %q, want keep-alive preserved when no Upgrade is present", got)
		}
	})
}
