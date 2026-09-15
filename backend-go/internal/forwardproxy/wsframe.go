package forwardproxy

import (
	"encoding/binary"
	"fmt"
	"log"
)

// WebSocket opcodes (RFC 6455 §5.2).
const (
	wsOpcodeContinuation byte = 0x0
	wsOpcodeText         byte = 0x1
	wsOpcodeBinary       byte = 0x2
)

// wsOpcodeControlBit marks control frames (close/ping/pong), which may be interleaved between
// the fragments of a data message and must not disturb its reassembly.
const wsOpcodeControlBit byte = 0x8

// maxWSMessageBytes caps a single reassembled message. Matches the 10MB ceiling the HTTP
// capture path uses. Larger messages are parsed for framing but dropped rather than buffered,
// so an outsized payload costs no memory and never desyncs the stream.
const maxWSMessageBytes = 10 * 1024 * 1024

// wsFrameTee parses an RFC 6455 byte stream and hands complete data messages to onMessage.
//
// It is an io.Writer so it can sit behind an io.TeeReader in the relay: the client still
// receives the upstream's exact bytes, and this only ever sees a copy. Write never reports an
// error and never blocks the copy — on any malformed input the tee disables itself and the
// relay carries on verbatim, because failing to log is always preferable to breaking a live
// session.
//
// Not safe for concurrent use; each direction of a connection gets its own tee, written only
// by that direction's copy goroutine.
type wsFrameTee struct {
	onMessage       func(payload []byte)
	maxMessageBytes int
	disabled        bool

	// Current frame header, accumulated across Writes. 14 bytes is the maximum:
	// 2 fixed + 8 extended length + 4 mask key.
	hdr    [14]byte
	hdrLen int

	// Current frame payload state.
	inPayload bool
	remaining int64
	fin       bool
	opcode    byte
	masked    bool
	maskKey   [4]byte
	maskPos   int
	skipping  bool
	frameBuf  []byte

	// Message reassembly across continuation frames.
	inMessage   bool
	msgOpcode   byte
	msgBuf      []byte
	msgOversize bool
}

func newWSFrameTee(onMessage func(payload []byte)) *wsFrameTee {
	return &wsFrameTee{onMessage: onMessage, maxMessageBytes: maxWSMessageBytes}
}

// Write consumes a copy of the relayed bytes. It always reports the full length as written
// and never returns an error, so an io.TeeReader wrapping it can never fail the copy.
func (t *wsFrameTee) Write(p []byte) (int, error) {
	if t == nil || t.disabled {
		return len(p), nil
	}
	// A panic here would run in the relay's copy goroutine with nothing above it to
	// recover, taking down the process over a logging concern.
	defer func() {
		if r := recover(); r != nil {
			t.disable(fmt.Sprintf("panic while parsing frames: %v", r))
		}
	}()

	rest := p
	for len(rest) > 0 && !t.disabled {
		if t.inPayload {
			rest = rest[t.feedPayload(rest):]
			continue
		}
		consumed, complete := t.feedHeader(rest)
		rest = rest[consumed:]
		if !complete {
			break
		}
	}
	return len(p), nil
}

// feedHeader accumulates header bytes, reporting how many it took and whether the header is
// now complete. Header length is only known once the first two bytes have arrived, so bytes
// are taken one at a time.
func (t *wsFrameTee) feedHeader(p []byte) (int, bool) {
	for i := range p {
		t.hdr[t.hdrLen] = p[i]
		t.hdrLen++

		need, known := t.headerLen()
		if !known || t.hdrLen < need {
			continue
		}
		t.startFrame()
		return i + 1, true
	}
	return len(p), false
}

// headerLen reports the total header size for the frame being read, once enough bytes have
// arrived to determine it.
func (t *wsFrameTee) headerLen() (int, bool) {
	if t.hdrLen < 2 {
		return 0, false
	}
	need := 2
	switch t.hdr[1] & 0x7F {
	case 126:
		need += 2
	case 127:
		need += 8
	}
	if t.hdr[1]&0x80 != 0 {
		need += 4
	}
	return need, true
}

