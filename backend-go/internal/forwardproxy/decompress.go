package forwardproxy

import (
	"bufio"
	"bytes"
	"compress/flate"
	"compress/gzip"
	"compress/zlib"
	"io"
	"log"
	"net/http"
	"strings"

	"github.com/andybalholm/brotli"
	"github.com/klauspost/compress/zstd"
)

// decodingTeeChunkBuffer is how many pending chunks the decoder may fall behind by
// before the forwarding goroutine has to wait on it. Sized generously so a normal
// SSE stream never couples client latency to decoder speed.
const decodingTeeChunkBuffer = 256

// maxDecodedBytes bounds how much plaintext one response may inflate to. Without a
// ceiling a compression bomb from an intercepted host would inflate forever: every
// destination discards past its own cap, so nothing else stops the decoder, and the
// request goroutine waits on it in Close.
//
// Well above any real SSE stream, so usage extraction is unaffected in practice; a
// response that exceeds it loses only its metrics, and says so in the log.
const maxDecodedBytes = 64 * 1024 * 1024

// newDecodingTee returns a writer that decompresses the raw upstream bytes written to
// it and forwards the plaintext to dst. The forward proxy passes the client's
// Accept-Encoding through untouched, so the bytes tee'd off the response carry whatever
// Content-Encoding the upstream chose; the usage parsers and debug-log capture both need
// them decoded.
//
// Callers must Close the returned writer before reading dst: Close flushes the decoder
// and waits for it to finish, so parser state is complete.
//
// For an absent, identity, or unrecognized encoding this returns dst wrapped in a no-op
// Close, avoiding the goroutine entirely.
func newDecodingTee(contentEncoding string, dst io.Writer) io.WriteCloser {
	if dst == nil {
		return nopWriteCloser{io.Discard}
	}

	decode := decoderFor(contentEncoding)
	if decode == nil {
		return nopWriteCloser{dst}
	}

	tee := &decodingTee{
		chunks: make(chan []byte, decodingTeeChunkBuffer),
		done:   make(chan struct{}),
	}
	go tee.run(decode, dst, contentEncoding)
	return tee
}

// decoderFor maps a Content-Encoding to a decompressing reader constructor, or nil when
// the bytes are already plaintext (or use an encoding we cannot decode, in which case
// metrics degrade rather than the request failing).
//
// contentEncoding may be a comma-separated list, and a response may carry more than one
// Content-Encoding header; pass every value joined. Stacked encodings (e.g. "gzip, br")
// are not decoded — returning nil leaves the raw bytes alone rather than feeding a
// half-decoded stream to the parsers.
func decoderFor(contentEncoding string) func(io.Reader) (io.Reader, error) {
	switch soleContentCoding(contentEncoding) {
	case "", "identity":
		return nil
	case "gzip", "x-gzip":
		return func(r io.Reader) (io.Reader, error) { return gzip.NewReader(r) }
	case "deflate":
		return newDeflateReader
	case "br":
		return func(r io.Reader) (io.Reader, error) { return brotli.NewReader(r), nil }
	case "zstd":
		return func(r io.Reader) (io.Reader, error) {
			decoder, err := zstd.NewReader(r)
			if err != nil {
				return nil, err
			}
			// zstd.Decoder.Close has no error return, so it does not satisfy io.Closer;
			// IOReadCloser adapts it so run() releases the decoder's goroutines.
			return decoder.IOReadCloser(), nil
		}
	default:
		return nil
	}
}

// soleContentCoding reduces a Content-Encoding list to its single meaningful coding,
// lowercased. It returns "" when the list is empty, is only "identity", or stacks
// multiple codings — cases the caller treats as "do not decode".
func soleContentCoding(contentEncoding string) string {
	var codings []string
	for _, part := range strings.Split(contentEncoding, ",") {
		coding := strings.ToLower(strings.TrimSpace(part))
		// "identity" adds no layer, so it never makes a list a stack.
		if coding == "" || coding == "identity" {
			continue
		}
		codings = append(codings, coding)
	}

	switch len(codings) {
	case 0:
		return ""
	case 1:
		return codings[0]
	default:
		log.Printf("[fwd-proxy] stacked Content-Encoding %q is not decoded, metrics for this response will be incomplete", contentEncoding)
		return ""
	}
}

