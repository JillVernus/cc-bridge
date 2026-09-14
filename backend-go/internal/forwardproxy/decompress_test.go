package forwardproxy

import (
	"bytes"
	"compress/gzip"
	"compress/zlib"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/andybalholm/brotli"
	"github.com/klauspost/compress/zstd"
)

const decodeTestPayload = "event: message_start\ndata: {\"usage\":{\"input_tokens\":11,\"output_tokens\":22}}\n\n"

func gzipBytes(t *testing.T, s string) []byte {
	t.Helper()
	var buf bytes.Buffer
	w := gzip.NewWriter(&buf)
	if _, err := w.Write([]byte(s)); err != nil {
		t.Fatalf("gzip write: %v", err)
	}
	if err := w.Close(); err != nil {
		t.Fatalf("gzip close: %v", err)
	}
	return buf.Bytes()
}

func zlibBytes(t *testing.T, s string) []byte {
	t.Helper()
	var buf bytes.Buffer
	w := zlib.NewWriter(&buf)
	if _, err := w.Write([]byte(s)); err != nil {
		t.Fatalf("zlib write: %v", err)
	}
	if err := w.Close(); err != nil {
		t.Fatalf("zlib close: %v", err)
	}
	return buf.Bytes()
}

func brotliBytes(t *testing.T, s string) []byte {
	t.Helper()
	var buf bytes.Buffer
	w := brotli.NewWriter(&buf)
	if _, err := w.Write([]byte(s)); err != nil {
		t.Fatalf("brotli write: %v", err)
	}
	if err := w.Close(); err != nil {
		t.Fatalf("brotli close: %v", err)
	}
	return buf.Bytes()
}

func zstdBytes(t *testing.T, s string) []byte {
	t.Helper()
	var buf bytes.Buffer
	w, err := zstd.NewWriter(&buf)
	if err != nil {
		t.Fatalf("zstd writer: %v", err)
	}
	if _, err := w.Write([]byte(s)); err != nil {
		t.Fatalf("zstd write: %v", err)
	}
	if err := w.Close(); err != nil {
		t.Fatalf("zstd close: %v", err)
	}
	return buf.Bytes()
}

func TestNewDecodingTeeDecodesSupportedEncodings(t *testing.T) {
	tests := []struct {
		name     string
		encoding string
		body     func(*testing.T, string) []byte
	}{
		{name: "identity", encoding: "", body: func(_ *testing.T, s string) []byte { return []byte(s) }},
		{name: "explicit identity", encoding: "identity", body: func(_ *testing.T, s string) []byte { return []byte(s) }},
		{name: "gzip", encoding: "gzip", body: gzipBytes},
		{name: "gzip mixed case", encoding: "GZip", body: gzipBytes},
		{name: "deflate", encoding: "deflate", body: zlibBytes},
		{name: "brotli", encoding: "br", body: brotliBytes},
		{name: "zstd", encoding: "zstd", body: zstdBytes},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var decoded bytes.Buffer
			tee := newDecodingTee(tc.encoding, &decoded)

			raw := tc.body(t, decodeTestPayload)
			// Drive it the way io.TeeReader does: many small writes off a reused buffer.
			buf := make([]byte, 8)
			reader := bytes.NewReader(raw)
			for {
				n, err := reader.Read(buf)
				if n > 0 {
					written, writeErr := tee.Write(buf[:n])
					if writeErr != nil {
						t.Fatalf("tee write returned an error: %v", writeErr)
					}
					if written != n {
						t.Fatalf("tee write consumed %d bytes, want %d", written, n)
					}
				}
				if err != nil {
					break
				}
			}
			if err := tee.Close(); err != nil {
				t.Fatalf("tee close: %v", err)
			}

			if got := decoded.String(); got != decodeTestPayload {
				t.Errorf("decoded body = %q, want %q", got, decodeTestPayload)
			}
		})
	}
}

// A decode failure must never surface to the caller, because io.TeeReader turns a tee
// write error into a read error and would abort forwarding to the client.
func TestNewDecodingTeeSwallowsCorruptStream(t *testing.T) {
	var decoded bytes.Buffer
	tee := newDecodingTee("gzip", &decoded)

	garbage := bytes.Repeat([]byte{0xff, 0x00, 0x13, 0x37}, 4096)
	for i := 0; i < len(garbage); i += 64 {
		end := min(i+64, len(garbage))
		if _, err := tee.Write(garbage[i:end]); err != nil {
			t.Fatalf("tee write on corrupt stream returned an error: %v", err)
		}
	}

	done := make(chan error, 1)
	go func() { done <- tee.Close() }()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("tee close: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("tee.Close blocked after a decode failure")
	}
}

// An unsupported encoding should pass bytes through rather than dropping them, so a
// debug log still captures something even if the parser cannot read it.
func TestNewDecodingTeeUnknownEncodingPassesThrough(t *testing.T) {
	var captured bytes.Buffer
	tee := newDecodingTee("snappy", &captured)

	if _, err := tee.Write([]byte("raw-bytes")); err != nil {
		t.Fatalf("tee write: %v", err)
	}
	if err := tee.Close(); err != nil {
		t.Fatalf("tee close: %v", err)
	}

	if got := captured.String(); got != "raw-bytes" {
		t.Errorf("captured = %q, want %q", got, "raw-bytes")
	}
}

