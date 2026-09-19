package handlers

import (
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/JillVernus/cc-bridge/internal/config"
	"github.com/JillVernus/cc-bridge/internal/scheduler"
)

func responseWithBody(body string) *http.Response {
	return &http.Response{Body: io.NopCloser(strings.NewReader(body))}
}

// A peek that changed what the client receives would be worse than no check at all, so
// every case asserts the body is byte-for-byte what it was.
func assertBodyIntact(t *testing.T, resp *http.Response, want string) {
	t.Helper()

	got, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("read restored body: %v", err)
	}
	if string(got) != want {
		t.Fatalf("restored body = %q, want %q", string(got), want)
	}
}

func TestExtractResponsesSSEModel(t *testing.T) {
	tests := []struct {
		name string
		line string
		want string
	}{
		{"response.created names the model", `data: {"type":"response.created","response":{"model":"gpt-5.1-codex"}}`, "gpt-5.1-codex"},
		{"data without a space still parses", `data:{"type":"response.created","response":{"model":"gpt-5.1"}}`, "gpt-5.1"},
		{"an event line carries nothing", "event: response.created", ""},
		{"the terminal marker carries nothing", "data: [DONE]", ""},
		{"a blank separator carries nothing", "", ""},
		{"a frame without a model yields nothing", `data: {"type":"response.output_text.delta","delta":"hi"}`, ""},
		{"malformed JSON yields nothing rather than an error", `data: {"type":`, ""},
		{"the model is trimmed", `data: {"response":{"model":"  gpt-5.1-codex  "}}`, "gpt-5.1-codex"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := extractResponsesSSEModel(tt.line); got != tt.want {
				t.Fatalf("extractResponsesSSEModel(%q) = %q, want %q", tt.line, got, tt.want)
			}
		})
	}
}

func TestPeekResponsesStreamModel(t *testing.T) {
	t.Run("finds the model in the first frame and restores the stream", func(t *testing.T) {
		body := "event: response.created\n" +
			`data: {"type":"response.created","response":{"model":"gpt-5.1-codex"}}` + "\n\n" +
			`data: {"type":"response.output_text.delta","delta":"hello"}` + "\n\n"
		resp := responseWithBody(body)

		if got := peekResponsesStreamModel(resp); got != "gpt-5.1-codex" {
			t.Fatalf("peekResponsesStreamModel() = %q, want gpt-5.1-codex", got)
		}
		assertBodyIntact(t, resp, body)
	})

	t.Run("reports nothing when no frame names a model", func(t *testing.T) {
		body := "event: ping\n\n" + `data: {"type":"response.output_text.delta","delta":"hi"}` + "\n\n"
		resp := responseWithBody(body)

		if got := peekResponsesStreamModel(resp); got != "" {
			t.Fatalf("peekResponsesStreamModel() = %q, want empty", got)
		}
		assertBodyIntact(t, resp, body)
	})

	t.Run("gives up at the line budget and still restores the stream", func(t *testing.T) {
		var builder strings.Builder
		for i := 0; i < responsesModelPeekLines+10; i++ {
			fmt.Fprintf(&builder, "data: {\"type\":\"response.output_text.delta\",\"delta\":\"%d\"}\n", i)
		}
		// Past the budget, so it must not be found.
		builder.WriteString(`data: {"type":"response.created","response":{"model":"gpt-5.1-codex"}}` + "\n")
		body := builder.String()
		resp := responseWithBody(body)

		if got := peekResponsesStreamModel(resp); got != "" {
			t.Fatalf("peekResponsesStreamModel() = %q, want empty past the peek budget", got)
		}
		assertBodyIntact(t, resp, body)
	})

	t.Run("a body with no newline is bounded rather than read whole", func(t *testing.T) {
		// Without a byte bound, looking for a newline here would pull the whole body into
		// memory. The line budget alone does not help: this is one line.
		body := "data: " + strings.Repeat("x", responsesModelPeekBytes*3)
		resp := responseWithBody(body)

		if got := peekResponsesStreamModel(resp); got != "" {
			t.Fatalf("peekResponsesStreamModel() = %q, want empty", got)
		}
		assertBodyIntact(t, resp, body)
	})

	t.Run("an empty stream is not a mismatch", func(t *testing.T) {
		resp := responseWithBody("")

		if got := peekResponsesStreamModel(resp); got != "" {
			t.Fatalf("peekResponsesStreamModel() = %q, want empty", got)
		}
		assertBodyIntact(t, resp, "")
	})

	t.Run("a nil body is not a mismatch", func(t *testing.T) {
		if got := peekResponsesStreamModel(&http.Response{}); got != "" {
			t.Fatalf("peekResponsesStreamModel() = %q, want empty", got)
		}
		if got := peekResponsesStreamModel(nil); got != "" {
			t.Fatalf("peekResponsesStreamModel(nil) = %q, want empty", got)
		}
	})
}

