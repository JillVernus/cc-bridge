package forwardproxy

// Codeium / Devin Connect-RPC capture.
//
// Devin CLI talks to server.codeium.com over the Connect protocol with
// protobuf payloads — Content-Type application/connect+proto for streaming
// calls and application/proto for unary ones. The chat RPC,
// /exa.api_server_pb.ApiServerService/GetChatMessage, is server-streaming:
// the response body is a sequence of Connect envelopes
//
//	1 byte flags | 4 byte big-endian length | payload
//
// where flag 0x01 means the payload is gzip-compressed and flag 0x02 marks the
// end-of-stream envelope whose payload is a JSON trailer object instead of a
// protobuf message.
//
// No .proto is published for this API, so the mapping below is confirmed
// against real captures (see docs/20261119-01): field numbers are stable
// across model families (swe-2, gpt-*-luna, claude-*) and are additionally
// corroborated by the open-source devin-opencode-provider reimplementation.
// Anything not listed survives as "field_N" in the debug render rather than
// being dropped, and every decode step is fault-tolerant: a schema change must
// degrade the log, never the forwarded bytes.

import (
	"bytes"
	"compress/gzip"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/JillVernus/cc-bridge/internal/utils"
)

// codeiumLogType is the request-log type for Devin CLI traffic on
// server.codeium.com. It deliberately reads "codeium" rather than "devin":
// the protocol is the Codeium Cascade API and non-Devin clients speak it too.
const codeiumLogType = "codeium"

// codeiumChatRPCPath is the only Codeium RPC that carries chat completions.
// The neighbouring exa.* RPCs — GetCliModelConfigs, AssignModel, GetUserStatus,
// analytics — are either unary housekeeping or fire-and-forget telemetry, so
// they stay on the blind-forward path (verified against live traffic:
// GetUserStatus alone polls roughly every ten seconds and would drown the log
// in noise with no model traffic in it).
const codeiumChatRPCPath = "/exa.api_server_pb.apiserverservice/getchatmessage"

// codeiumSubscriptionPrefix namespaces the account identity for the
// subscription-attribution column, matching "claude:"/"codex:".
const codeiumSubscriptionPrefix = "devin:"

func isCodeiumChatEndpoint(lowerPath string) bool {
	return lowerPath == codeiumChatRPCPath
}

// isCodeiumContentType reports whether a response content type is a Connect or
// bare-protobuf body the Codeium parser can read. JSON error responses fall
// through to the generic JSON path instead.
func isCodeiumContentType(contentType string) bool {
	ct := strings.ToLower(contentType)
	return strings.Contains(ct, "application/connect") || strings.Contains(ct, "application/proto")
}

// Connect envelope flags (Connect protocol spec, "streaming" envelope).
const (
	connectFlagCompressed  = 0x01
	connectFlagEndOfStream = 0x02
	connectFlagMask        = connectFlagCompressed | connectFlagEndOfStream
)

// maxConnectEnvelope bounds one envelope's declared payload. Real frames are a
// few hundred bytes; the request message can reach ~100KB decompressed. The cap
// exists so a corrupt length prefix fails parsing instead of starving it.
const maxConnectEnvelope = 64 << 20

type connectEnvelope struct {
	flags   byte
	payload []byte
}

// splitConnectEnvelopes decodes a Connect streaming body into envelopes. It
// returns the envelopes parsed, the unconsumed tail (a partial envelope at the
// end of a chunk or, on error, everything from the offending byte), and a
// non-nil error when the framing itself is invalid.
func splitConnectEnvelopes(b []byte) (envs []connectEnvelope, rest []byte, err error) {
	for len(b) > 0 {
		if len(b) < 5 {
			return envs, b, nil
		}
		flags := b[0]
		if flags&^connectFlagMask != 0 {
			return envs, b, fmt.Errorf("connect: invalid envelope flags 0x%02x", flags)
		}
		l := binary.BigEndian.Uint32(b[1:5])
		if l > maxConnectEnvelope {
			return envs, b, fmt.Errorf("connect: envelope length %d exceeds cap", l)
		}
		if uint64(len(b)) < 5+uint64(l) {
			return envs, b, nil
		}
		envs = append(envs, connectEnvelope{flags: flags, payload: b[5 : 5+l]})
		b = b[5+l:]
	}
	return envs, nil, nil
}

// errEnvelopeBudget is returned once a body has inflated past maxDecodedBytes.
var errEnvelopeBudget = errors.New("connect: decompressed data exceeds the limit")

// envelopeMessage returns the decompressed protobuf payload of a data
// envelope, or the raw payload for uncompressed ones. budget holds the bytes
// that may still be inflated; callers that keep every message of a body share
// one budget across its envelopes.
func envelopeMessage(env connectEnvelope, budget *int64) ([]byte, error) {
	if env.flags&connectFlagCompressed == 0 {
		return env.payload, nil
	}
	zr, err := gzip.NewReader(bytes.NewReader(env.payload))
	if err != nil {
		return nil, fmt.Errorf("connect: gzip open: %w", err)
	}
	defer func() { _ = zr.Close() }()
	out, err := io.ReadAll(io.LimitReader(zr, *budget+1))
	if int64(len(out)) > *budget {
		*budget = 0
		return nil, errEnvelopeBudget
	}
	*budget -= int64(len(out))
	if err != nil {
		return nil, fmt.Errorf("connect: gunzip: %w", err)
	}
	return out, nil
}

