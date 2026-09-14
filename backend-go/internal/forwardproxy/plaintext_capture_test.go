package forwardproxy

import "testing"

// The terminal-event cut for /v1/responses only works on plaintext, so any path the
// detector activates for must also be the set of paths whose Accept-Encoding gets
// suppressed. If these two ever disagree, a compressed /v1/responses stream would stop
// completing at response.completed and fall back to waiting for upstream EOF — the stall
// fixed in v1.5.60.
func TestRequiresPlaintextCaptureMatchesTerminalDetector(t *testing.T) {
	paths := []string{
		"/v1/responses",
		"/v1/responses?stream=true",
		"/backend-api/codex/responses",
		"/v1/messages",
		"/v1/chat/completions",
		"/v1/embeddings",
		"/v1beta/models/gemini-2.5-pro:generateContent",
		"/health",
		"",
	}

	for _, path := range paths {
		t.Run(path, func(t *testing.T) {
			forcesPlaintext := requiresPlaintextCapture(path)
			hasDetector := newTerminalSSEDetector(path) != nil

			if forcesPlaintext != hasDetector {
				t.Errorf("requiresPlaintextCapture(%q) = %v but newTerminalSSEDetector != nil = %v; the early SSE cut needs plaintext, so these must agree",
					path, forcesPlaintext, hasDetector)
			}
		})
	}
}

func TestRequiresPlaintextCaptureScope(t *testing.T) {
	// Only the responses family trades fidelity for the early cut.
	for _, path := range []string{"/v1/responses", "/backend-api/codex/responses"} {
		if !requiresPlaintextCapture(path) {
			t.Errorf("requiresPlaintextCapture(%q) = false, want true", path)
		}
	}
	// Everything else must get the client's real Accept-Encoding.
	for _, path := range []string{
		"/v1/messages",
		"/v1/chat/completions",
		"/v1beta/models/gemini-2.5-pro:generateContent",
		"/health",
	} {
		if requiresPlaintextCapture(path) {
			t.Errorf("requiresPlaintextCapture(%q) = true, want false so Accept-Encoding is forwarded verbatim", path)
		}
	}
}
