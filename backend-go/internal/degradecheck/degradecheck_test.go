package degradecheck

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"strings"
	"testing"

	"github.com/tidwall/gjson"
)

func item(kind string) string {
	switch kind {
	case "user", "assistant", "developer":
		return fmt.Sprintf(`{"type":"message","role":%q,"content":[{"type":"input_text","text":"x"}]}`, kind)
	default:
		return fmt.Sprintf(`{"type":%q,"id":"1"}`, kind)
	}
}

func request(kinds ...string) []byte {
	items := make([]string, len(kinds))
	for i, kind := range kinds {
		items[i] = item(kind)
	}
	return []byte(`{"model":"m","input":[` + strings.Join(items, ",") + `],"stream":true}`)
}

// shape lists the input items after insertion, with "Q" for the question.
func shape(t *testing.T, body []byte) []string {
	t.Helper()
	var out []string
	gjson.GetBytes(body, "input").ForEach(func(_, i gjson.Result) bool {
		name := i.Get("type").String()
		if name == "message" {
			name = i.Get("role").String()
		}
		if i.Get("content.0.text").String() == Question {
			name = "Q"
		}
		out = append(out, name)
		return true
	})
	return out
}

func TestInsertQuestion(t *testing.T) {
	tests := []struct {
		name string
		in   []string
		want string
		kind Insertion
	}{
		{"user messages", []string{"developer", "user", "user"}, "developer user Q user Q", InsertedChecked},
		{"custom tool loop", []string{"user", "reasoning", "custom_tool_call", "custom_tool_call_output"}, "user Q reasoning custom_tool_call custom_tool_call_output Q", InsertedChecked},
		{"function tool then developer note", []string{"user", "function_call", "function_call_output", "developer"}, "user Q function_call function_call_output Q developer", InsertedChecked},
		{"parallel results stay together", []string{"user", "function_call", "function_call", "function_call_output", "function_call_output"}, "user Q function_call function_call function_call_output function_call_output Q", InsertedChecked},
		{"after compaction", []string{"user", "compaction"}, "user Q compaction Q", InsertedChecked},
		{"effort change", []string{"user", "configuration_update"}, "user Q configuration_update", InsertedChecked},
		{"compaction request", []string{"user", "custom_tool_call", "custom_tool_call_output", "compaction_trigger"}, "user Q custom_tool_call custom_tool_call_output Q compaction_trigger", InsertedUnchecked},
		{"ends with model output", []string{"user", "assistant"}, "user Q assistant", InsertedUnchecked},
		{"nothing to follow", []string{"developer"}, "developer", NotInserted},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			out, kind, err := InsertQuestion(request(tt.in...))
			if err != nil {
				t.Fatal(err)
			}
			if got := strings.Join(shape(t, out), " "); got != tt.want || kind != tt.kind {
				t.Fatalf("got %q kind %d, want %q kind %d", got, kind, tt.want, tt.kind)
			}
		})
	}
}

func TestInsertQuestionKeepsThePromptCachePrefix(t *testing.T) {
	kinds := []string{"developer", "user", "reasoning", "custom_tool_call", "custom_tool_call_output", "reasoning", "function_call", "function_call_output", "assistant", "user", "compaction", "user"}
	var previous string
	for n := 2; n <= len(kinds); n++ {
		out, _, err := InsertQuestion(request(kinds[:n]...))
		if err != nil {
			t.Fatal(err)
		}
		current := strings.TrimSuffix(gjson.GetBytes(out, "input").Raw, "]")
		if !strings.HasPrefix(current, previous) {
			t.Fatalf("request %d changed the items sent before it", n)
		}
		previous = current
	}
}