func TestResponsesModelAccepted(t *testing.T) {
	// A rule that rewrites the outgoing model is the case that makes the anchor matter: the
	// client asked for gpt-5.1 but the channel was asked for gpt-5.1-codex, so comparing
	// against the client's model would reject every single request.
	rule := func(accepted ...string) *config.CompositeMapping {
		return &config.CompositeMapping{
			MatchType:              config.CompositeMatchTypeExact,
			Pattern:                "gpt-5.1",
			TargetModel:            "gpt-5.1-codex",
			AcceptedResponseModels: accepted,
		}
	}
	streamBody := func(model string) string {
		return fmt.Sprintf("data: {\"type\":\"response.created\",\"response\":{\"model\":%q}}\n\n", model)
	}

	t.Run("the model the rule sent is accepted", func(t *testing.T) {
		check := &responsesModelCheck{Mapping: rule("gpt-5.1-codex"), SentModel: "gpt-5.1-codex"}
		resp := responseWithBody(streamBody("gpt-5.1-codex-2026-01-01"))

		if served, ok := responsesModelAccepted(check, resp, true); !ok {
			t.Fatalf("responsesModelAccepted() rejected %q, want accepted", served)
		}
	})

	t.Run("a substitution is rejected and recorded once", func(t *testing.T) {
		recorded := []string{}
		check := &responsesModelCheck{
			Mapping:    rule("gpt-5.1-codex"),
			SentModel:  "gpt-5.1-codex",
			onMismatch: func(served string) { recorded = append(recorded, served) },
		}
		resp := responseWithBody(streamBody("gpt-4o-mini"))

		served, ok := responsesModelAccepted(check, resp, true)
		if ok {
			t.Fatal("responsesModelAccepted() accepted a substituted model")
		}
		if served != "gpt-4o-mini" {
			t.Fatalf("served = %q, want gpt-4o-mini", served)
		}
		if len(recorded) != 1 || recorded[0] != "gpt-4o-mini" {
			t.Fatalf("recorded = %v, want exactly one gpt-4o-mini", recorded)
		}
	})

	t.Run("an accepted response records nothing", func(t *testing.T) {
		recorded := 0
		check := &responsesModelCheck{
			Mapping:    rule("gpt-5.1-codex"),
			SentModel:  "gpt-5.1-codex",
			onMismatch: func(string) { recorded++ },
		}
		resp := responseWithBody(streamBody("gpt-5.1-codex"))

		if _, ok := responsesModelAccepted(check, resp, true); !ok {
			t.Fatal("responsesModelAccepted() rejected the exact model")
		}
		if recorded != 0 {
			t.Fatalf("recorded = %d, want 0", recorded)
		}
	})

	t.Run("a rule with no accepted list leaves the body untouched", func(t *testing.T) {
		check := &responsesModelCheck{Mapping: rule(), SentModel: "gpt-5.1-codex"}
		body := streamBody("gpt-4o-mini")
		resp := responseWithBody(body)

		if _, ok := responsesModelAccepted(check, resp, true); !ok {
			t.Fatal("an empty accepted list must leave the check off")
		}
		// Not even peeked, so the body must be whole.
		assertBodyIntact(t, resp, body)
	})

	// The check runs before the response handler streams, so it must return on the frame that
	// names the model. Reading further would hold every frame until the upstream finished,
	// turning a streamed answer into a batched one — invisible against a test server that
	// sends everything at once, so this asserts it against one that does not.
	t.Run("streaming returns on the naming frame without draining the stream", func(t *testing.T) {
		reader, writer := io.Pipe()
		go func() {
			_, _ = io.WriteString(writer, `data: {"type":"response.created","response":{"model":"gpt-4o-mini"}}`+"\n")
			// Never closed and never written to again: a peek that waited for more would
			// block here and the test would time out rather than fail.
			select {}
		}()

		check := &responsesModelCheck{Mapping: rule("gpt-5.1-codex"), SentModel: "gpt-5.1-codex"}
		resp := &http.Response{Body: io.NopCloser(reader)}

		served, ok := responsesModelAccepted(check, resp, true)
		if ok {
			t.Fatal("responsesModelAccepted() accepted a substituted model")
		}
		if served != "gpt-4o-mini" {
			t.Fatalf("served = %q, want gpt-4o-mini", served)
		}
	})

	t.Run("a nil check is off", func(t *testing.T) {
		if _, ok := responsesModelAccepted(nil, responseWithBody(streamBody("gpt-4o-mini")), true); !ok {
			t.Fatal("a nil check must accept everything")
		}
	})

	t.Run("non-streaming reads the body and restores it", func(t *testing.T) {
		check := &responsesModelCheck{Mapping: rule("gpt-5.1-codex"), SentModel: "gpt-5.1-codex"}
		body := `{"model":"gpt-4o-mini","usage":{"input_tokens":1}}`
		resp := responseWithBody(body)

		served, ok := responsesModelAccepted(check, resp, false)
		if ok {
			t.Fatal("responsesModelAccepted() accepted a substituted model")
		}
		if served != "gpt-4o-mini" {
			t.Fatalf("served = %q, want gpt-4o-mini", served)
		}
		assertBodyIntact(t, resp, body)
	})
}

