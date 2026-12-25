package forwardproxy

import (
	"bytes"
	"compress/gzip"
	"encoding/binary"
	"errors"
	"testing"
)

// gzipEnvelope frames a protobuf field of size zero bytes that compresses to almost nothing.
func gzipEnvelope(t *testing.T, size int) []byte {
	t.Helper()
	message := binary.AppendUvarint([]byte{2<<3 | protoWireBytes}, uint64(size))
	message = append(message, make([]byte, size)...)
	var zipped bytes.Buffer
	zw := gzip.NewWriter(&zipped)
	if _, err := zw.Write(message); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	frame := binary.BigEndian.AppendUint32([]byte{connectFlagCompressed}, uint32(zipped.Len()))
	return append(frame, zipped.Bytes()...)
}

func TestCodeiumEnvelopesShareOneDecodeBudget(t *testing.T) {
	const mib = 1 << 20
	tests := map[string]struct {
		sizes    []int
		wantMsgs int
		wantErr  error
	}{
		"within the limit":      {[]int{mib, mib}, 2, nil},
		"one oversized":         {[]int{65 * mib}, 0, errEnvelopeBudget},
		"oversized together":    {[]int{24 * mib, 24 * mib, 24 * mib}, 2, errEnvelopeBudget},
		"nothing after the cap": {[]int{65 * mib, mib}, 0, errEnvelopeBudget},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			var body []byte
			for _, size := range tt.sizes {
				body = append(body, gzipEnvelope(t, size)...)
			}
			msgs, err := codeiumRequestMessages(body)
			if len(msgs) != tt.wantMsgs || !errors.Is(err, tt.wantErr) {
				t.Fatalf("got %d messages, err %v", len(msgs), err)
			}
		})
	}
}