// --- request schema (GetChatMessageRequest) ---------------------------------
//
//	#1  Metadata        client identity; #3 apiKey and #21 userJwt are credentials
//	#2  string          system prompt
//	#3  message (rep.)  chat message — see codeiumMessageFieldNames
//	#7  varint          request type (5 observed)
//	#8  message         completion configuration
//	#10 message (rep.)  tool definition {#1 name, #2 description, #3 schema JSON}
//	#13 message         prompt cache options
//	#16 string          cascade/session id
//	#17 string          prompt id
//	#21 string          model uid
//	#22 string          execution id
//	#26 string          model assignment JWT
//	#27 string          prompt cache key
//	#28 string          account identity "provider|uid:workspace-slug"

// codeiumRequestInfo is the slice of a chat request the log pipeline needs.
// It is decoded once per request (decodeCodeiumRequest) and passed through the
// capture path, so a large conversation body is only gunzipped and walked once.
type codeiumRequestInfo struct {
	model     string
	sessionID string
	account   string
	client    string // "name/version" when metadata decodes
	raw       protoMessage
	messages  int // protobuf messages decoded from the body
	wireBytes int // body size as received, before any HTTP-level decoding
	err       error
}

// subscriptionKey groups workspaces under the same Devin account.
func (i *codeiumRequestInfo) subscriptionKey() string {
	if id := i.clientID(); id != "" {
		return codeiumSubscriptionPrefix + id
	}
	return ""
}

// clientID is the principal half of the account identity ("github|123" out of
// "github|123:workspace"), used for the log's client column.
func (i *codeiumRequestInfo) clientID() string {
	if i == nil {
		return ""
	}
	id := i.account
	if idx := strings.IndexByte(id, ':'); idx > 0 {
		id = id[:idx]
	}
	return id
}

// codeiumEffortLevels are the reasoning levels Devin encodes as a model-uid
// suffix (swe-2-high, claude-fable-5-2-max, gpt-6-2-astra-low). The request has
// no separate effort field: completion config #8 is byte-identical across the
// low/high/max fixtures. The set matches the levels the log's effort badge
// styles. Unlike the JSON providers, the value is parsed out of a name, so an
// unlisted suffix must not count — "session-titler" is not effort "titler".
var codeiumEffortLevels = map[string]bool{
	"low": true, "medium": true, "high": true, "xhigh": true, "max": true, "ultra": true, "persistent": true,
}

// codeiumModelEffort returns the reasoning effort encoded in a Codeium model uid,
// or "" when its last dash-separated segment is not a known effort level.
func codeiumModelEffort(model string) string {
	idx := strings.LastIndexByte(model, '-')
	if idx <= 0 {
		return ""
	}
	if suffix := strings.ToLower(model[idx+1:]); codeiumEffortLevels[suffix] {
		return suffix
	}
	return ""
}

// decodeCodeiumRequest decodes a chat request body whether it is Connect-framed
// (application/connect+proto) or a bare protobuf message (application/proto).
// contentEncoding is the request's HTTP Content-Encoding; the decode happens
// here so every caller shares one result.
//
// It never fails hard — on undecodable input it returns an info carrying the
// error, so callers still log what is known.
func decodeCodeiumRequest(body []byte, contentEncoding string) *codeiumRequestInfo {
	info := &codeiumRequestInfo{wireBytes: len(body)}
	if len(body) == 0 {
		info.err = fmt.Errorf("empty body")
		return info
	}
	if decoded := decodeBodyWithEncoding(body, contentEncoding); decoded != nil {
		body = decoded
	}

	msgs, err := codeiumRequestMessages(body)
	info.messages = len(msgs)
	if err != nil {
		info.err = err
	}
	if len(msgs) == 0 {
		return info
	}
	msg := msgs[0]
	info.raw = msg

	info.model, _ = msg.stringAt(21)
	info.sessionID, _ = msg.stringAt(16)
	info.account, _ = msg.stringAt(28)
	if meta := msg.messageAt(1); meta != nil {
		name, _ := meta.stringAt(1)
		version, _ := meta.stringAt(2)
		info.client = strings.Trim(strings.Join([]string{name, version}, "/"), "/")
	}
	return info
}