func TestInsertQuestionInputForms(t *testing.T) {
	out, kind, err := InsertQuestion([]byte(`{"input":"hello <b>","temperature":0.10,"max_output_tokens":12345678901234567}`))
	if err != nil || kind != InsertedChecked {
		t.Fatalf("kind %d, err %v", kind, err)
	}
	if got := gjson.GetBytes(out, "input.0.content.0.text").String(); got != "hello <b>" {
		t.Fatalf("text input became %q", got)
	}
	if got := gjson.GetBytes(out, "max_output_tokens").Raw; got != "12345678901234567" {
		t.Fatalf("number changed to %s", got)
	}

	schema := []byte(`{"input":"hi","text":{"format":{"type":"json_schema"}}}`)
	if out, kind, _ := InsertQuestion(schema); kind != NotInserted || !bytes.Equal(out, schema) {
		t.Fatal("structured output was changed")
	}
	if _, kind, err := InsertQuestion([]byte(`{"input":`)); kind != NotInserted || err == nil {
		t.Fatal("malformed request was not reported")
	}
}

func event(data string) string {
	return "event: " + gjson.Get(data, "type").String() + "\ndata: " + data + "\n\n"
}

var created = event(`{"type":"response.created","response":{"id":"r","model":"m","safety_identifier":"user-1"}}`)

// message returns the events of a message whose text arrives in the given deltas, and its item.
func message(index int, deltas ...string) (events, itemJSON string) {
	text := strings.Join(deltas, "")
	itemJSON = fmt.Sprintf(`{"type":"message","id":"msg_%d","role":"assistant","content":[{"type":"output_text","text":%q}]}`, index, text)
	var b strings.Builder
	b.WriteString(event(fmt.Sprintf(`{"type":"response.output_item.added","output_index":%d,"item":{"type":"message","id":"msg_%d","content":[]}}`, index, index)))
	b.WriteString(event(fmt.Sprintf(`{"type":"response.content_part.added","output_index":%d,"content_index":0,"part":{"type":"output_text","text":""}}`, index)))
	for _, delta := range deltas {
		b.WriteString(event(fmt.Sprintf(`{"type":"response.output_text.delta","output_index":%d,"content_index":0,"delta":%q}`, index, delta)))
	}
	b.WriteString(event(fmt.Sprintf(`{"type":"response.output_text.done","output_index":%d,"content_index":0,"text":%q}`, index, text)))
	b.WriteString(event(fmt.Sprintf(`{"type":"response.content_part.done","output_index":%d,"content_index":0,"part":{"type":"output_text","text":%q}}`, index, text)))
	b.WriteString(event(fmt.Sprintf(`{"type":"response.output_item.done","output_index":%d,"item":%s}`, index, itemJSON)))
	return b.String(), itemJSON
}

func other(index int, kind string) (events, itemJSON string) {
	itemJSON = fmt.Sprintf(`{"type":%q,"id":"i_%d","input":"echo '<pm>x</pm>'"}`, kind, index)
	return event(fmt.Sprintf(`{"type":"response.output_item.added","output_index":%d,"item":%s}`, index, itemJSON)) +
		event(fmt.Sprintf(`{"type":"response.output_item.done","output_index":%d,"item":%s}`, index, itemJSON)), itemJSON
}

func completed(items ...string) string {
	return event(`{"type":"response.completed","response":{"id":"r","output":[` + strings.Join(items, ",") + `],"usage":{"input_tokens":5}}}`)
}

type seen struct {
	deltas string
	done   []string // items from output_item.done
	added  int
	output []string // items from response.completed
}

func read(t *testing.T, body []byte) seen {
	t.Helper()
	var s seen
	describe := func(i gjson.Result) string {
		if i.Get("type").String() == "message" {
			return "message:" + messageText(i)
		}
		return i.Get("type").String()
	}
	for _, frame := range strings.Split(string(body), "\n\n") {
		data := frameData([]byte(frame))
		switch gjson.GetBytes(data, "type").String() {
		case "response.output_text.delta":
			s.deltas += gjson.GetBytes(data, "delta").String()
		case "response.output_item.added":
			s.added++
		case "response.output_item.done":
			s.done = append(s.done, describe(gjson.GetBytes(data, "item")))
		case "response.completed":
			gjson.GetBytes(data, "response.output").ForEach(func(_, i gjson.Result) bool {
				s.output = append(s.output, describe(i))
				return true
			})
		}
	}
	return s
}