// startFrame decodes a complete header and switches to payload mode.
func (t *wsFrameTee) startFrame() {
	b0, b1 := t.hdr[0], t.hdr[1]
	t.hdrLen = 0

	// RSV1-3 must be zero unless an extension negotiated otherwise. We decline all
	// extensions during the handshake, so a set bit means the stream is not what we think
	// it is — most likely permessage-deflate slipped through.
	if b0&0x70 != 0 {
		t.disable("reserved frame bits set: stream is not plain RFC 6455")
		return
	}

	t.fin = b0&0x80 != 0
	t.opcode = b0 & 0x0F
	t.masked = b1&0x80 != 0

	length := int64(b1 & 0x7F)
	offset := 2
	switch length {
	case 126:
		length = int64(binary.BigEndian.Uint16(t.hdr[2:4]))
		offset = 4
	case 127:
		raw := binary.BigEndian.Uint64(t.hdr[2:10])
		// RFC 6455 §5.2 requires the high bit clear; anything else overflows int64.
		if raw > 1<<62 {
			t.disable("frame length exceeds the 63-bit maximum")
			return
		}
		length = int64(raw)
		offset = 10
	}

	if t.masked {
		copy(t.maskKey[:], t.hdr[offset:offset+4])
	}
	t.maskPos = 0
	t.remaining = length
	t.inPayload = true
	t.skipping = length > int64(t.maxMessageBytes)
	t.frameBuf = t.frameBuf[:0]

	if t.remaining == 0 {
		t.inPayload = false
		t.finishFrame()
	}
}

// feedPayload consumes up to the remainder of the current frame, reporting how much it took.
func (t *wsFrameTee) feedPayload(p []byte) int {
	n := min(int64(len(p)), t.remaining)
	chunk := p[:n]

	if t.skipping {
		// Consume the bytes to stay framed, but do not buffer them.
		t.maskPos = (t.maskPos + int(n)) % 4
	} else {
		start := len(t.frameBuf)
		t.frameBuf = append(t.frameBuf, chunk...)
		if t.masked {
			t.maskPos = unmaskInPlace(t.frameBuf[start:], t.maskKey, t.maskPos)
		}
	}

	t.remaining -= n
	if t.remaining == 0 {
		t.inPayload = false
		t.finishFrame()
	}
	return int(n)
}

// finishFrame folds a completed frame into the message being reassembled and emits the
// message once its final fragment arrives.
func (t *wsFrameTee) finishFrame() {
	defer func() { t.frameBuf = t.frameBuf[:0] }()

	// Control frames carry their own payload and may appear between data fragments.
	if t.opcode&wsOpcodeControlBit != 0 {
		return
	}

	if t.opcode == wsOpcodeContinuation {
		if !t.inMessage {
			t.disable("continuation frame with no message in progress")
			return
		}
	} else {
		// A new data frame while a message is open means the previous one was never
		// finished; the stream is still framed correctly, so drop it and move on.
		t.inMessage = true
		t.msgOpcode = t.opcode
		t.msgBuf = t.msgBuf[:0]
		t.msgOversize = false
	}

	if t.skipping || len(t.msgBuf)+len(t.frameBuf) > t.maxMessageBytes {
		t.msgOversize = true
		t.msgBuf = t.msgBuf[:0]
	}
	if !t.msgOversize {
		t.msgBuf = append(t.msgBuf, t.frameBuf...)
	}

	if !t.fin {
		return
	}
	// Text and binary are both delivered. The Responses protocol is JSON over text frames,
	// but accepting binary too costs nothing and means a client that switches frame type
	// does not silently stop being audited — consumers match on the JSON "type" field and
	// ignore anything that does not parse.
	if !t.msgOversize && t.onMessage != nil {
		t.onMessage(t.msgBuf)
	}
	t.inMessage = false
	t.msgOpcode = 0
	t.msgBuf = t.msgBuf[:0]
	t.msgOversize = false
}

func (t *wsFrameTee) disable(reason string) {
	if t.disabled {
		return
	}
	t.disabled = true
	t.frameBuf = nil
	t.msgBuf = nil
	t.inMessage = false
	log.Printf("[fwd-proxy] websocket capture disabled: %s", reason)
}

// unmaskInPlace XORs b with the frame's masking key starting at payload offset pos, returning
// the offset to resume from. Client-to-server frames are always masked (RFC 6455 §5.3).
func unmaskInPlace(b []byte, key [4]byte, pos int) int {
	for i := range b {
		b[i] ^= key[(pos+i)%4]
	}
	return (pos + len(b)) % 4
}