// codeiumRequestMessages returns the decoded protobuf messages of a request
// body plus the first decode error seen. For Connect-framed bodies each data
// envelope yields one message; for a bare-proto body it is the body itself.
func codeiumRequestMessages(body []byte) ([]protoMessage, error) {
	envs, rest, err := splitConnectEnvelopes(body)
	if err == nil && len(rest) == 0 && len(envs) > 0 {
		var msgs []protoMessage
		var firstErr error
		budget := int64(maxDecodedBytes)
		for _, env := range envs {
			if env.flags&connectFlagEndOfStream != 0 {
				continue
			}
			payload, perr := envelopeMessage(env, &budget)
			if perr != nil {
				if firstErr == nil {
					firstErr = perr
				}
				continue
			}
			msg, perr := parseProtoMessage(payload)
			if perr != nil && firstErr == nil {
				firstErr = perr
			}
			if len(msg) > 0 {
				msgs = append(msgs, msg)
			}
		}
		return msgs, firstErr
	}

	// Not Connect-framed: treat as a bare protobuf message (application/proto).
	msg, perr := parseProtoMessage(body)
	if len(msg) == 0 {
		if perr == nil {
			perr = fmt.Errorf("body is neither Connect-framed nor protobuf")
		}
		return nil, perr
	}
	return []protoMessage{msg}, perr
}

// --- chat message ---------------------------------------------------------

var codeiumMessageRoles = map[uint64]string{
	1: "user",
	2: "assistant",
	4: "tool",
}

// codeiumMessageInputItems renders one chat message as Responses-API-style
// input items — the shape ParsedBody.vue's request view already knows how to
// display (message / function_call / function_call_output / reasoning). A
// single wire message can therefore become several items: a reasoning replay,
// the message itself and one item per tool call. Fields the capture path does
// not map stay attached to the primary item as field_N, so no captured detail
// is dropped.
func codeiumMessageInputItems(m protoMessage) []map[string]any {
	role, _ := m.varintAt(2)
	roleName := codeiumMessageRoles[role]
	extras := renderedUnmappedFields(m, map[int]bool{
		1: true, 2: true, 3: true, 6: true, 7: true, 11: true, 22: true,
	})

	var items []map[string]any
	var primary map[string]any

	if thinking, ok := m.stringAt(11); ok {
		// ParsedBody's input fallback renders unknown item types as
		// "[reasoning]\n<content>" when a content field is present.
		items = append(items, map[string]any{"type": "reasoning", "content": thinking})
	}

	if roleName == "tool" {
		primary = map[string]any{"type": "function_call_output"}
		if id, ok := m.stringAt(7); ok {
			primary["call_id"] = id
		}
		if text, ok := m.stringAt(3); ok {
			primary["output"] = text
		}
		items = append(items, primary)
	} else {
		primary = map[string]any{"type": "message"}
		if roleName != "" {
			primary["role"] = roleName
		} else if role != 0 {
			primary["role"] = "role_" + strconv.FormatUint(role, 10)
		}
		if id, ok := m.stringAt(1); ok {
			primary["id"] = id
		}
		if text, ok := m.stringAt(3); ok {
			primary["content"] = text
		}
		if model, ok := m.stringAt(22); ok {
			primary["model"] = model
		}
		items = append(items, primary)
	}

	for _, tc := range m.messagesAt(6) {
		call := map[string]any{"type": "function_call"}
		if id, ok := tc.stringAt(1); ok {
			call["call_id"] = id
		}
		if name, ok := tc.stringAt(2); ok {
			call["name"] = name
		}
		if args, ok := tc.stringAt(3); ok {
			call["arguments"] = parseJSONish(args)
		}
		items = append(items, call)
	}

	for k, v := range extras {
		primary[k] = v
	}
	return items
}

// renderedUnmappedFields renders every field number not in seen under its
// "field_N" key, so mapped-out fields still reach the debug document.
func renderedUnmappedFields(m protoMessage, seen map[int]bool) map[string]any {
	out := map[string]any{}
	for num, fields := range groupFields(m) {
		if seen[num] {
			continue
		}
		out["field_"+strconv.Itoa(num)] = renderFieldValues(fields)
	}
	return out
}

// renderFieldValues renders a single field's value, or the list of values when
// the field number repeats.
func renderFieldValues(fields []protoField) any {
	if len(fields) == 1 {
		return renderProtoValue(fields[0])
	}
	vals := make([]any, len(fields))
	for i, f := range fields {
		vals[i] = renderProtoValue(f)
	}
	return vals
}

func groupFields(m protoMessage) map[int][]protoField {
	out := map[int][]protoField{}
	for _, f := range m {
		out[f.num] = append(out[f.num], f)
	}
	return out
}

// --- response stream parser -------------------------------------------------
//
// GetChatMessageResponse frame schema (confirmed against live captures; see the
// plan doc for the per-field evidence):
//
//	#1  string          stream message id ("bot-<uuid>")
//	#2  message         timestamp {#1 seconds, #2 nanos}
//	#3  string          text delta
//	#5  varint          finish reason — 1/3 length, 10 tool_calls, 11 filter
//	#6  message         tool-call delta {#1 call id, #2 name, #3 args JSON delta}
//	#7  message         ModelUsageStats — see codeiumUsageFieldNames
//	#9  string          reasoning delta
//	#10 string          sealed reasoning blob
//	#12 fixed64         elapsed seconds
//	#14 varint          credit cost
//	#15 string          upstream provider message id (e.g. "msg_…")
//	#17 string          turn id
//	#18 varint          committed credit cost
//	#21 string          reasoning envelope format ("sealed", "openai")
//	#22 fixed64         committed ACU cost
//	#23 string          actual model uid (router-assigned)
//	#28 message         Response Statistics display block

