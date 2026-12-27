package degradecheck

import (
	"bytes"
	"strconv"
	"strings"

	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"
)

func stripAnswer(text string) string {
	return answerTag.ReplaceAllString(text, "")
}

// textStripper removes answers from text that arrives in pieces. Joined, its output equals
// stripAnswer of the joined input.
type textStripper struct {
	pending string
	// trimming: an answer just ended, so whitespace that follows belongs to it.
	trimming bool
}

func (s *textStripper) push(delta string) string {
	s.pending += delta
	var out strings.Builder
	for s.pending != "" {
		if s.trimming {
			s.pending = strings.TrimLeft(s.pending, " \t\r\n\f")
			if s.pending == "" {
				break
			}
			s.trimming = false
		}
		start := strings.IndexByte(s.pending, '<')
		if start < 0 {
			out.WriteString(s.pending)
			s.pending = ""
			break
		}
		out.WriteString(s.pending[:start])
		s.pending = s.pending[start:]

		if match := answerTag.FindStringIndex(s.pending); match != nil && match[0] == 0 {
			s.pending = s.pending[match[1]:]
			s.trimming = true
			continue
		}
		if couldBecomeAnswer(s.pending) {
			break
		}
		out.WriteByte('<')
		s.pending = s.pending[1:]
	}
	return out.String()
}

// flush releases text held back as a possible answer that never completed.
func (s *textStripper) flush() string {
	rest := s.pending
	s.pending = ""
	return rest
}

func couldBecomeAnswer(text string) bool {
	if len(text) <= len(tagOpen) {
		return strings.HasPrefix(tagOpen, text)
	}
	answer, ok := strings.CutPrefix(text, tagOpen)
	if !ok {
		return false
	}
	answer, closing, found := strings.Cut(answer, "<")
	if strings.Contains(answer, "\n") || len([]rune(answer)) > maxAnswerLen {
		return false
	}
	return !found || strings.HasPrefix(tagClose, "<"+closing)
}

// streamFilter removes answers from the events of one response.
type streamFilter struct {
	messages map[string]*messageState
	account  string
}

// messageState holds back a message's events until it has text of its own, so a message that only
// carried the answer disappears instead of reaching the client empty.
type messageState struct {
	parts map[string]*textStripper
	held  []byte
	open  bool
}

func newStreamFilter() *streamFilter {
	return &streamFilter{messages: make(map[string]*messageState)}
}

func (f *streamFilter) apply(frame []byte) []byte {
	data := frameData(frame)
	if data == nil {
		return frame
	}
	if account := gjson.GetBytes(data, "response.safety_identifier").String(); account != "" {
		f.account = account
	}
	index := gjson.GetBytes(data, "output_index").Raw

	switch gjson.GetBytes(data, "type").String() {
	case "response.output_item.added":
		if gjson.GetBytes(data, "item.type").String() != "message" {
			return frame
		}
		f.messages[index] = &messageState{parts: make(map[string]*textStripper), held: frame}
		return nil

	case "response.output_text.delta":
		message := f.messages[index]
		if message == nil {
			return frame
		}
		text := message.part(data).push(gjson.GetBytes(data, "delta").String())
		if text == "" {
			return nil
		}
		return message.release(replaceText(frame, data, "delta", text))

	case "response.output_text.done":
		message := f.messages[index]
		if message == nil {
			return frame
		}
		text := stripAnswer(gjson.GetBytes(data, "text").String())
		out := replaceText(frame, data, "text", text)
		if rest := message.part(data).flush(); rest != "" {
			out = append(deltaFrame(data, rest), out...)
		}
		return message.emit(out, text != "")

	case "response.content_part.done":
		message := f.messages[index]
		if message == nil {
			return frame
		}
		text := stripAnswer(gjson.GetBytes(data, "part.text").String())
		return message.emit(replaceText(frame, data, "part.text", text), text != "")

	case "response.output_item.done":
		message := f.messages[index]
		if message == nil {
			return frame
		}
		delete(f.messages, index)
		item, empty := stripMessage(gjson.GetBytes(data, "item"))
		if empty {
			return nil
		}
		replaced, err := sjson.SetRawBytes(data, "item", []byte(item))
		if err != nil {
			return message.release(frame)
		}
		return message.release(withData(frame, replaced))

	case "response.completed", "response.done", "response.incomplete", "response.failed":
		return withData(frame, stripOutput(data, "response.output"))
	}

	if message := f.messages[index]; index != "" && message != nil {
		return message.emit(frame, false)
	}
	return frame
}

