package forwardproxy

import (
	"bytes"
	"encoding/binary"
	"strings"
	"testing"
)

// encodeWSFrame builds a frame by hand so the tests exercise the parser against an
// independent implementation of RFC 6455 §5.2 rather than its own logic.
func encodeWSFrame(fin bool, opcode byte, payload []byte, maskKey *[4]byte) []byte {
	var frame []byte

	b0 := opcode
	if fin {
		b0 |= 0x80
	}
	frame = append(frame, b0)

	b1 := byte(0)
	if maskKey != nil {
		b1 |= 0x80
	}
	switch n := len(payload); {
	case n < 126:
		frame = append(frame, b1|byte(n))
	case n <= 0xFFFF:
		frame = append(frame, b1|126)
		frame = binary.BigEndian.AppendUint16(frame, uint16(n))
	default:
		frame = append(frame, b1|127)
		frame = binary.BigEndian.AppendUint64(frame, uint64(n))
	}

	if maskKey == nil {
		return append(frame, payload...)
	}

	frame = append(frame, maskKey[:]...)
	masked := make([]byte, len(payload))
	for i, b := range payload {
		masked[i] = b ^ maskKey[i%4]
	}
	return append(frame, masked...)
}

func collectMessages(t *testing.T, stream []byte, chunkSize int) ([]string, *wsFrameTee) {
	t.Helper()
	var got []string
	tee := newWSFrameTee(func(payload []byte) {
		got = append(got, string(payload))
	})

	if chunkSize <= 0 {
		if _, err := tee.Write(stream); err != nil {
			t.Fatalf("Write returned an error: %v", err)
		}
		return got, tee
	}
	for start := 0; start < len(stream); start += chunkSize {
		end := min(start+chunkSize, len(stream))
		if _, err := tee.Write(stream[start:end]); err != nil {
			t.Fatalf("Write returned an error: %v", err)
		}
	}
	return got, tee
}

func TestWSFrameTeeParsesMessages(t *testing.T) {
	key := [4]byte{0x37, 0xfa, 0x21, 0x3d}
	big := strings.Repeat("x", 70000)

	tests := []struct {
		name   string
		stream []byte
		want   []string
	}{
		{
			name:   "single text frame",
			stream: encodeWSFrame(true, wsOpcodeText, []byte(`{"type":"response.create"}`), nil),
			want:   []string{`{"type":"response.create"}`},
		},
		{
			name:   "masked client frame",
			stream: encodeWSFrame(true, wsOpcodeText, []byte(`{"type":"response.create"}`), &key),
			want:   []string{`{"type":"response.create"}`},
		},
		{
			name:   "empty payload",
			stream: encodeWSFrame(true, wsOpcodeText, nil, nil),
			want:   []string{""},
		},
		{
			name: "fragmented message",
			stream: bytes.Join([][]byte{
				encodeWSFrame(false, wsOpcodeText, []byte(`{"type":`), nil),
				encodeWSFrame(false, wsOpcodeContinuation, []byte(`"response`), nil),
				encodeWSFrame(true, wsOpcodeContinuation, []byte(`.completed"}`), nil),
			}, nil),
			want: []string{`{"type":"response.completed"}`},
		},
		{
			name: "control frames interleaved between fragments",
			stream: bytes.Join([][]byte{
				encodeWSFrame(false, wsOpcodeText, []byte(`{"a":`), nil),
				encodeWSFrame(true, 0x9, []byte("ping-payload"), nil),
				encodeWSFrame(true, 0xA, []byte("pong-payload"), nil),
				encodeWSFrame(true, wsOpcodeContinuation, []byte(`1}`), nil),
			}, nil),
			want: []string{`{"a":1}`},
		},
		{
			// Binary is emitted too, so a client that sends JSON as binary frames keeps
			// being audited instead of silently vanishing from the log.
			name: "binary frames are emitted alongside text",
			stream: bytes.Join([][]byte{
				encodeWSFrame(true, wsOpcodeBinary, []byte(`{"type":"response.create"}`), nil),
				encodeWSFrame(true, wsOpcodeText, []byte("after-binary"), nil),
			}, nil),
			want: []string{`{"type":"response.create"}`, "after-binary"},
		},
		{
			name:   "16-bit extended length",
			stream: encodeWSFrame(true, wsOpcodeText, []byte(strings.Repeat("y", 300)), nil),
			want:   []string{strings.Repeat("y", 300)},
		},
		{
			name:   "64-bit extended length",
			stream: encodeWSFrame(true, wsOpcodeText, []byte(big), nil),
			want:   []string{big},
		},
		{
			name: "several messages back to back",
			stream: bytes.Join([][]byte{
				encodeWSFrame(true, wsOpcodeText, []byte("one"), &key),
				encodeWSFrame(true, wsOpcodeText, []byte("two"), &key),
				encodeWSFrame(true, wsOpcodeText, []byte("three"), nil),
			}, nil),
			want: []string{"one", "two", "three"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Chunk size 0 writes the stream whole; the others split frames across Write
			// calls the way a real socket does, including one byte at a time.
			for _, chunk := range []int{0, 1, 3, 64} {
				got, tee := collectMessages(t, tt.stream, chunk)
				if tee.disabled {
					t.Fatalf("chunk=%d: tee disabled itself on valid input", chunk)
				}
				if len(got) != len(tt.want) {
					t.Fatalf("chunk=%d: got %d messages %q, want %d %q", chunk, len(got), got, len(tt.want), tt.want)
				}
				for i := range got {
					if got[i] != tt.want[i] {
						t.Errorf("chunk=%d: message %d = %q, want %q", chunk, i, got[i], tt.want[i])
					}
				}
			}
		})
	}
}