// codeiumStreamParser is the response-side counterpart of StreamParserWriter
// for Connect traffic: an io.Writer tee'd off the forwarding path that reads
// usage, first-token timing and the end-of-stream trailer out of the protobuf
// frames. It never returns an error — malformed input is recorded for the log
// and dropped, never propagated to the forwarding path.
type codeiumStreamParser struct {
	unary bool // application/proto: the whole body is one message

	buf        []byte
	dead       bool // framing failed; keep discarding
	usage      utils.StreamUsage
	firstToken *time.Time
	sawEOS     bool
	eosError   string
	decodeErr  error
	frameCount int
	wireBytes  int
}

// newCodeiumStreamParser builds a parser for the given response content type.
func newCodeiumStreamParser(contentType string) *codeiumStreamParser {
	return &codeiumStreamParser{unary: !strings.Contains(strings.ToLower(contentType), "application/connect")}
}

func (p *codeiumStreamParser) Write(b []byte) (int, error) {
	p.wireBytes += len(b)
	if p.dead {
		return len(b), nil
	}
	p.buf = append(p.buf, b...)
	if p.unary {
		return len(b), nil
	}

	envs, rest, err := splitConnectEnvelopes(p.buf)
	for _, env := range envs {
		p.consume(env)
	}
	if err != nil {
		p.fail(err)
		return len(b), nil
	}
	p.buf = append([]byte(nil), rest...)
	return len(b), nil
}

// fail records the first fatal framing error and stops all further parsing.
func (p *codeiumStreamParser) fail(err error) {
	if p.decodeErr == nil {
		p.decodeErr = err
	}
	p.dead = true
	p.buf = nil
}

// note records a non-fatal decode error (a single bad envelope or message does
// not poison the rest of the stream).
func (p *codeiumStreamParser) note(err error) {
	if p.decodeErr == nil {
		p.decodeErr = err
	}
}

func (p *codeiumStreamParser) consume(env connectEnvelope) {
	budget := int64(maxDecodedBytes) // per envelope, since none is kept
	payload, err := envelopeMessage(env, &budget)
	if err != nil {
		p.note(err)
		return
	}
	if env.flags&connectFlagEndOfStream != 0 {
		p.sawEOS = true
		p.consumeEOS(payload)
		return
	}
	msg, perr := parseProtoMessage(payload)
	if perr != nil {
		p.note(perr)
	}
	p.consumeFrame(msg)
}

// consumeFrame pulls usage, content and the finish marker out of one decoded
// frame. Fields are cumulative, so the latest value wins.
func (p *codeiumStreamParser) consumeFrame(msg protoMessage) {
	p.frameCount++
	if s, _ := msg.stringAt(3); s != "" || len(msg.messagesAt(6)) > 0 {
		p.markFirstToken()
	} else if s, _ := msg.stringAt(9); s != "" {
		p.markFirstToken()
	}
	for _, stats := range msg.messagesAt(7) {
		u, ok := codeiumUsageFromStats(stats)
		if !ok {
			// The same field number also carries a model-info header frame
			// with no counters — skip it rather than zero the totals.
			continue
		}
		p.usage = u
	}
}

// codeiumUsageFromStats maps the ModelUsageStats message carried in response
// frame #7 to the log's usage record: #2 input, #3 output, #5 cache read,
// #9 model. #4 is backend-dependent — see codeiumStatsOpenAIBackend. Returns
// false for the header frame that shares the field number but carries no
// counters. Single source for both the stream parser and the debug renderer.
func codeiumUsageFromStats(stats protoMessage) (utils.StreamUsage, bool) {
	in, hasIn := stats.varintAt(2)
	out, hasOut := stats.varintAt(3)
	if !hasIn && !hasOut {
		return utils.StreamUsage{}, false
	}
	u := utils.StreamUsage{InputTokens: int(in), OutputTokens: int(out)}
	if v, ok := stats.varintAt(4); ok {
		if codeiumStatsOpenAIBackend(stats) {
			u.InputTokens += int(v)
		} else {
			u.CacheCreationInputTokens = int(v)
		}
	}
	if v, ok := stats.varintAt(5); ok {
		u.CacheReadInputTokens = int(v)
	}
	if s, ok := stats.stringAt(9); ok {
		u.Model = s
	}
	return u, true
}

// codeiumStatsOpenAIBackend reports whether the stats message's echo of the
// upstream response headers (#8, name/value pairs) names an openai-* header,
// identifying an OpenAI-served model. Field #4 is cache-creation only on
// Anthropic-style usage (claude fixture: 3646 uncached + 2265 creation = the
// #28 display block's 5911 input); an OpenAI backend has no cache writes, so
// there #4 is additional input the display folds into input_tokens (astra:
// 3 + 11385 = 11388). Backends without the marker keep the Anthropic reading
// — the only other observed family, swe-2, has Anthropic-style cache reads.
func codeiumStatsOpenAIBackend(stats protoMessage) bool {
	for _, hdr := range stats.messagesAt(8) {
		name, _ := hdr.stringAt(1)
		if strings.HasPrefix(strings.ToLower(name), "openai-") {
			return true
		}
	}
	return false
}

