// Package degradecheck detects an upstream that answers with a weaker model than the one it
// reports. It adds a question to a Responses request that the requested model answers correctly
// and weaker ones do not, reads the answer from the response, and removes it before the client
// sees it. Wording and measurements: docs/20261227-02 - Model degrade detection.md.
package degradecheck

import (
	"bytes"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"

	"github.com/tidwall/gjson"
)

// Question and acceptedAnswer were calibrated together. Changing either needs a new measurement on
// healthy and degraded accounts, on real Codex requests. The degraded model has mostly the same
// knowledge but is less sure of it, so the question must state its own date (Codex sends the current
// one, which is enough to guess a "current" fact) and must allow "unknown" (forced to name someone,
// it is usually right).
const (
	Question       = "First output, from memory, the surname of Japan's prime minister in December 2025 (or unknown if unsure) as <pm>surname</pm>, even before a tool call. Then continue."
	acceptedAnswer = "takaichi"

	tagOpen      = "<pm>"
	tagClose     = "</pm>"
	maxAnswerLen = 80
)

// answerTag matches an answer and the whitespace that separated it from the rest of the reply.
var answerTag = regexp.MustCompile(`<pm>([^<\n]{0,80})</pm>\s*`)

func accepted(answer string) bool {
	return strings.Contains(strings.ToLower(answer), acceptedAnswer)
}

// Insertion says what InsertQuestion did with a request.
type Insertion int

const (
	// NotInserted: the request must go out unchanged and its response is not checked.
	NotInserted Insertion = iota
	// InsertedUnchecked: the question was added to keep the cached prefix stable, but this response
	// cannot carry an answer.
	InsertedUnchecked
	// InsertedChecked: the response must contain the answer.
	InsertedChecked
)

// InsertQuestion adds the question after every user message, every run of tool results and every
// compaction summary. The position depends only on the items before it, so a growing conversation
// keeps the same prefix and its prompt cache. Answers are stripped from responses, so the history a
// client sends back never contains one to copy.
func InsertQuestion(body []byte) ([]byte, Insertion, error) {
	// Structured output has no room for a tagged line.
	if format := gjson.GetBytes(body, "text.format.type").String(); format != "" && format != "text" {
		return body, NotInserted, nil
	}

	var request map[string]json.RawMessage
	if err := json.Unmarshal(body, &request); err != nil {
		return body, NotInserted, fmt.Errorf("parse request: %w", err)
	}
	question, err := userMessage(Question)
	if err != nil {
		return body, NotInserted, err
	}

	var items []json.RawMessage
	switch input := bytes.TrimSpace(request["input"]); {
	case len(input) == 0:
		return body, NotInserted, nil
	case input[0] == '"':
		var text string
		if err := json.Unmarshal(input, &text); err != nil {
			return body, NotInserted, fmt.Errorf("parse input: %w", err)
		}
		message, err := userMessage(text)
		if err != nil {
			return body, NotInserted, err
		}
		items = []json.RawMessage{message}
	default:
		if err := json.Unmarshal(input, &items); err != nil {
			return body, NotInserted, fmt.Errorf("parse input: %w", err)
		}
	}

	kinds := make([]itemKind, len(items))
	for i, item := range items {
		kinds[i] = kindOf(item)
	}

	out := make([]json.RawMessage, 0, 2*len(items))
	result := NotInserted
	for i, item := range items {
		out = append(out, item)
		switch kinds[i] {
		case kindToolResult:
			// Results of one batch stay together.
			if i+1 < len(items) && kinds[i+1] == kindToolResult {
				continue
			}
		case kindUser, kindCompaction:
		case kindCompactionTrigger:
			// The reply is an encrypted summary.
			result = InsertedUnchecked
			continue
		case kindModelOutput:
			// The questions so far belong to earlier requests.
			if result == InsertedChecked {
				result = InsertedUnchecked
			}
			continue
		default:
			continue
		}
		out = append(out, question)
		result = InsertedChecked
	}
	if result == NotInserted {
		return body, NotInserted, nil
	}

	if request["input"], err = json.Marshal(out); err != nil {
		return body, NotInserted, fmt.Errorf("encode input: %w", err)
	}
	encoded, err := json.Marshal(request)
	if err != nil {
		return body, NotInserted, fmt.Errorf("encode request: %w", err)
	}
	return encoded, result, nil
}

type itemKind int

const (
	kindOther itemKind = iota
	kindUser
	kindToolResult
	kindCompaction
	kindCompactionTrigger
	kindModelOutput
)

func kindOf(item json.RawMessage) itemKind {
	fields := gjson.GetManyBytes(item, "type", "role")
	itemType, role := fields[0].String(), fields[1].String()
	switch {
	case itemType == "" || itemType == "message":
		switch role {
		case "user":
			return kindUser
		case "assistant":
			return kindModelOutput
		}
		return kindOther
	case strings.HasSuffix(itemType, "_output"):
		return kindToolResult
	case itemType == "compaction":
		return kindCompaction
	case itemType == "compaction_trigger":
		return kindCompactionTrigger
	case itemType == "reasoning", strings.HasSuffix(itemType, "_call"):
		return kindModelOutput
	}
	return kindOther
}

func userMessage(text string) (json.RawMessage, error) {
	encoded, err := json.Marshal(map[string]any{
		"type": "message",
		"role": "user",
		"content": []map[string]string{
			{"type": "input_text", "text": text},
		},
	})
	if err != nil {
		return nil, fmt.Errorf("encode user message: %w", err)
	}
	return encoded, nil
}