func TestNewDecodingTeeNilDestination(t *testing.T) {
	tee := newDecodingTee("gzip", nil)
	if _, err := tee.Write([]byte("ignored")); err != nil {
		t.Fatalf("tee write: %v", err)
	}
	if err := tee.Close(); err != nil {
		t.Fatalf("tee close: %v", err)
	}
}

// Writes must not stall once the decoder has fallen behind or failed, even past the
// chunk buffer's capacity.
func TestNewDecodingTeeWritesDoNotBlockBeyondBuffer(t *testing.T) {
	tee := newDecodingTee("gzip", io.Discard)

	done := make(chan struct{})
	go func() {
		defer close(done)
		for i := 0; i < decodingTeeChunkBuffer*4; i++ {
			_, _ = tee.Write([]byte("not-gzip-at-all"))
		}
		_ = tee.Close()
	}()

	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("writes blocked once the decoder chunk buffer filled")
	}
}

func TestStripProxyOnlyHeadersKeepsClientHeaders(t *testing.T) {
	headers := http.Header{}
	headers.Set("Accept-Encoding", "gzip, deflate, br")
	headers.Set("Connection", "keep-alive")
	headers.Set("Keep-Alive", "timeout=5")
	headers.Set("Te", "trailers")
	headers.Set("Upgrade", "h2c")
	headers.Set("Cf-Ray", "abc123")
	headers.Set("X-Forwarded-For", "10.0.0.1")
	headers.Set("X-Initiator", "user")
	headers.Set("Authorization", "Bearer client-token")
	headers.Set("Proxy-Authorization", "Basic proxy-secret")
	headers.Set("Proxy-Connection", "keep-alive")

	stripProxyOnlyHeaders(headers)

	// Addressed to the proxy hop — forwarding these would leak the proxy credential.
	for _, removed := range []string{"Proxy-Authorization", "Proxy-Connection"} {
		if got := headers.Get(removed); got != "" {
			t.Errorf("header %s = %q, want it removed", removed, got)
		}
	}

	// Everything else is the client's and must reach the upstream untouched. Accept-Encoding
	// in particular used to be forced to "identity", and Cf-*/X-Forwarded-* used to be
	// stripped by the shared outbound header policy.
	want := map[string]string{
		"Accept-Encoding": "gzip, deflate, br",
		"Connection":      "keep-alive",
		"Keep-Alive":      "timeout=5",
		"Te":              "trailers",
		"Upgrade":         "h2c",
		"Cf-Ray":          "abc123",
		"X-Forwarded-For": "10.0.0.1",
		"X-Initiator":     "user",
		"Authorization":   "Bearer client-token",
	}
	for name, expected := range want {
		if got := headers.Get(name); got != expected {
			t.Errorf("header %s = %q, want %q", name, got, expected)
		}
	}
}

func TestDecoderForReturnsNilForPlaintext(t *testing.T) {
	for _, encoding := range []string{"", "  ", "identity", "IDENTITY", "unknown-codec"} {
		if decoderFor(encoding) != nil {
			t.Errorf("decoderFor(%q) returned a decoder, want nil so the tee stays synchronous", encoding)
		}
	}
	for _, encoding := range []string{"gzip", "x-gzip", "deflate", "br", "zstd", " GZIP "} {
		if decoderFor(encoding) == nil {
			t.Errorf("decoderFor(%q) = nil, want a decoder", encoding)
		}
	}
}

func TestChanReaderReassemblesChunks(t *testing.T) {
	chunks := make(chan []byte, 3)
	chunks <- []byte("hello ")
	chunks <- []byte("chunked ")
	chunks <- []byte("world")
	close(chunks)

	got, err := io.ReadAll(&chanReader{chunks: chunks})
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	if string(got) != "hello chunked world" {
		t.Errorf("got %q, want %q", got, "hello chunked world")
	}
}

func TestChanReaderZeroLengthRead(t *testing.T) {
	chunks := make(chan []byte, 1)
	chunks <- []byte("data")
	r := &chanReader{chunks: chunks}

	n, err := r.Read(nil)
	if n != 0 || err != nil {
		t.Fatalf("Read(nil) = (%d, %v), want (0, nil) without consuming a chunk", n, err)
	}

	buf := make([]byte, 4)
	if n, err := r.Read(buf); err != nil || string(buf[:n]) != "data" {
		t.Fatalf("Read = (%q, %v), want (\"data\", nil)", buf[:n], err)
	}
}

func TestIsAIEndpointUnaffectedByPassthrough(t *testing.T) {
	// Guard the path list the capture path keys off of, since non-AI paths are now
	// forwarded with no header rewriting at all.
	for _, path := range []string{"/v1/messages", "/v1/chat/completions", "/v1/responses", "/v1beta/models/gemini-2.5-pro:generateContent"} {
		if !isAIEndpoint(strings.ToLower(path)) {
			t.Errorf("isAIEndpoint(%q) = false, want true", path)
		}
	}
	if isAIEndpoint("/health") {
		t.Error("isAIEndpoint(\"/health\") = true, want false")
	}
}