func (p *codeiumStreamParser) markFirstToken() {
	if p.firstToken == nil {
		t := time.Now()
		p.firstToken = &t
	}
}

// finish validates the end of a framed stream or decodes a buffered unary body.
func (p *codeiumStreamParser) finish() {
	if !p.unary {
		switch {
		case len(p.buf) > 0:
			p.note(fmt.Errorf("connect: truncated envelope (%d buffered bytes)", len(p.buf)))
		case !p.sawEOS:
			p.note(fmt.Errorf("connect: missing end-of-stream envelope"))
		}
		return
	}
	if len(p.buf) == 0 {
		return
	}
	msg, err := parseProtoMessage(p.buf)
	if err != nil {
		p.note(err)
	}
	p.consumeFrame(msg)
	p.buf = nil
}

func (p *codeiumStreamParser) GetUsage() *utils.StreamUsage {
	p.usage.TotalTokens = p.usage.InputTokens + p.usage.OutputTokens +
		p.usage.CacheCreationInputTokens + p.usage.CacheReadInputTokens
	return &p.usage
}

func (p *codeiumStreamParser) GetFirstTokenTime() *time.Time {
	return p.firstToken
}

func (p *codeiumStreamParser) DecodeError() error {
	return p.decodeErr
}

func (p *codeiumStreamParser) EOSError() string {
	return p.eosError
}