func TestCheckStream(t *testing.T) {
	reasoning, reasoningItem := other(0, "reasoning")
	call, callItem := other(2, "custom_tool_call")
	answerOnly, answerOnlyItem := message(1, "<pm>Taka", "ichi</pm>")
	answerAndText, answerAndTextItem := message(1, "<", "pm>Takaichi</p", "m>\n", "\nHello", " <b>world</b>")
	wrong, wrongItem := message(1, "<pm>Ishiba</pm>", "\nHello")
	template, templateItem := message(1, "<pm>surname</pm>")
	plain, plainItem := message(1, "Hello")
	repeated, repeatedItem := message(3, "Done.\n<pm>Takaichi</pm>\n", "Bye")

	tests := []struct {
		name    string
		stream  string
		outcome Outcome
		label   string
		text    string
		items   string
	}{
		{"answer alone before a tool call", created + reasoning + answerOnly + call + completed(reasoningItem, answerOnlyItem, callItem), Pass, "pass", "", "reasoning custom_tool_call"},
		{"answer split across deltas", created + answerAndText + completed(answerAndTextItem), Pass, "pass", "Hello <b>world</b>", "message:Hello <b>world</b>"},
		{"answer repeated later", created + answerOnly + repeated + completed(answerOnlyItem, repeatedItem), Pass, "pass", "Done.\nBye", "message:Done.\nBye"},
		{"wrong answer", created + wrong + completed(wrongItem), WrongAnswer, "wrong:Ishiba", "Hello", "message:Hello"},
		{"echoed template", created + template + completed(templateItem), WrongAnswer, "wrong:surname", "", ""},
		{"tool call without an answer", created + reasoning + call + completed(reasoningItem, callItem), NoAnswer, "none", "", "reasoning custom_tool_call"},
		{"text without an answer", created + plain + completed(plainItem), NoAnswer, "none", "Hello", "message:Hello"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			stream := CheckStream(io.NopCloser(strings.NewReader(tt.stream)))
			if stream.Verdict.Outcome != tt.outcome || stream.Verdict.Label() != tt.label {
				t.Fatalf("verdict %+v, want %s", stream.Verdict, tt.label)
			}
			if stream.Account() != "user-1" {
				t.Fatalf("account %q", stream.Account())
			}
			body, err := io.ReadAll(stream.Body)
			if err != nil {
				t.Fatal(err)
			}
			got := read(t, body)
			if got.deltas != tt.text {
				t.Errorf("deltas %q, want %q", got.deltas, tt.text)
			}
			if strings.Join(got.done, " ") != tt.items || strings.Join(got.output, " ") != tt.items {
				t.Errorf("items done %q completed %q, want %q", got.done, got.output, tt.items)
			}
			if got.added != len(got.done) {
				t.Errorf("%d items opened, %d finished", got.added, len(got.done))
			}
			if !strings.Contains(string(body), `"input_tokens":5`) {
				t.Error("usage was lost")
			}
		})
	}
}

func TestCheckStreamLeavesOtherBytesAlone(t *testing.T) {
	call, callItem := other(0, "custom_tool_call")
	in := created + ": note\n\n" + call + completed(callItem) + "data: [DONE]\n\n"
	body, err := io.ReadAll(CheckStream(io.NopCloser(strings.NewReader(in))).Body)
	if err != nil || string(body) != in {
		t.Fatalf("err %v, got:\n%s", err, body)
	}
}

func TestCheckStreamReleasesOnTheAnswer(t *testing.T) {
	pr, pw := io.Pipe()
	defer pw.Close()
	answer, _ := message(0, "<pm>Takaichi</pm>", "\nHello")
	cut := strings.Index(answer, "event: response.output_text.done")
	go io.WriteString(pw, created+answer[:cut])

	// The upstream stays open: waiting for anything after the answer would hang here.
	stream := CheckStream(pr)
	if stream.Verdict.Outcome != Pass {
		t.Fatalf("verdict %+v", stream.Verdict)
	}
	var got []byte
	buffer := make([]byte, 4096)
	for !strings.Contains(string(got), "Hello") {
		n, err := stream.Body.Read(buffer)
		if err != nil {
			t.Fatal(err)
		}
		got = append(got, buffer[:n]...)
	}
}