// A 64-bit length header arrives before its payload, so the parser must survive a truncated
// frame without emitting a partial message.
func TestWSFrameTeeWaitsForIncompleteFrames(t *testing.T) {
	full := encodeWSFrame(true, wsOpcodeText, []byte("complete-message"), nil)
	got, tee := collectMessages(t, full[:len(full)-4], 0)

	if len(got) != 0 {
		t.Errorf("emitted %q from a truncated frame, want nothing", got)
	}
	if tee.disabled {
		t.Error("tee disabled itself on a merely incomplete frame")
	}

	// The rest of the frame completes the message.
	if _, err := tee.Write(full[len(full)-4:]); err != nil {
		t.Fatalf("Write: %v", err)
	}
}

// permessage-deflate is declined during the handshake. If a frame still shows RSV1 the
// payload is not plain text, and guessing would corrupt the log.
func TestWSFrameTeeDisablesOnReservedBits(t *testing.T) {
	frame := encodeWSFrame(true, wsOpcodeText, []byte("compressed?"), nil)
	frame[0] |= 0x40 // RSV1

	got, tee := collectMessages(t, frame, 0)

	if len(got) != 0 {
		t.Errorf("emitted %q from a reserved-bit frame, want nothing", got)
	}
	if !tee.disabled {
		t.Error("tee stayed enabled on a frame with reserved bits set")
	}
}

func TestWSFrameTeeDisablesOnOrphanContinuation(t *testing.T) {
	got, tee := collectMessages(t, encodeWSFrame(true, wsOpcodeContinuation, []byte("orphan"), nil), 0)

	if len(got) != 0 {
		t.Errorf("emitted %q from an orphan continuation, want nothing", got)
	}
	if !tee.disabled {
		t.Error("tee stayed enabled on a continuation with no message in progress")
	}
}

// An outsized message must be dropped without buffering it, and without desyncing: the very
// next message still has to parse.
func TestWSFrameTeeSkipsOversizeMessagesAndStaysInSync(t *testing.T) {
	var got []string
	tee := newWSFrameTee(func(payload []byte) { got = append(got, string(payload)) })
	tee.maxMessageBytes = 64

	stream := bytes.Join([][]byte{
		encodeWSFrame(true, wsOpcodeText, []byte(strings.Repeat("z", 512)), nil),
		encodeWSFrame(true, wsOpcodeText, []byte("back-in-sync"), nil),
	}, nil)

	for _, chunk := range []int{0, 1, 7} {
		got = nil
		tee = newWSFrameTee(func(payload []byte) { got = append(got, string(payload)) })
		tee.maxMessageBytes = 64

		if chunk == 0 {
			if _, err := tee.Write(stream); err != nil {
				t.Fatalf("Write: %v", err)
			}
		} else {
			for start := 0; start < len(stream); start += chunk {
				end := min(start+chunk, len(stream))
				if _, err := tee.Write(stream[start:end]); err != nil {
					t.Fatalf("Write: %v", err)
				}
			}
		}

		if tee.disabled {
			t.Fatalf("chunk=%d: tee disabled itself on an oversize message", chunk)
		}
		if len(got) != 1 || got[0] != "back-in-sync" {
			t.Fatalf("chunk=%d: got %q, want only [back-in-sync]", chunk, got)
		}
	}
}

// Oversize fragments spread across continuation frames must also be dropped.
func TestWSFrameTeeDropsOversizeFragmentedMessage(t *testing.T) {
	var got []string
	tee := newWSFrameTee(func(payload []byte) { got = append(got, string(payload)) })
	tee.maxMessageBytes = 16

	stream := bytes.Join([][]byte{
		encodeWSFrame(false, wsOpcodeText, []byte(strings.Repeat("a", 10)), nil),
		encodeWSFrame(false, wsOpcodeContinuation, []byte(strings.Repeat("b", 10)), nil),
		encodeWSFrame(true, wsOpcodeContinuation, []byte(strings.Repeat("c", 10)), nil),
		encodeWSFrame(true, wsOpcodeText, []byte("small"), nil),
	}, nil)

	if _, err := tee.Write(stream); err != nil {
		t.Fatalf("Write: %v", err)
	}
	if tee.disabled {
		t.Fatal("tee disabled itself on an oversize fragmented message")
	}
	if len(got) != 1 || got[0] != "small" {
		t.Fatalf("got %q, want only [small]", got)
	}
}

// The relay copies bytes through an io.TeeReader; a Write error there would abort the copy
// and kill the user's session.
func TestWSFrameTeeNeverFailsWrites(t *testing.T) {
	tee := newWSFrameTee(nil)
	garbage := []byte{0xFF, 0xFF, 0xFF, 0xFF, 0x00, 0x01, 0x02}

	n, err := tee.Write(garbage)
	if err != nil {
		t.Errorf("Write returned error %v, want nil even on garbage", err)
	}
	if n != len(garbage) {
		t.Errorf("Write reported %d bytes, want %d", n, len(garbage))
	}

	// Writes after the tee gives up must still be accepted.
	tee.disable("test")
	if n, err := tee.Write(garbage); err != nil || n != len(garbage) {
		t.Errorf("Write after disable = (%d, %v), want (%d, nil)", n, err, len(garbage))
	}
}