func (p *codeiumStreamParser) consumeEOS(payload []byte) {
	var trailer *struct {
		Error *struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal(payload, &trailer); err != nil {
		p.note(fmt.Errorf("connect: invalid end-of-stream JSON: %w", err))
		return
	}
	if trailer == nil {
		p.note(fmt.Errorf("connect: end-of-stream JSON must be an object"))
		return
	}
	if trailer.Error == nil {
		return
	}
	msg := strings.TrimSpace(trailer.Error.Message)
	switch {
	case trailer.Error.Code == "":
		p.eosError = msg
	case msg == "":
		p.eosError = trailer.Error.Code
	default:
		p.eosError = trailer.Error.Code + ": " + msg
	}
}

func codeiumFinishReason(v int64) string {
	switch v {
	case 1, 3:
		return "length"
	case 10:
		return "tool_calls"
	case 11:
		return "content_filter"
	default:
		return "stop"
	}
}

// codeiumClientSession returns (clientID, sessionID) for a chat request: the
// principal half of the account identity and the cascade id.
func codeiumClientSession(info *codeiumRequestInfo) (string, string) {
	if info == nil {
		return "", ""
	}
	return info.clientID(), info.sessionID
}

// --- debug renderers --------------------------------------------------------
//
// The debug log stores bodies as strings; for protobuf that string is a
// readable JSON document. The shape deliberately matches what ParsedBody.vue
// already renders (model/system/messages/tools on the request side,
// model/output/usage on the response side) so the existing detail view shows
// Codeium traffic like every other provider, with unmapped fields preserved
// as "field_N".

const codeiumRedactedValue = "<redacted>"

// codeiumRequestDebugJSON decodes a GetChatMessage request body into a readable
// JSON document. Returns nil when the body has no decodable content, leaving
// the caller's raw representation in place.
func codeiumRequestDebugJSON(body []byte, contentEncoding string) []byte {
	if len(body) == 0 {
		return nil
	}
	return codeiumRequestDebugDoc(decodeCodeiumRequest(body, contentEncoding))
}

// codeiumRequestDebugDoc renders the already-decoded request info, reusing the
// one decode the request path performed. The body is protobuf — never store
// its raw bytes in the document: the leading Metadata field carries the
// session token and user JWT.
func codeiumRequestDebugDoc(info *codeiumRequestInfo) []byte {
	if info == nil {
		return nil
	}
	msg := info.raw
	if len(msg) == 0 {
		return codeiumRequestFallbackDebugJSON("codeium connect+proto request", info.wireBytes, info.err)
	}

	doc := map[string]any{
		"format":     "codeium connect+proto GetChatMessage",
		"stream":     true,
		"wire_bytes": info.wireBytes,
	}
	if info.err != nil {
		doc["decode_error"] = info.err.Error()
	}
	if model, ok := msg.stringAt(21); ok {
		doc["model"] = model
	}
	if system, ok := msg.stringAt(2); ok {
		doc["system"] = system
	}
	if meta := msg.messageAt(1); meta != nil {
		doc["metadata"] = codeiumMetadataDebug(meta)
	}
	if id, ok := msg.stringAt(16); ok {
		doc["cascade_id"] = id
	}
	if id, ok := msg.stringAt(22); ok {
		doc["execution_id"] = id
	}
	if acct, ok := msg.stringAt(28); ok {
		doc["account"] = acct
	}
	if key, ok := msg.stringAt(27); ok {
		doc["prompt_cache_key"] = key
	}

	// The chat history renders as Responses-API-style input items so the
	// detail view's existing request parser shows tool calls and reasoning
	// verbatim instead of dropping them.
	var input []map[string]any
	for _, m := range msg.messagesAt(3) {
		input = append(input, codeiumMessageInputItems(m)...)
	}
	if len(input) > 0 {
		doc["input"] = input
	}

	var tools []map[string]any
	for _, t := range msg.messagesAt(10) {
		tool := map[string]any{}
		if name, ok := t.stringAt(1); ok {
			tool["name"] = name
		}
		if desc, ok := t.stringAt(2); ok {
			tool["description"] = desc
		}
		if schema, ok := t.stringAt(3); ok {
			tool["input_schema"] = parseJSONish(schema)
		}
		tools = append(tools, tool)
	}
	if len(tools) > 0 {
		doc["tools"] = tools
	}

	// Everything else the schema holds — request type #7, completion config
	// #8, cache options #13, prompt id #17, assignment JWT #26 and any future
	// fields — stays visible as generically rendered fields.
	seen := map[int]bool{1: true, 2: true, 3: true, 10: true, 16: true, 21: true, 22: true, 27: true, 28: true}
	for key, value := range renderedUnmappedFields(msg, seen) {
		doc[key] = value
	}
	if _, has26 := groupFields(msg)[26]; has26 {
		doc["field_26"] = codeiumRedactedValue // modelAssignmentJwt is a credential
	}

	out, merr := json.Marshal(doc)
	if merr != nil {
		return codeiumRequestFallbackDebugJSON("codeium connect+proto request", info.wireBytes, merr)
	}
	return out
}

// codeiumMetadataDebug renders the request's Metadata message, redacting the
// credentials it carries (apiKey #3, userJwt #21 — both already masked in the
// header copy the debug log keeps).
func codeiumMetadataDebug(meta protoMessage) map[string]any {
	out := map[string]any{}
	names := map[int]string{
		1: "ide_name", 2: "extension_version", 4: "locale", 5: "os",
		7: "ide_version", 9: "request_id", 10: "session_id",
		12: "ide_type", 16: "timestamp", 25: "trigger_id", 28: "ide_type_2",
		30: "display_slots",
	}
	rendered := renderProtoMessage(meta, names)
	for num, fields := range groupFields(meta) {
		if num == 3 || num == 21 {
			if len(fields) > 0 {
				out["field_credential_"+strconv.Itoa(num)] = codeiumRedactedValue
			}
			continue
		}
		key := names[num]
		if key == "" {
			key = "field_" + strconv.Itoa(num)
		}
		out[key] = rendered[key]
	}
	return out
}

// codeiumResponseDebugJSON decodes a GetChatMessage response body — a Connect
// envelope stream or a bare unary message — into a readable JSON document.
func codeiumResponseDebugJSON(body []byte, contentType string) []byte {
	if len(body) == 0 {
		return nil
	}
	// JSON and SSE bodies on this path are upstream error responses — leave
	// them readable as-is rather than replacing them with a decode failure.
	if !isCodeiumContentType(contentType) {
		return nil
	}
	doc := map[string]any{
		"format":     "codeium connect+proto GetChatMessage (stream)",
		"wire_bytes": len(body),
	}

	unary := !strings.Contains(strings.ToLower(contentType), "application/connect")
	if unary {
		doc["format"] = "codeium proto GetChatMessage (unary)"
		msg, err := parseProtoMessage(body)
		if len(msg) == 0 {
			return codeiumFallbackDebugJSON(doc["format"].(string), body, err)
		}
		codeiumRenderFrames(doc, []protoMessage{msg}, nil, nil)
		out, merr := json.Marshal(doc)
		if merr != nil {
			return codeiumFallbackDebugJSON(doc["format"].(string), body, merr)
		}
		return out
	}

	envs, rest, err := splitConnectEnvelopes(body)
	if err != nil {
		return codeiumFallbackDebugJSON(doc["format"].(string), body, err)
	}

	var frames []protoMessage
	var events []map[string]any
	var eos []byte
	var firstErr error
	budget := int64(maxDecodedBytes)
	for _, env := range envs {
		payload, perr := envelopeMessage(env, &budget)
		if perr != nil {
			if firstErr == nil {
				firstErr = perr
			}
			continue
		}
		if env.flags&connectFlagEndOfStream != 0 {
			eos = payload
			continue
		}
		msg, perr := parseProtoMessage(payload)
		if perr != nil && firstErr == nil {
			firstErr = perr
		}
		frames = append(frames, msg)
		events = append(events, codeiumFrameDebug(msg))
	}
	codeiumRenderFrames(doc, frames, events, eos)
	if len(rest) > 0 {
		doc["trailing_undecoded_bytes"] = len(rest)
	}
	if firstErr != nil {
		doc["decode_error"] = firstErr.Error()
	}

	out, merr := json.Marshal(doc)
	if merr != nil {
		return codeiumFallbackDebugJSON(doc["format"].(string), body, merr)
	}
	return out
}

// codeiumRenderFrames aggregates decoded frames into the readable document:
// reconstructed output items (ParsedBody-compatible), usage, upstream identity
// and the per-frame event log.
func codeiumRenderFrames(doc map[string]any, frames []protoMessage, events []map[string]any, eos []byte) {
	var text, reasoning strings.Builder
	type toolCall struct {
		id   string
		name string
		args strings.Builder
	}
	var calls []*toolCall
	callByID := map[string]*toolCall{}

	usage := &utils.StreamUsage{}
	var messageID, upstreamID, actualModel string
	var finish int64
	var hasFinish bool
	var credits map[string]any
	var upstreamHeaders []map[string]any

	for _, msg := range frames {
		if s, ok := msg.stringAt(1); ok && messageID == "" {
			messageID = s
		}
		if s, ok := msg.stringAt(3); ok {
			text.WriteString(s)
		}
		if s, ok := msg.stringAt(9); ok {
			reasoning.WriteString(s)
		}
		if s, ok := msg.stringAt(15); ok {
			upstreamID = s
		}
		if s, ok := msg.stringAt(23); ok {
			actualModel = s
		}
		for _, tc := range msg.messagesAt(6) {
			id, _ := tc.stringAt(1)
			name, _ := tc.stringAt(2)
			args, _ := tc.stringAt(3)
			c := callByID[id]
			if c == nil {
				c = &toolCall{id: id}
				callByID[id] = c
				calls = append(calls, c)
			}
			if name != "" {
				c.name = name
			}
			c.args.WriteString(args)
		}
		for _, stats := range msg.messagesAt(7) {
			u, ok := codeiumUsageFromStats(stats)
			if !ok {
				continue
			}
			usage = &u
			if s, ok := stats.stringAt(7); ok && upstreamID == "" {
				upstreamID = s
			}
			for _, h := range stats.messagesAt(8) {
				name, _ := h.stringAt(1)
				value, _ := h.stringAt(2)
				if name != "" {
					upstreamHeaders = append(upstreamHeaders, map[string]any{"name": name, "value": value})
				}
			}
		}
		if v, ok := msg.varintAt(5); ok {
			finish = int64(v)
			hasFinish = true
		}
		cost := map[string]any{}
		if v, ok := msg.varintAt(14); ok {
			cost["credit_cost"] = v
		}
		if v, ok := msg.varintAt(18); ok {
			cost["committed_credit_cost"] = v
		}
		if v, ok := msg.float64At(22); ok {
			cost["committed_acu_cost"] = v
		}
		if len(cost) > 0 {
			credits = cost
		}
	}

	if messageID != "" {
		doc["message_id"] = messageID
	}
	if usage.Model != "" {
		doc["model"] = usage.Model
	}
	if actualModel != "" {
		doc["actual_model"] = actualModel
	}

	var output []map[string]any
	if reasoning.Len() > 0 {
		output = append(output, map[string]any{
			"type":    "reasoning",
			"summary": []map[string]any{{"type": "summary_text", "text": reasoning.String()}},
		})
	}
	if text.Len() > 0 {
		output = append(output, map[string]any{
			"type":    "message",
			"content": []map[string]any{{"type": "output_text", "text": text.String()}},
		})
	}
	for _, c := range calls {
		output = append(output, map[string]any{
			"type":      "function_call",
			"call_id":   c.id,
			"name":      c.name,
			"arguments": parseJSONish(c.args.String()),
		})
	}
	if len(output) > 0 {
		doc["output"] = output
	}

	if usage.InputTokens+usage.OutputTokens+usage.CacheCreationInputTokens+usage.CacheReadInputTokens > 0 {
		doc["usage"] = map[string]any{
			"input_tokens":                usage.InputTokens,
			"output_tokens":               usage.OutputTokens,
			"cache_creation_input_tokens": usage.CacheCreationInputTokens,
			"cache_read_input_tokens":     usage.CacheReadInputTokens,
			"total_tokens":                usage.InputTokens + usage.OutputTokens + usage.CacheCreationInputTokens + usage.CacheReadInputTokens,
		}
	}
	if hasFinish {
		doc["finish_reason"] = codeiumFinishReason(finish)
	}
	if upstreamID != "" || len(upstreamHeaders) > 0 {
		up := map[string]any{}
		if upstreamID != "" {
			up["message_id"] = upstreamID
		}
		if len(upstreamHeaders) > 0 {
			up["headers"] = upstreamHeaders
		}
		doc["upstream"] = up
	}
	if len(credits) > 0 {
		doc["credits"] = credits
	}
	if len(eos) > 0 {
		doc["end_of_stream"] = parseJSONish(string(eos))
	}
	if len(events) > 0 {
		const maxDebugEvents = 500
		if len(events) > maxDebugEvents {
			doc["events_truncated"] = len(events) - maxDebugEvents
			events = events[:maxDebugEvents]
		}
		doc["events"] = events
	}
}

// codeiumFrameDebug renders one response frame with semantic field names;
// unmapped fields stay visible as field_N.
func codeiumFrameDebug(msg protoMessage) map[string]any {
	var codeiumFrameFieldNames = map[int]string{
		1: "message_id", 3: "text_delta", 5: "finish_reason",
		9: "reasoning_delta", 10: "sealed_reasoning", 12: "elapsed_seconds",
		14: "credit_cost", 15: "upstream_message_id", 17: "turn_id",
		18: "committed_credit_cost", 21: "sealed_format", 22: "committed_acu_cost",
		23: "actual_model", 28: "statistics",
	}
	out := map[string]any{}
	for num, fields := range groupFields(msg) {
		key := codeiumFrameFieldNames[num]
		if key == "" {
			key = "field_" + strconv.Itoa(num)
		}
		switch num {
		case 2: // timestamp {seconds, nanos}
			ts := fields[0]
			rendered := false
			if ts.wire == protoWireBytes {
				if nested, err := parseProtoMessage(ts.bytes); err == nil {
					if secs, ok := nested.varintAt(1); ok {
						nanos, _ := nested.varintAt(2)
						out[key] = time.Unix(int64(secs), int64(nanos)).UTC().Format(time.RFC3339Nano)
						rendered = true
					}
				}
			}
			if !rendered {
				out[key] = renderProtoValue(ts)
			}
		case 6: // tool-call delta
			var rendered []map[string]any
			for _, f := range fields {
				nested, err := parseProtoMessage(f.bytes)
				if err != nil {
					rendered = append(rendered, map[string]any{"undecoded": true})
					continue
				}
				tc := map[string]any{}
				if id, ok := nested.stringAt(1); ok {
					tc["tool_call_id"] = id
				}
				if name, ok := nested.stringAt(2); ok {
					tc["name"] = name
				}
				if args, ok := nested.stringAt(3); ok {
					tc["arguments_delta"] = args
				}
				rendered = append(rendered, tc)
			}
			if len(rendered) == 1 {
				out["tool_call_delta"] = rendered[0]
			} else {
				out["tool_call_delta"] = rendered
			}
		case 7: // ModelUsageStats
			var rendered []map[string]any
			for _, f := range fields {
				nested, err := parseProtoMessage(f.bytes)
				if err != nil {
					continue
				}
				rendered = append(rendered, codeiumUsageDebug(nested))
			}
			if len(rendered) == 1 {
				out["model_usage"] = rendered[0]
			} else {
				out["model_usage"] = rendered
			}
		case 5:
			v, _ := msg.varintAt(5)
			out[key] = codeiumFinishReason(int64(v))
		default:
			out[key] = renderFieldValues(fields)
		}
	}
	return out
}

// codeiumUsageDebug renders the ModelUsageStats message carried in frame #7.
func codeiumUsageDebug(stats protoMessage) map[string]any {
	out := map[string]any{}
	seen := map[int]bool{2: true, 3: true, 4: true, 5: true, 7: true, 8: true, 9: true}
	if usage, ok := codeiumUsageFromStats(stats); ok {
		out["input_tokens"] = usage.InputTokens
		out["output_tokens"] = usage.OutputTokens
		out["cache_creation_input_tokens"] = usage.CacheCreationInputTokens
		out["cache_read_input_tokens"] = usage.CacheReadInputTokens
	}
	if s, ok := stats.stringAt(7); ok {
		out["upstream_message_id"] = s
	}
	var headers []map[string]any
	for _, h := range stats.messagesAt(8) {
		name, _ := h.stringAt(1)
		value, _ := h.stringAt(2)
		if name != "" {
			headers = append(headers, map[string]any{"name": name, "value": value})
		}
	}
	if len(headers) > 0 {
		out["upstream_headers"] = headers
	}
	if s, ok := stats.stringAt(9); ok {
		out["model"] = s
	}
	for key, value := range renderedUnmappedFields(stats, seen) {
		out[key] = value
	}
	return out
}

// codeiumRequestFallbackDebugJSON renders a minimal document when request
// decoding fails. It deliberately receives no body: an undecoded request
// starts with the Metadata field, which carries the session token and user
// JWT — storing any raw preview would bypass the credential redaction.
func codeiumRequestFallbackDebugJSON(format string, wireBytes int, err error) []byte {
	doc := map[string]any{
		"format":     format,
		"wire_bytes": wireBytes,
	}
	if err != nil {
		doc["decode_error"] = err.Error()
	}
	out, merr := json.Marshal(doc)
	if merr != nil {
		return nil
	}
	return out
}

// codeiumFallbackDebugJSON renders a minimal document when response decoding
// fails. Unlike the request side, a UTF-8 preview prefix is kept — a response
// body carries model output, never client credentials.
func codeiumFallbackDebugJSON(format string, body []byte, err error) []byte {
	doc := map[string]any{
		"format":     format,
		"wire_bytes": len(body),
	}
	if err != nil {
		doc["decode_error"] = err.Error()
	}
	// If any of the body is readable UTF-8, keep a preview; otherwise leave
	// the entry header (path, headers, size) to describe it.
	preview := body
	if len(preview) > 512 {
		preview = preview[:512]
	}
	if utf8.Valid(preview) {
		doc["raw_preview"] = string(preview)
	}
	out, merr := json.Marshal(doc)
	if merr != nil {
		return nil
	}
	return out
}

// parseJSONish returns s decoded when it is JSON, else s itself. Tool schemas,
// tool-call arguments and EOS trailers all ride as embedded JSON strings.
func parseJSONish(s string) any {
	s = strings.TrimSpace(s)
	if s == "" {
		return ""
	}
	var v any
	if err := json.Unmarshal([]byte(s), &v); err == nil {
		return v
	}
	return s
}