func (m *messageState) part(data []byte) *textStripper {
	key := gjson.GetBytes(data, "content_index").Raw
	if m.parts[key] == nil {
		m.parts[key] = &textStripper{}
	}
	return m.parts[key]
}

// emit passes a frame on when the message is open or hasText opens it, and holds it otherwise.
func (m *messageState) emit(frame []byte, hasText bool) []byte {
	if m.open || hasText {
		return m.release(frame)
	}
	m.held = append(m.held, frame...)
	return nil
}

func (m *messageState) release(frame []byte) []byte {
	out := append(bytes.Clone(m.held), frame...)
	m.held, m.open = nil, true
	return out
}

// stripMessage removes answers from a message item. empty reports a message that had nothing else.
func stripMessage(item gjson.Result) (raw string, empty bool) {
	raw = item.Raw
	changed, hasContent := false, false
	item.Get("content").ForEach(func(key, part gjson.Result) bool {
		text := part.Get("text")
		if !text.Exists() {
			hasContent = true
			return true
		}
		cleaned := stripAnswer(text.String())
		if cleaned != "" {
			hasContent = true
		}
		if cleaned != text.String() {
			if updated, err := sjson.Set(raw, "content."+strconv.FormatInt(key.Int(), 10)+".text", cleaned); err == nil {
				raw, changed = updated, true
			}
		}
		return true
	})
	return raw, changed && !hasContent
}

// stripOutput removes answers from the output items at path, and items left empty by that.
func stripOutput(body []byte, path string) []byte {
	output := gjson.GetBytes(body, path)
	if !output.IsArray() {
		return body
	}
	kept, changed := []string{}, false
	output.ForEach(func(_, item gjson.Result) bool {
		if item.Get("type").String() != "message" {
			kept = append(kept, item.Raw)
			return true
		}
		raw, empty := stripMessage(item)
		changed = changed || empty || raw != item.Raw
		if !empty {
			kept = append(kept, raw)
		}
		return true
	})
	if !changed {
		return body
	}
	updated, err := sjson.SetRawBytes(body, path, []byte("["+strings.Join(kept, ",")+"]"))
	if err != nil {
		return body
	}
	return updated
}

func replaceText(frame, data []byte, path, text string) []byte {
	if gjson.GetBytes(data, path).String() == text {
		return frame
	}
	updated, err := sjson.SetBytes(data, path, text)
	if err != nil {
		return frame
	}
	return withData(frame, updated)
}

// deltaFrame builds the delta that a done event with the same indexes would have been preceded by.
func deltaFrame(done []byte, text string) []byte {
	data := []byte(`{"type":"response.output_text.delta"}`)
	for _, field := range []string{"item_id", "output_index", "content_index"} {
		if value := gjson.GetBytes(done, field); value.Exists() {
			data, _ = sjson.SetRawBytes(data, field, []byte(value.Raw))
		}
	}
	data, _ = sjson.SetBytes(data, "delta", text)
	return []byte("event: response.output_text.delta\ndata: " + string(data) + "\n\n")
}

// withData returns the frame with its payload replaced, keeping its other lines.
func withData(frame, data []byte) []byte {
	if bytes.Equal(frameData(frame), data) {
		return frame
	}
	var out bytes.Buffer
	for _, line := range bytes.SplitAfter(frame, []byte("\n")) {
		if len(line) == 0 || bytes.HasPrefix(line, []byte("data:")) || len(bytes.TrimSpace(line)) == 0 {
			continue
		}
		out.Write(line)
	}
	out.WriteString("data: ")
	out.Write(data)
	out.WriteString("\n\n")
	return out.Bytes()
}
