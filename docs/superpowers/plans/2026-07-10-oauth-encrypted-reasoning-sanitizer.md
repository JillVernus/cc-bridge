# OAuth Encrypted Reasoning Sanitizer Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Prevent Codex OAuth from receiving nested provider-specific content whose required `encrypted_content` field was removed.

**Architecture:** Extend the existing shared OAuth sanitizer to filter both `input` and `content` arrays. Top-level `input` removes encrypted reasoning items; nested `content` removes any encrypted item because providers use different type names for that state. The WebSocket wrapper already calls this shared function, so no transport-specific production code is needed.

**Tech Stack:** Go 1.25, standard library JSON handling, existing Go test suite.

## Global Constraints

- Preserve ordinary message, image, and tool content.
- Do not add dependencies or new abstractions.
- Keep HTTP and WebSocket OAuth behavior in the shared sanitizer.

---

### Task 1: Filter nested encrypted reasoning content

**Files:**
- Modify: `backend-go/internal/handlers/responses.go:1628`
- Test: `backend-go/internal/handlers/responses_websocket_test.go:643`

**Interfaces:**
- Consumes: `sanitizeCodexOAuthEncryptedReasoningState(map[string]interface{})`
- Produces: Sanitized `input` and nested `content` arrays with encrypted reasoning items removed as complete objects.

- [x] **Step 1: Write the failing regression test**

Add a provider-specific encrypted item beside ordinary input text in `TestSanitizeCodexOAuthWebSocketClientPayload_StripsEncryptedReasoning`:

```go
{"type":"message","role":"user","content":[
    {"type":"input_text","text":"hello"},
    {"type":"thinking","encrypted_content":"nested-reasoning"}
]}
```

Assert the sanitized `content` length is one, the remaining item is `input_text`, and its incidental `encrypted_content` field is absent.

- [x] **Step 2: Run the test to verify RED**

Run:

```bash
cd backend-go && go test ./internal/handlers -run TestSanitizeCodexOAuthWebSocketClientPayload_StripsEncryptedReasoning -count=1
```

Expected: FAIL because the incomplete nested reasoning item remains in `content`.

- [x] **Step 3: Implement the minimal shared fix**

Replace the one-off `input` array block with the same filtering loop for both keys:

```go
for _, key := range []string{"input", "content"} {
    items, ok := v[key].([]interface{})
    if !ok {
        continue
    }
    filtered := make([]interface{}, 0, len(items))
    for _, item := range items {
        itemMap, ok := item.(map[string]interface{})
        if !ok {
            filtered = append(filtered, item)
            continue
        }
        if hasEncryptedContent(itemMap) && (key == "content" || strings.EqualFold(strings.TrimSpace(getItemType(itemMap)), "reasoning")) {
            continue
        }
        delete(itemMap, "encrypted_content")
        sanitizeCodexOAuthEncryptedReasoningValue(itemMap)
        filtered = append(filtered, itemMap)
    }
    v[key] = filtered
}
```

Skip `content` in `sanitizeCodexOAuthEncryptedReasoningValueForKey`, just as `input` is skipped, because it has already been sanitized.

- [x] **Step 4: Run focused tests to verify GREEN**

Run:

```bash
cd backend-go && go test ./internal/handlers -run 'TestSanitizeCodexOAuth(WebSocketClientPayload_StripsEncryptedReasoning|EncryptedReasoningState_StripsNestedEncryptedContent)|TestBuildCodexOAuthRequest_StripsEncryptedReasoningState' -count=1
```

Expected: PASS.

- [x] **Step 5: Run backend verification**

Run:

```bash
cd backend-go && go test ./...
```

Expected: PASS with no package failures.

- [x] **Step 6: Commit**

```bash
git add backend-go/internal/handlers/responses.go backend-go/internal/handlers/responses_websocket_test.go docs/superpowers/plans/2026-07-10-oauth-encrypted-reasoning-sanitizer.md
git commit -m "fix: drop incompatible nested OAuth reasoning"
```
