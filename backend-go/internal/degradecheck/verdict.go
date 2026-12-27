package degradecheck

import (
	"bufio"
	"bytes"
	"io"
	"strings"

	"github.com/tidwall/gjson"
)

// Outcome is what a response showed about the model behind it.
type Outcome int

const (
	// Inconclusive: the upstream failed, was cut off or broke before it could answer. The response
	// is handled as if it had not been checked.
	Inconclusive Outcome = iota
	Pass
	WrongAnswer
	// NoAnswer: the model replied or called a tool without answering. Degraded models do this in
	// long conversations, so it is not a pass.
	NoAnswer
)

// Verdict is the outcome of one response. Answer is set for Pass and WrongAnswer.
type Verdict struct {
	Outcome Outcome
	Answer  string
}

// Degraded reports whether the response must not reach the client.
func (v Verdict) Degraded() bool {
	return v.Outcome == WrongAnswer || v.Outcome == NoAnswer
}

// Label is the form stored in the request log.
func (v Verdict) Label() string {
	switch v.Outcome {
	case Pass:
		return "pass"
	case WrongAnswer:
		return "wrong:" + v.Answer
	case NoAnswer:
		return "none"
	default:
		return "inconclusive"
	}
}

func judge(text string) (Verdict, bool) {
	match := answerTag.FindStringSubmatch(text)
	if match == nil {
		return Verdict{}, false
	}
	if accepted(match[1]) {
		return Verdict{Outcome: Pass, Answer: match[1]}, true
	}
	return Verdict{Outcome: WrongAnswer, Answer: match[1]}, true
}

// Stream is a checked Responses SSE body.
type Stream struct {
	Verdict Verdict
	// Held is everything read to reach the verdict, unmodified.
	Held []byte
	// Body replays the response from its first byte with the answer removed, then continues live.
	// Closing it closes the upstream body.
	Body io.ReadCloser

	detector *streamDetector
	filter   *streamFilter
}

// Account is the upstream account that served the response, or "" while none has been named. Some
// upstreams name it only in the last event.
func (s *Stream) Account() string {
	if s.filter.account != "" {
		return s.filter.account
	}
	return s.detector.account
}

// CheckStream reads an SSE body until the answer, or its absence, is known. It holds everything it
// reads: nothing may reach the client before the verdict.
func CheckStream(body io.ReadCloser) *Stream {
	reader := bufio.NewReaderSize(body, 64*1024)
	var held bytes.Buffer
	detector := &streamDetector{text: make(map[string]*strings.Builder)}

	verdict := Verdict{Outcome: Inconclusive}
	var readErr error
	for readErr == nil {
		var frame []byte
		frame, readErr = readFrame(reader)
		held.Write(frame)
		if found, done := detector.observe(frame); done {
			verdict = found
			break
		}
	}

	rest := io.Reader(reader)
	if readErr != nil {
		// The reader is spent; repeat how it ended so a broken stream is not mistaken for a full one.
		rest = errReader{readErr}
	}
	stream := newStream(io.MultiReader(bytes.NewReader(held.Bytes()), rest), body)
	stream.Verdict, stream.Held, stream.detector = verdict, held.Bytes(), detector
	return stream
}

// StripStream removes answers from a response that is not checked.
func StripStream(body io.ReadCloser) *Stream { return newStream(body, body) }

func newStream(r io.Reader, closer io.Closer) *Stream {
	filter := newStreamFilter()
	return &Stream{
		Body:     &strippedBody{reader: bufio.NewReaderSize(r, 64*1024), closer: closer, filter: filter},
		detector: &streamDetector{},
		filter:   filter,
	}
}

// CheckBody is the non-streaming counterpart. It returns the body with the answer removed.
func CheckBody(body []byte) (verdict Verdict, account string, stripped []byte) {
	verdict = Verdict{Outcome: Inconclusive}
	output := gjson.GetBytes(body, "output")
	if output.IsArray() && gjson.GetBytes(body, "status").String() != "incomplete" {
		verdict = judgeOutput(output)
	}
	return verdict, gjson.GetBytes(body, "safety_identifier").String(), stripOutput(body, "output")
}