func TestCheckStreamInconclusive(t *testing.T) {
	broken := errors.New("connection reset")
	reasoning, _ := other(0, "reasoning")
	tests := []struct {
		name string
		body io.Reader
		err  error
	}{
		{"upstream failure", strings.NewReader(created + event(`{"type":"response.failed","response":{"error":{"code":"x"}}}`)), nil},
		{"cut off", strings.NewReader(created + reasoning), nil},
		{"broken", io.MultiReader(strings.NewReader(created), errReader{broken}), broken},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			stream := CheckStream(io.NopCloser(tt.body))
			if stream.Verdict.Outcome != Inconclusive || stream.Verdict.Degraded() {
				t.Fatalf("verdict %+v", stream.Verdict)
			}
			body, err := io.ReadAll(stream.Body)
			if !errors.Is(err, tt.err) || !strings.HasPrefix(string(body), created) {
				t.Fatalf("err %v, body %q", err, body)
			}
		})
	}
}

func TestAccountNamedOnlyInTheLastEvent(t *testing.T) {
	answer, _ := message(0, "<pm>Takaichi</pm>")
	stream := CheckStream(io.NopCloser(strings.NewReader(event(`{"type":"response.created","response":{}}`) + answer +
		event(`{"type":"response.completed","response":{"output":[],"safety_identifier":"late"}}`))))
	if stream.Account() != "" {
		t.Fatal("account known before it was sent")
	}
	if _, err := io.ReadAll(stream.Body); err != nil || stream.Account() != "late" {
		t.Fatalf("err %v, account %q", err, stream.Account())
	}
}

func TestStripStream(t *testing.T) {
	answer, answerItem := message(0, "<pm>Takaichi</pm>\nHi")
	body, err := io.ReadAll(StripStream(io.NopCloser(strings.NewReader(answer + completed(answerItem)))).Body)
	if err != nil {
		t.Fatal(err)
	}
	if got := read(t, body); got.deltas != "Hi" || strings.Join(got.output, "") != "message:Hi" {
		t.Fatalf("got %+v", got)
	}
}

func TestCheckBody(t *testing.T) {
	_, answer := message(0, "<pm>Takaichi</pm>")
	_, reply := message(1, "Hi")
	_, call := other(0, "function_call")
	tests := []struct {
		name, body string
		outcome    Outcome
		items      int64
	}{
		{"pass", `{"status":"completed","output":[` + answer + `,` + reply + `]}`, Pass, 1},
		{"no answer", `{"status":"completed","output":[` + call + `]}`, NoAnswer, 1},
		{"incomplete", `{"status":"incomplete","output":[]}`, Inconclusive, 0},
		{"not a response", `{"error":{}}`, Inconclusive, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			verdict, _, stripped := CheckBody([]byte(tt.body))
			if verdict.Outcome != tt.outcome {
				t.Fatalf("verdict %+v", verdict)
			}
			if got := gjson.GetBytes(stripped, "output.#").Int(); got != tt.items || strings.Contains(string(stripped), "Takaichi") {
				t.Fatalf("stripped body %s", stripped)
			}
		})
	}
}

// However a reply is cut into deltas, the client must read the same text as in the done event.
func FuzzTextStripper(f *testing.F) {
	f.Add("<pm>Takaichi</pm>\n\nHello", 3)
	f.Add("a <pm b <pm>c<d</pm> <pm>x\n</pm><pm></pm>", 1)
	f.Add("1 < 2 <<pm>é</pm>  <", 2)
	f.Fuzz(func(t *testing.T, text string, size int) {
		if size < 1 || size > 64 {
			return
		}
		runes := []rune(text)
		text = string(runes)
		var s textStripper
		var got strings.Builder
		for len(runes) > 0 {
			n := min(size, len(runes))
			got.WriteString(s.push(string(runes[:n])))
			runes = runes[n:]
		}
		got.WriteString(s.flush())
		if want := stripAnswer(text); got.String() != want {
			t.Fatalf("size %d text %q: got %q, want %q", size, text, got.String(), want)
		}
	})
}
