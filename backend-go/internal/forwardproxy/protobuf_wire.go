package forwardproxy

// Schema-less protobuf wire decoder for the Codeium capture path.
//
// Devin CLI speaks Connect-RPC with protobuf payloads whose .proto is not
// published. The capture path only needs to read fields — never to re-encode —
// so a tolerant wire-walking decoder is the right tool: unknown fields are kept
// verbatim, and a schema change upstream degrades the log render rather than
// breaking the parser.

import (
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"sort"
	"strconv"
	"unicode/utf8"
)

// protobuf wire types (only the ones in use today; groups are obsolete).
const (
	protoWireVarint  = 0
	protoWireFixed64 = 1
	protoWireBytes   = 2
	protoWireFixed32 = 5
)

// errProtoTruncated is returned when the buffer ends mid-field. The fields
// decoded before it are still valid, so callers get them alongside the error.
var errProtoTruncated = errors.New("protobuf: truncated message")

// protoField is one decoded protobuf field. Exactly one of varint/fixed/bytes
// is meaningful, selected by wire.
type protoField struct {
	num    int
	wire   int
	varint uint64
	fixed  uint64 // fixed64 (wire 1) or fixed32 zero-extended (wire 5)
	bytes  []byte
}

// protoMessage is an ordered list of decoded fields; repeated field numbers
// appear once per occurrence.
type protoMessage []protoField

// parseProtoMessage decodes a protobuf buffer without a schema. It is tolerant
// by design: on a malformed tag or a truncated tail it returns the fields
// decoded so far plus a non-nil error, so callers can keep partial data.
func parseProtoMessage(b []byte) (protoMessage, error) {
	var msg protoMessage
	for len(b) > 0 {
		tag, n := binary.Uvarint(b)
		if n <= 0 {
			return msg, fmt.Errorf("protobuf: bad field tag at offset %d", cap(b)-len(b)+0)
		}
		b = b[n:]
		num := int(tag >> 3)
		wire := int(tag & 7)
		if num <= 0 {
			return msg, fmt.Errorf("protobuf: invalid field number %d", num)
		}

		f := protoField{num: num, wire: wire}
		switch wire {
		case protoWireVarint:
			v, n := binary.Uvarint(b)
			if n <= 0 {
				return msg, errProtoTruncated
			}
			f.varint = v
			b = b[n:]
		case protoWireFixed64:
			if len(b) < 8 {
				return msg, errProtoTruncated
			}
			f.fixed = binary.LittleEndian.Uint64(b)
			b = b[8:]
		case protoWireBytes:
			l, n := binary.Uvarint(b)
			if n <= 0 {
				return msg, errProtoTruncated
			}
			b = b[n:]
			if l > uint64(len(b)) {
				return msg, errProtoTruncated
			}
			f.bytes = b[:l]
			b = b[l:]
		case protoWireFixed32:
			if len(b) < 4 {
				return msg, errProtoTruncated
			}
			f.fixed = uint64(binary.LittleEndian.Uint32(b))
			b = b[4:]
		default:
			// Groups (3/4) and reserved wires are not produced by Connect and
			// would desynchronize the walk; stop at the first unknown wire type.
			return msg, fmt.Errorf("protobuf: unsupported wire type %d for field %d", wire, num)
		}
		msg = append(msg, f)
	}
	return msg, nil
}

// varintAt returns the varint value of the first field with this number.
func (m protoMessage) varintAt(num int) (uint64, bool) {
	for _, f := range m {
		if f.num == num && f.wire == protoWireVarint {
			return f.varint, true
		}
	}
	return 0, false
}

// stringAt returns the bytes of the first LEN field with this number as a string.
func (m protoMessage) stringAt(num int) (string, bool) {
	for _, f := range m {
		if f.num == num && f.wire == protoWireBytes {
			return string(f.bytes), true
		}
	}
	return "", false
}

// messageAt parses the first LEN field with this number as a nested message.
// Returns nil when the field is absent or does not parse cleanly.
func (m protoMessage) messageAt(num int) protoMessage {
	for _, f := range m {
		if f.num == num && f.wire == protoWireBytes {
			nested, err := parseProtoMessage(f.bytes)
			if err == nil {
				return nested
			}
			return nil
		}
	}
	return nil
}

// messagesAt parses every LEN field with this number as a nested message.
// Fields that do not parse cleanly are skipped.
func (m protoMessage) messagesAt(num int) []protoMessage {
	var out []protoMessage
	for _, f := range m {
		if f.num == num && f.wire == protoWireBytes {
			if nested, err := parseProtoMessage(f.bytes); err == nil {
				out = append(out, nested)
			}
		}
	}
	return out
}

// float64At returns the fixed64 field with this number as a float64.
func (m protoMessage) float64At(num int) (float64, bool) {
	for _, f := range m {
		if f.num == num && f.wire == protoWireFixed64 {
			return math.Float64frombits(f.fixed), true
		}
	}
	return 0, false
}

// renderProtoMessage renders a decoded message as a JSON-friendly object.
// Field names come from names; unmapped fields keep "field_N" keys so nothing
// captured is silently dropped. Repeated fields collapse into arrays.
func renderProtoMessage(m protoMessage, names map[int]string) map[string]any {
	type bucket struct {
		key    string
		values []any
	}
	order := map[int]int{}
	var buckets []*bucket
	byNum := map[int]*bucket{}
	for _, f := range m {
		b, ok := byNum[f.num]
		if !ok {
			key := ""
			if names != nil {
				key = names[f.num]
			}
			if key == "" {
				key = "field_" + strconv.Itoa(f.num)
			}
			b = &bucket{key: key}
			byNum[f.num] = b
			order[f.num] = len(buckets)
			buckets = append(buckets, b)
		}
		b.values = append(b.values, renderProtoValue(f))
	}

	// map[string]any loses wire order anyway, so emit fields sorted by number
	// for a stable, readable dump.
	nums := make([]int, 0, len(byNum))
	for num := range byNum {
		nums = append(nums, num)
	}
	sort.Ints(nums)
	out := make(map[string]any, len(byNum))
	for _, num := range nums {
		b := byNum[num]
		if len(b.values) == 1 {
			out[b.key] = b.values[0]
		} else {
			out[b.key] = b.values
		}
	}
	return out
}

// renderProtoValue renders one field. LEN payloads that look like text stay
// strings, payloads that parse cleanly as a nested message become objects, and
// everything else becomes a base64 marker string.
func renderProtoValue(f protoField) any {
	switch f.wire {
	case protoWireVarint:
		return f.varint
	case protoWireFixed64:
		return math.Float64frombits(f.fixed)
	case protoWireFixed32:
		return math.Float32frombits(uint32(f.fixed))
	case protoWireBytes:
		if looksLikeText(f.bytes) {
			return string(f.bytes)
		}
		if nested, err := parseProtoMessage(f.bytes); err == nil && len(nested) > 0 {
			return renderProtoMessage(nested, nil)
		}
		return "base64:" + base64.StdEncoding.EncodeToString(f.bytes)
	default:
		return nil
	}
}

// looksLikeText reports whether the payload is valid UTF-8 consisting mostly of
// printable characters. The threshold tolerates the odd control byte (newlines,
// tabs) without calling binary protobuf fields "strings".
func looksLikeText(b []byte) bool {
	if len(b) == 0 || !utf8.Valid(b) {
		return false
	}
	printable := 0
	for _, r := range string(b) {
		if r >= 0x20 || r == '\n' || r == '\t' || r == '\r' {
			printable++
		}
	}
	return printable*10 >= len([]rune(string(b)))*9
}