// newDeflateReader decodes Content-Encoding: deflate, which is nominally zlib (RFC 1950)
// but is served as raw DEFLATE (RFC 1951) by enough servers that Go's net/http refuses to
// handle it automatically. Sniff the two-byte zlib header and fall back to raw.
func newDeflateReader(r io.Reader) (io.Reader, error) {
	buffered := bufio.NewReader(r)

	header, err := buffered.Peek(2)
	if err != nil || !isZlibHeader(header) {
		// Too short to tell, or not zlib — raw DEFLATE cannot fail this early, so it is
		// the safer assumption.
		return flate.NewReader(buffered), nil
	}
	return zlib.NewReader(buffered)
}

// isZlibHeader applies the RFC 1950 §2.2 checks: deflate compression method, and a
// CMF/FLG pair that is a multiple of 31.
func isZlibHeader(header []byte) bool {
	if len(header) < 2 {
		return false
	}
	const deflateCompressionMethod = 8
	if header[0]&0x0f != deflateCompressionMethod {
		return false
	}
	return (uint16(header[0])<<8|uint16(header[1]))%31 == 0
}

// decodingTee hands raw bytes to a decoder goroutine over a buffered channel.
//
// Two invariants keep a malformed or unsupported stream from affecting the client:
// Write never returns an error (io.TeeReader surfaces tee write errors as read errors,
// which would abort forwarding), and the decoder drains the channel after it stops so
// Write never blocks once decoding has failed.
type decodingTee struct {
	chunks chan []byte
	done   chan struct{}
}

func (d *decodingTee) Write(p []byte) (int, error) {
	if len(p) > 0 {
		// The caller reuses its buffer, so the chunk has to be copied.
		chunk := make([]byte, len(p))
		copy(chunk, p)
		d.chunks <- chunk
	}
	return len(p), nil
}

// Close signals end of stream and waits for the decoder to drain, so that a caller
// reading parser output or a capture buffer afterwards sees everything.
func (d *decodingTee) Close() error {
	close(d.chunks)
	<-d.done
	return nil
}

func (d *decodingTee) run(decode func(io.Reader) (io.Reader, error), dst io.Writer, contentEncoding string) {
	defer close(d.done)
	// Drain whatever is left once decoding stops, so Write cannot block.
	defer func() {
		for range d.chunks {
		}
	}()
	// dst is the usage parser, so response parsing now runs here instead of on the
	// request goroutine, where net/http's per-connection recovery used to contain it.
	// A panic in a parser must not take the process down with it.
	defer func() {
		if r := recover(); r != nil {
			log.Printf("[fwd-proxy] recovered panic while decoding a %s response, metrics for it are incomplete: %v", contentEncoding, r)
		}
	}()

	reader, err := decode(&chanReader{chunks: d.chunks})
	if err != nil {
		log.Printf("[fwd-proxy] %s decoder init failed, metrics for this response will be incomplete: %v", contentEncoding, err)
		return
	}
	if closer, ok := reader.(io.Closer); ok {
		defer closer.Close()
	}

	written, err := io.Copy(dst, io.LimitReader(reader, maxDecodedBytes))
	if err != nil {
		log.Printf("[fwd-proxy] %s decode failed, metrics for this response may be incomplete: %v", contentEncoding, err)
		return
	}
	if written >= maxDecodedBytes {
		log.Printf("[fwd-proxy] %s response exceeded the %d byte decode ceiling, metrics for it are incomplete", contentEncoding, int64(maxDecodedBytes))
	}
}