type errReader struct{ err error }

func (r errReader) Read([]byte) (int, error) { return 0, r.err }

// readFrame returns one SSE event including its blank line. The last frame may lack one.
func readFrame(reader *bufio.Reader) ([]byte, error) {
	var frame []byte
	for {
		line, err := reader.ReadBytes('\n')
		frame = append(frame, line...)
		if err != nil {
			return frame, err
		}
		if len(bytes.TrimRight(line, "\r\n")) == 0 {
			return frame, nil
		}
	}
}

// frameData returns the JSON payload of a frame, or nil for comments and the [DONE] marker.
func frameData(frame []byte) []byte {
	var data [][]byte
	for _, line := range bytes.Split(frame, []byte("\n")) {
		if value, ok := bytes.CutPrefix(line, []byte("data:")); ok {
			data = append(data, bytes.TrimSpace(value))
		}
	}
	payload := bytes.Join(data, []byte("\n"))
	if len(payload) == 0 || payload[0] != '{' {
		return nil
	}
	return payload
}

type streamDetector struct {
	text    map[string]*strings.Builder
	account string
}

func (d *streamDetector) observe(frame []byte) (Verdict, bool) {
	data := frameData(frame)
	if data == nil {
		return Verdict{}, false
	}
	if account := gjson.GetBytes(data, "response.safety_identifier").String(); account != "" {
		d.account = account
	}

	switch gjson.GetBytes(data, "type").String() {
	case "response.output_text.delta":
		key, delta := partKey(data), gjson.GetBytes(data, "delta").String()
		if d.text[key] == nil {
			d.text[key] = &strings.Builder{}
		}
		d.text[key].WriteString(delta)
		// Only a closing bracket can complete an answer; rescanning a long reply per delta is costly.
		if strings.Contains(delta, ">") {
			return judge(d.text[key].String())
		}
	case "response.output_text.done":
		return judge(gjson.GetBytes(data, "text").String())
	case "response.output_item.added":
		return judgeItem(gjson.GetBytes(data, "item"), false)
	case "response.output_item.done":
		return judgeItem(gjson.GetBytes(data, "item"), true)
	case "response.completed", "response.done":
		return judgeOutput(gjson.GetBytes(data, "response.output")), true
	case "response.failed", "response.incomplete", "error":
		return Verdict{Outcome: Inconclusive}, true
	}
	return Verdict{}, false
}

// judgeItem decides on one output item. Reasoning comes before the answer; anything else that is
// not a message means the model moved on without answering.
func judgeItem(item gjson.Result, complete bool) (Verdict, bool) {
	switch item.Get("type").String() {
	case "message":
		if complete {
			return judge(messageText(item))
		}
		return Verdict{}, false
	case "reasoning", "":
		return Verdict{}, false
	default:
		return Verdict{Outcome: NoAnswer}, true
	}
}

func judgeOutput(output gjson.Result) Verdict {
	verdict, found := Verdict{Outcome: NoAnswer}, false
	output.ForEach(func(_, item gjson.Result) bool {
		if v, done := judgeItem(item, true); done {
			verdict, found = v, true
		}
		return !found
	})
	return verdict
}

func messageText(item gjson.Result) string {
	var text strings.Builder
	item.Get("content").ForEach(func(_, part gjson.Result) bool {
		text.WriteString(part.Get("text").String())
		return true
	})
	return text.String()
}

func partKey(data []byte) string {
	index := gjson.GetManyBytes(data, "output_index", "content_index")
	return index[0].Raw + "/" + index[1].Raw
}

type strippedBody struct {
	reader  *bufio.Reader
	closer  io.Closer
	filter  *streamFilter
	pending []byte
	err     error
}

func (b *strippedBody) Read(p []byte) (int, error) {
	for len(b.pending) == 0 {
		if b.err != nil {
			return 0, b.err
		}
		frame, err := readFrame(b.reader)
		b.pending = b.filter.apply(frame)
		b.err = err
	}
	n := copy(p, b.pending)
	b.pending = b.pending[n:]
	return n, nil
}

func (b *strippedBody) Close() error { return b.closer.Close() }