func TestResponsesModelCheckFor(t *testing.T) {
	t.Run("a direct route carries no check", func(t *testing.T) {
		selection := &scheduler.SelectionResult{Upstream: &config.UpstreamConfig{ID: "resp-a"}}

		if got := responsesModelCheckFor(selection, nil); got != nil {
			t.Fatalf("responsesModelCheckFor() = %+v, want nil for a direct route", got)
		}
		if got := responsesModelCheckFor(nil, nil); got != nil {
			t.Fatalf("responsesModelCheckFor(nil) = %+v, want nil", got)
		}
	})

	t.Run("a composite route anchors on the resolved model", func(t *testing.T) {
		mapping := &config.CompositeMapping{AcceptedResponseModels: []string{"gpt-5.1-codex"}}
		selection := &scheduler.SelectionResult{
			Upstream:          &config.UpstreamConfig{ID: "resp-a"},
			CompositeUpstream: &config.UpstreamConfig{ID: "composite-1"},
			CompositeMapping:  mapping,
			ResolvedModel:     "gpt-5.1-codex",
		}

		check := responsesModelCheckFor(selection, nil)
		if check == nil {
			t.Fatal("responsesModelCheckFor() = nil, want a check for a composite route")
		}
		if check.SentModel != "gpt-5.1-codex" {
			t.Fatalf("SentModel = %q, want the resolved model", check.SentModel)
		}
		if !check.enabled() {
			t.Fatal("check with an accepted list must be enabled")
		}
	})
}

func TestPeekResponsesBodyModel(t *testing.T) {
	t.Run("finds the model and restores the body", func(t *testing.T) {
		body := `{"model":"gpt-5.1-codex","usage":{"input_tokens":10,"output_tokens":2}}`
		resp := responseWithBody(body)

		if got := peekResponsesBodyModel(resp); got != "gpt-5.1-codex" {
			t.Fatalf("peekResponsesBodyModel() = %q, want gpt-5.1-codex", got)
		}
		assertBodyIntact(t, resp, body)
	})

	t.Run("a body naming no model is not a mismatch", func(t *testing.T) {
		body := `{"usage":{"input_tokens":10}}`
		resp := responseWithBody(body)

		if got := peekResponsesBodyModel(resp); got != "" {
			t.Fatalf("peekResponsesBodyModel() = %q, want empty", got)
		}
		assertBodyIntact(t, resp, body)
	})

	t.Run("an unparseable body is not a mismatch", func(t *testing.T) {
		body := "not json at all"
		resp := responseWithBody(body)

		if got := peekResponsesBodyModel(resp); got != "" {
			t.Fatalf("peekResponsesBodyModel() = %q, want empty", got)
		}
		assertBodyIntact(t, resp, body)
	})
}