// chanReader adapts the chunk channel to io.Reader for the decompressors.
type chanReader struct {
	chunks  <-chan []byte
	pending []byte
}

func (r *chanReader) Read(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	for len(r.pending) == 0 {
		chunk, ok := <-r.chunks
		if !ok {
			return 0, io.EOF
		}
		r.pending = chunk
	}
	n := copy(p, r.pending)
	r.pending = r.pending[n:]
	return n, nil
}

type nopWriteCloser struct {
	io.Writer
}

func (nopWriteCloser) Close() error { return nil }

// responseContentEncoding joins every Content-Encoding value a response carries, since a
// stack may arrive as one comma-separated header or as several headers.
func responseContentEncoding(headers http.Header) string {
	if headers == nil {
		return ""
	}
	return strings.Join(headers.Values("Content-Encoding"), ", ")
}

// debugLogResponseHeaders returns the response headers to record alongside a captured
// body. When the capture was decoded, Content-Encoding and Content-Length describe the
// wire form we did not store, so recording them verbatim would leave the entry
// self-contradictory — a reader (or replayer) would expect compressed bytes of a
// different length. Dropping just those two keeps the entry internally consistent.
func debugLogResponseHeaders(headers http.Header) http.Header {
	encoding := ""
	if headers != nil {
		encoding = strings.Join(headers.Values("Content-Encoding"), ", ")
	}
	if decoderFor(encoding) == nil {
		return headers
	}

	adjusted := headers.Clone()
	adjusted.Del("Content-Encoding")
	adjusted.Del("Content-Length")
	return adjusted
}

// decodeBodyWithEncoding applies an HTTP Content-Encoding to a body for
// parsing or debug capture. Returns nil when no decoding is needed, decoding
// fails, or the decompressed payload exceeds maxDecodedBytes — the caller then
// falls back to the raw bytes.
func decodeBodyWithEncoding(body []byte, contentEncoding string) []byte {
	decode := decoderFor(contentEncoding)
	if decode == nil {
		return nil
	}
	r, err := decode(bytes.NewReader(body))
	if err != nil {
		return nil
	}
	if closer, ok := r.(io.Closer); ok {
		defer closer.Close()
	}
	out, err := io.ReadAll(io.LimitReader(r, maxDecodedBytes+1))
	if err != nil {
		return nil
	}
	if int64(len(out)) > maxDecodedBytes {
		log.Printf("[fwd-proxy] %s body exceeded the %d byte decode ceiling, falling back to raw bytes", contentEncoding, int64(maxDecodedBytes))
		return nil
	}
	return out
}

// decodeRequestForCapture decompresses a request body for debug logging and
// strips Content-Encoding / Content-Length from a cloned request's headers
// without mutating the caller's *http.Request.
func decodeRequestForCapture(req *http.Request, reqBody []byte) (*http.Request, []byte) {
	if req == nil || len(reqBody) == 0 {
		return req, reqBody
	}
	decoded := decodeBodyWithEncoding(reqBody, responseContentEncoding(req.Header))
	if decoded == nil {
		return req, reqBody
	}
	reqCopy := *req
	reqCopy.Header = req.Header.Clone()
	reqCopy.Header.Del("Content-Encoding")
	reqCopy.Header.Del("Content-Length")
	return &reqCopy, decoded
}

// decodedNonCodeiumRequestBody returns the decompressed request body for
// metadata extraction on non-Codeium protocols. Codeium requests are decoded
// directly inside decodeCodeiumRequest so wire_bytes remains accurate.
func decodedNonCodeiumRequestBody(req *http.Request, body []byte) []byte {
	if req == nil || len(body) == 0 || detectInterceptedRequestKind(req.URL.Path).logType == codeiumLogType {
		return body
	}
	if decoded := decodeBodyWithEncoding(body, responseContentEncoding(req.Header)); decoded != nil {
		return decoded
	}
	return body
}
