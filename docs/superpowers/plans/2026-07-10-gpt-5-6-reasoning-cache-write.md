# GPT-5.6 Reasoning and Cache-Write Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Support literal `max` and `ultra` reasoning efforts and account for GPT-5.6 cache writes as cache creation across every CC-Bridge transport, with readable text badges in request logs.

**Architecture:** Add the two effort values to existing validation and conversion boundaries. Centralize OpenAI input/cache normalization in `internal/utils`, then feed response-model-first/request-model-fallback context into each independent usage parser so all transports use the same arithmetic.

**Tech Stack:** Go 1.25, Gin, `encoding/json`, gjson/sjson, Vue 3, TypeScript, Vuetify 3, Bun/Vite.

## Global Constraints

- Preserve `ultra` literally; never translate it to `max`.
- Map `cache_write_tokens` only when the effective model starts with `gpt-5.6` after trim and lowercase normalization.
- A present response model is authoritative; request model is only the fallback when response model is empty.
- Calculate ordinary input as `max(0, input_tokens - cached_tokens - cache_write_tokens)`.
- Ignore missing, zero, malformed, and negative cache-write values.
- Reuse `CacheCreationInputTokens`; do not add a database migration.
- Do not change model aliases, default pricing rows, historical fixtures, or `VERSION`.
- Replace reasoning icons with lowercase text badges; unknown non-empty efforts get a neutral badge.

---

## File Structure

- `backend-go/internal/utils/openai_usage.go`: shared GPT-5.6 model gate and input/cache normalization.
- `backend-go/internal/utils/openai_usage_test.go`: precedence, gating, and clamping tests.
- Existing provider, handler, continue-thinking, stream, and forward-proxy files keep their business flows and call the shared utility at accounting boundaries.
- `frontend/src/components/RequestLogTable.vue`: text badge rendering and styles.
- `frontend/src/components/AddChannelModal.vue`: `max` and `ultra` suffix choices.

### Task 1: Extend The Reasoning-Effort Contract

**Files:**
- Modify: `backend-go/internal/utils/model_suffix.go`
- Create: `backend-go/internal/utils/model_suffix_test.go`
- Modify: `backend-go/internal/providers/responses_upstream.go`
- Modify: `backend-go/internal/providers/responses_upstream_test.go`
- Modify: `backend-go/internal/converters/responses_to_chat.go`
- Create: `backend-go/internal/converters/responses_to_chat_test.go`
- Modify: `backend-go/internal/converters/chat_to_claude.go`
- Modify: `backend-go/internal/converters/chat_to_claude_test.go`
- Modify: `backend-go/internal/types/types.go`
- Modify: `backend-go/internal/types/chat_types.go`
- Modify: `backend-go/internal/requestlog/types.go`

**Interfaces:**
- Consumes: existing `model(effort)` suffix format and `ClaudeThinking.Effort`.
- Produces: validation and conversion paths that preserve `max` and `ultra` exactly.

- [ ] **Step 1: Write failing allowlist and conversion tests**

Add these cases beside existing suffix/converter tests:

```go
func TestIsSupportedThinkingSuffix_NewGPT56Efforts(t *testing.T) {
	for _, effort := range []string{"max", "ultra", " MAX ", " Ultra "} {
		if !IsSupportedThinkingSuffix(effort) {
			t.Fatalf("expected %q to be supported", effort)
		}
	}
}

func TestConvertResponsesToOpenAIChatRequest_PreservesGPT56Efforts(t *testing.T) {
	for _, effort := range []string{"max", "ultra"} {
		in := []byte(`{"model":"gpt-5.6","input":"hi","reasoning":{"effort":"` + effort + `"}}`)
		out := ConvertResponsesToOpenAIChatRequest("gpt-5.6", in, false)
		if got := gjson.GetBytes(out, "reasoning_effort").String(); got != effort {
			t.Fatalf("reasoning_effort = %q, want %q", got, effort)
		}
	}
}
```

Extend `TestConvertReasoningEffortToThinking` with:

```go
{
	name:     "max",
	effort:   "max",
	expected: &types.ClaudeThinking{Type: "enabled", BudgetTokens: 20000, Effort: "max"},
},
{
	name:     "ultra",
	effort:   "ultra",
	expected: &types.ClaudeThinking{Type: "enabled", BudgetTokens: 20000, Effort: "ultra"},
},
```

Add this provider loop beside the current suffix test:

```go
for _, effort := range []string{"max", "ultra"} {
	t.Run(effort, func(t *testing.T) {
		upstream := &config.UpstreamConfig{ModelMapping: map[string]string{"claude-test": "gpt-5.6(" + effort + ")"}}
		out := (&ResponsesUpstreamProvider{}).convertToResponsesRequest(&types.ClaudeRequest{Model: "claude-test"}, upstream, nil)
		if out["model"] != "gpt-5.6" || out["reasoning"].(map[string]interface{})["effort"] != effort {
			t.Fatalf("converted request = %#v", out)
		}
	})
}
```

- [ ] **Step 2: Run focused tests and verify RED**

```bash
cd backend-go && go test ./internal/utils ./internal/converters ./internal/providers -run 'Reasoning|ThinkingSuffix|ModelSuffix|PreservesGPT56Efforts' -count=1
```

Expected: FAIL because the new values are rejected, converted to `auto`, or omitted.

- [ ] **Step 3: Implement literal effort preservation**

Extend the backend allowlists:

```go
case "", "low", "medium", "high", "xhigh", "max", "ultra":
```

```go
case "none", "minimal", "low", "medium", "high", "xhigh", "max", "ultra":
	return strings.ToLower(strings.TrimSpace(effort)), true
```

Extend Responses-to-Chat conversion and higher-effort Chat conversion:

```go
case "xhigh", "max", "ultra":
	out, _ = sjson.Set(out, "reasoning_effort", effort)
```

```go
case "xhigh", "max", "ultra":
	return &types.ClaudeThinking{
		Type:         "enabled",
		BudgetTokens: 20000,
		Effort:       strings.ToLower(strings.TrimSpace(effort)),
	}
```

Update supported-effort comments without changing JSON field names.

- [ ] **Step 4: Run focused tests and verify GREEN**

Run the Step 2 command. Expected: PASS.

- [ ] **Step 5: Commit the reasoning contract**

```bash
git add backend-go/internal/utils/model_suffix.go backend-go/internal/utils/model_suffix_test.go backend-go/internal/providers/responses_upstream.go backend-go/internal/providers/responses_upstream_test.go backend-go/internal/converters/responses_to_chat.go backend-go/internal/converters/responses_to_chat_test.go backend-go/internal/converters/chat_to_claude.go backend-go/internal/converters/chat_to_claude_test.go backend-go/internal/types/types.go backend-go/internal/types/chat_types.go backend-go/internal/requestlog/types.go
git commit -m "feat: support max and ultra reasoning efforts"
```

### Task 2: Centralize GPT-5.6 Input And Cache Normalization

**Files:**
- Create: `backend-go/internal/utils/openai_usage.go`
- Create: `backend-go/internal/utils/openai_usage_test.go`
- Modify: `backend-go/internal/utils/stream_synthesizer.go`
- Modify: `backend-go/internal/utils/stream_synthesizer_test.go`

**Interfaces:**
- Produces: `NormalizeOpenAIInputTokens(inputTokens, cachedTokens, cacheWriteTokens int, responseModel, requestModel string) OpenAIInputTokenBreakdown`.
- Produces: `NewStreamSynthesizerForModel(serviceType, requestModel string) *StreamSynthesizer` while retaining the one-argument constructor.

- [ ] **Step 1: Write failing normalization tests**

Create this table:

```go
tests := []struct {
	name                        string
	input, cached, written      int
	responseModel, requestModel string
	wantInput, wantCreate, wantRead int
}{
	{"gpt-5.6 response", 100, 20, 30, "gpt-5.6-sol", "gpt-5.5", 50, 30, 20},
	{"request fallback", 100, 20, 30, "", " GPT-5.6-CODEX ", 50, 30, 20},
	{"response wins", 100, 20, 30, "gpt-5.5", "gpt-5.6", 80, 0, 20},
	{"older model", 100, 20, 30, "gpt-5.5", "", 80, 0, 20},
	{"negative details", 10, -4, -8, "gpt-5.6", "", 10, 0, 0},
	{"clamped", 10, 8, 9, "gpt-5.6", "", 0, 9, 8},
}
for _, tt := range tests {
	t.Run(tt.name, func(t *testing.T) {
		got := NormalizeOpenAIInputTokens(tt.input, tt.cached, tt.written, tt.responseModel, tt.requestModel)
		if got.InputTokens != tt.wantInput || got.CacheCreationInputTokens != tt.wantCreate || got.CacheReadInputTokens != tt.wantRead {
			t.Fatalf("got %+v", got)
		}
	})
}
```

Add `TestStreamSynthesizer_ResponsesCacheWriteGPT56` with:

```go
synth := NewStreamSynthesizerForModel("responses", "gpt-5.6")
synth.ProcessLine(`data: {"type":"response.completed","response":{"model":"gpt-5.6-sol","usage":{"input_tokens":120,"input_tokens_details":{"cached_tokens":20,"cache_write_tokens":30},"output_tokens":10,"total_tokens":130}}}`)
usage := synth.GetUsage()
if usage.InputTokens != 70 || usage.CacheCreationInputTokens != 30 || usage.CacheReadInputTokens != 20 {
	t.Fatalf("usage = %+v", usage)
}
```

Add `TestStreamSynthesizer_ResponsesCacheWriteIgnoredBeforeGPT56` by changing both models in the prior test to `gpt-5.5` and asserting:

```go
if usage.InputTokens != 100 || usage.CacheCreationInputTokens != 0 || usage.CacheReadInputTokens != 20 {
	t.Fatalf("usage = %+v", usage)
}
```

- [ ] **Step 2: Run utils tests and verify RED**

```bash
cd backend-go && go test ./internal/utils -run 'NormalizeOpenAI|StreamSynthesizer.*CacheWrite' -count=1
```

Expected: FAIL because the helper and cache-write parsing do not exist.

- [ ] **Step 3: Implement the shared helper**

```go
type OpenAIInputTokenBreakdown struct {
	InputTokens              int
	CacheCreationInputTokens int
	CacheReadInputTokens     int
}

func NormalizeOpenAIInputTokens(inputTokens, cachedTokens, cacheWriteTokens int, responseModel, requestModel string) OpenAIInputTokenBreakdown {
	inputTokens = max(inputTokens, 0)
	cachedTokens = max(cachedTokens, 0)
	cacheWriteTokens = max(cacheWriteTokens, 0)
	effectiveModel := strings.TrimSpace(responseModel)
	if effectiveModel == "" {
		effectiveModel = strings.TrimSpace(requestModel)
	}
	if !strings.HasPrefix(strings.ToLower(effectiveModel), "gpt-5.6") {
		cacheWriteTokens = 0
	}
	return OpenAIInputTokenBreakdown{
		InputTokens:              max(0, inputTokens-cachedTokens-cacheWriteTokens),
		CacheCreationInputTokens: cacheWriteTokens,
		CacheReadInputTokens:     cachedTokens,
	}
}
```

Add `requestModel string` to `StreamSynthesizer` and implement:

```go
func NewStreamSynthesizerForModel(serviceType, requestModel string) *StreamSynthesizer {
	s := NewStreamSynthesizer(serviceType)
	s.requestModel = strings.TrimSpace(requestModel)
	return s
}
```

Inside `extractResponsesUsage`, read `cache_write_tokens` from `input_tokens_details` and `prompt_tokens_details`, then replace the manual cache-read subtraction with:

```go
tokens := NormalizeOpenAIInputTokens(rawInputTokens, cacheReadTokens, cacheWriteTokens, s.model, s.requestModel)
if hasInput {
	s.inputTokens = tokens.InputTokens
}
s.cacheCreationInputTokens = tokens.CacheCreationInputTokens
s.cacheReadInputTokens = tokens.CacheReadInputTokens
```

- [ ] **Step 4: Run utils tests and verify GREEN**

```bash
cd backend-go && go test ./internal/utils -count=1
```

Expected: PASS.

- [ ] **Step 5: Commit the shared accounting primitive**

```bash
git add backend-go/internal/utils/openai_usage.go backend-go/internal/utils/openai_usage_test.go backend-go/internal/utils/stream_synthesizer.go backend-go/internal/utils/stream_synthesizer_test.go
git commit -m "feat: normalize gpt-5.6 cache-write usage"
```

### Task 3: Apply Cache Writes To Native Responses Transports

**Files:**
- Modify: `backend-go/internal/handlers/responses.go`
- Modify: `backend-go/internal/handlers/first_token_stream_paths_test.go`
- Modify: `backend-go/internal/handlers/responses_websocket.go`
- Modify: `backend-go/internal/handlers/responses_websocket_test.go`

**Interfaces:**
- Consumes: `utils.NormalizeOpenAIInputTokens` from Task 2.
- Produces: `CodexUsage.CacheWriteTokens int` parsed from HTTP/SSE response usage.

- [ ] **Step 1: Write failing HTTP, SSE, and WebSocket tests**

Use terminal payloads shaped as:

```json
{"type":"response.completed","response":{"model":"gpt-5.6-sol","usage":{"input_tokens":100,"input_tokens_details":{"cached_tokens":20,"cache_write_tokens":30},"output_tokens":10,"total_tokens":110}}}
```

Assert each completed request log with:

```go
if got.InputTokens != 50 || got.CacheCreationInputTokens != 30 || got.CacheReadInputTokens != 20 {
	t.Fatalf("usage = input:%d create:%d read:%d", got.InputTokens, got.CacheCreationInputTokens, got.CacheReadInputTokens)
}
```

Add extractor table rows:

```go
tests := []struct {
	name, requestModel, responseModel string
	wantInput, wantCreate, wantRead int
}{
	{"gpt56", "gpt-5.6", "gpt-5.6-sol", 50, 30, 20},
	{"older", "gpt-5.5", "gpt-5.5", 80, 0, 20},
	{"response precedence", "gpt-5.6", "gpt-5.5", 80, 0, 20},
}
```

Implement `TestExtractCodexUsage_CacheWriteModelGate` by formatting the Step 1 payload with each row's response model, calling `extractCodexUsageFromJSON` and `extractCodexUsageFromSSE`, then normalizing and comparing the three expected buckets.

In existing `TestResponsesWebSocketHandlerProxiesOpenAIOAuthWebSocket`, change both request and upstream response model to `gpt-5.6-sol`, add `"cache_write_tokens":3` beside `cached_tokens`, and replace its request-log assertion with:

```go
if logRecord.InputTokens != 5 || logRecord.CacheCreationInputTokens != 3 || logRecord.CacheReadInputTokens != 4 || logRecord.OutputTokens != 7 {
	t.Fatalf("request log usage = input:%d create:%d read:%d output:%d", logRecord.InputTokens, logRecord.CacheCreationInputTokens, logRecord.CacheReadInputTokens, logRecord.OutputTokens)
}
```

In the existing native SSE cache-read test in `first_token_stream_paths_test.go`, change the request/response model to `gpt-5.6-sol`, add `cache_write_tokens:2`, and change the expected input/create/read/output values to `5/2/3/2`.

- [ ] **Step 2: Run handler tests and verify RED**

```bash
cd backend-go && go test ./internal/handlers -run 'TestExtractCodexUsage_CacheWriteModelGate|TestResponsesWebSocketHandlerProxiesOpenAIOAuthWebSocket|TestHandleResponsesSuccess_CompletesAfterResponsesTerminalEventWithoutEOF' -count=1
```

Expected: FAIL with cache creation zero and ordinary input too high.

- [ ] **Step 3: Parse and price cache writes**

Extend `CodexUsage` and both anonymous token-detail structs:

```go
type CodexUsage struct {
	InputTokens      int
	OutputTokens     int
	CachedTokens     int
	CacheWriteTokens int
	TotalTokens      int
}
```

At HTTP/SSE/WebSocket accounting sites:

```go
tokens := utils.NormalizeOpenAIInputTokens(
	usage.InputTokens,
	usage.CachedTokens,
	usage.CacheWriteTokens,
	responseModel,
	requestModel,
)
record.InputTokens = tokens.InputTokens
record.CacheCreationInputTokens = tokens.CacheCreationInputTokens
record.CacheReadInputTokens = tokens.CacheReadInputTokens
```

Replace each pricing call's input arguments with:

```go
breakdown := pm.CalculateCostWithBreakdown(
	pricingModel,
	tokens.InputTokens,
	usage.OutputTokens,
	tokens.CacheCreationInputTokens,
	tokens.CacheReadInputTokens,
	multipliers,
)
```

Build handler stream synthesizers with `utils.NewStreamSynthesizerForModel(upstreamType, originalReq.Model)`.

- [ ] **Step 4: Run handler tests and verify GREEN**

Run the Step 2 command. Expected: PASS.

- [ ] **Step 5: Commit native Responses support**

```bash
git add backend-go/internal/handlers/responses.go backend-go/internal/handlers/first_token_stream_paths_test.go backend-go/internal/handlers/responses_websocket.go backend-go/internal/handlers/responses_websocket_test.go
git commit -m "feat: account for gpt-5.6 cache writes in responses"
```

### Task 4: Preserve Cache Writes Through Continue-Thinking

**Files:**
- Modify: `backend-go/internal/continuethinking/usage.go`
- Modify: `backend-go/internal/continuethinking/usage_test.go`
- Modify: `backend-go/internal/continuethinking/fold.go`
- Modify: `backend-go/internal/continuethinking/fold_helpers.go`
- Modify: `backend-go/internal/continuethinking/fold_test.go`
- Modify: `backend-go/internal/handlers/responses_continue_thinking.go`
- Modify: `backend-go/internal/handlers/continue_thinking_log_attribution_test.go`

**Interfaces:**
- Consumes: shared normalization from Task 2.
- Produces: `RoundUsage.CacheWriteTokens`, summed billed usage, first-round folded usage, and per-round cache-creation log/cost fields.

- [ ] **Step 1: Write failing round and fold tests**

Add named tests `TestExtractUsage_CacheWriteGPT56`, `TestFold_CacheWriteUsage`, and `TestContinueThinkingLog_CacheWriteUsage`. Add `"input_tokens_details":{"cached_tokens":20,"cache_write_tokens":30}` to their GPT-5.6 round fixtures and assert:

```go
if reports[0].CacheWriteTokens != 30 || reports[1].CacheWriteTokens != 40 {
	t.Fatalf("round cache writes = %d/%d", reports[0].CacheWriteTokens, reports[1].CacheWriteTokens)
}
if got := gjson.GetBytes(output, "response.usage.input_tokens_details.cache_write_tokens").Int(); got != 30 {
	t.Fatalf("folded cache write = %d, want 30", got)
}
if got := gjson.GetBytes(output, "response.metadata.proxy_billed_usage.input_tokens_details.cache_write_tokens").Int(); got != 70 {
	t.Fatalf("billed cache write = %d, want 70", got)
}
```

For per-round logs assert:

```go
if record.InputTokens != 50 || record.CacheCreationInputTokens != 30 || record.CacheReadInputTokens != 20 {
	t.Fatalf("record usage = input:%d create:%d read:%d", record.InputTokens, record.CacheCreationInputTokens, record.CacheReadInputTokens)
}
```

Change the same parsing fixture model to GPT-5.5 and assert `CacheWriteTokens == 0`.

- [ ] **Step 2: Run continue-thinking tests and verify RED**

```bash
cd backend-go && go test ./internal/continuethinking ./internal/handlers -run 'TestExtractUsage_CacheWriteGPT56|TestFold_CacheWriteUsage|TestContinueThinkingLog_CacheWriteUsage' -count=1
```

Expected: FAIL because round and folded usage omit cache writes.

- [ ] **Step 3: Implement per-round and folded accounting**

Add `CacheWriteTokens int` to both usage structs and sum it:

```go
type totalUsage struct {
	InputTokens, OutputTokens, CachedTokens, CacheWriteTokens, TotalTokens, ReasoningTokens int
}

func (t *totalUsage) add(u RoundUsage) {
	t.InputTokens += u.InputTokens
	t.OutputTokens += u.OutputTokens
	t.CachedTokens += u.CachedTokens
	t.CacheWriteTokens += u.CacheWriteTokens
	t.TotalTokens += u.TotalTokens
	t.ReasoningTokens += u.ReasoningTokens
}
```

Change `extractUsage(event, requestModel)` to read the write field, call `NormalizeOpenAIInputTokens`, and assign only its gated `CacheCreationInputTokens` to `RoundUsage.CacheWriteTokens`. At both fold call sites pass `asString(st.cfg.BaseBody["model"])`.

Build first-round downstream details as:

```go
details := map[string]any{"cached_tokens": cached}
if st.firstUsage != nil && st.firstUsage.CacheWriteTokens > 0 {
	details["cache_write_tokens"] = st.firstUsage.CacheWriteTokens
}
usage["input_tokens_details"] = details
```

Add billed details:

```go
"input_tokens_details": map[string]any{
	"cached_tokens":     st.totalUsage.CachedTokens,
	"cache_write_tokens": st.totalUsage.CacheWriteTokens,
},
```

In the handler:

```go
tokens := utils.NormalizeOpenAIInputTokens(u.InputTokens, u.CachedTokens, u.CacheWriteTokens, u.ResponseModel, modelOf(originalReq))
record.InputTokens = tokens.InputTokens
record.CacheCreationInputTokens = tokens.CacheCreationInputTokens
record.CacheReadInputTokens = tokens.CacheReadInputTokens
```

Copy `CacheCreationInputTokens` and `CacheCreationCost` into appended round rows and pass the three normalized buckets to pricing.

- [ ] **Step 4: Run continue-thinking tests and verify GREEN**

Run the Step 2 command. Expected: PASS.

- [ ] **Step 5: Commit continue-thinking support**

```bash
git add backend-go/internal/continuethinking/usage.go backend-go/internal/continuethinking/usage_test.go backend-go/internal/continuethinking/fold.go backend-go/internal/continuethinking/fold_helpers.go backend-go/internal/continuethinking/fold_test.go backend-go/internal/handlers/responses_continue_thinking.go backend-go/internal/handlers/continue_thinking_log_attribution_test.go
git commit -m "feat: preserve cache writes through continue thinking"
```

### Task 5: Cover Provider, Chat, Stream, And Forward-Proxy Parsers

**Files:**
- Modify: `backend-go/internal/providers/responses_upstream.go`
- Modify: `backend-go/internal/providers/responses_upstream_test.go`
- Modify: `backend-go/internal/handlers/chat_completions.go`
- Modify: `backend-go/internal/handlers/chat_completions_usage_test.go`
- Modify: `backend-go/internal/handlers/proxy.go`
- Modify: `backend-go/internal/forwardproxy/anthropic.go`
- Modify: `backend-go/internal/forwardproxy/interceptor.go`
- Modify: `backend-go/internal/forwardproxy/server.go`
- Modify: `backend-go/internal/forwardproxy/requestlog_capture.go`
- Modify: `backend-go/internal/forwardproxy/requestlog_capture_test.go`

**Interfaces:**
- Consumes: shared normalization and `NewStreamSynthesizerForModel` from Task 2.
- Produces: model-aware provider conversion, Chat JSON/SSE metrics, and forward-proxy JSON/SSE metrics.

- [ ] **Step 1: Write failing independent-parser tests**

Add these named tests:

- `TestConvertResponsesUsageToClaudeUsage_CacheWriteGPT56`
- `TestHandleStreamResponse_CacheWriteGPT56`
- `TestExtractChatUsageFromJSON_CacheWriteGPT56`
- `TestExtractChatUsageFromSSE_CacheWriteModelPrecedence`
- `TestParseResponsesJSONUsage_CacheWriteModelGate`
- `TestParseOpenAIChatJSONUsage_CacheWriteModelGate`
- `TestStreamParserWriter_CacheWriteRequestModelFallback`

Use the Responses JSON shape for Responses/provider tests:

```json
{"model":"gpt-5.6-sol","usage":{"input_tokens":100,"input_tokens_details":{"cached_tokens":20,"cache_write_tokens":30},"output_tokens":10,"total_tokens":110}}
```

Use the Responses SSE shape for stream tests:

```text
data: {"type":"response.completed","response":{"model":"gpt-5.6-sol","usage":{"input_tokens":100,"input_tokens_details":{"cached_tokens":20,"cache_write_tokens":30},"output_tokens":10,"total_tokens":110}}}
```

Use the Chat JSON shape for Chat tests:

```json
{"model":"gpt-5.6-sol","usage":{"prompt_tokens":100,"prompt_tokens_details":{"cached_tokens":20,"cache_write_tokens":30},"completion_tokens":10,"total_tokens":110}}
```

Assert each parser result with:

```go
if usage.InputTokens != 50 || usage.CacheCreationInputTokens != 30 || usage.CacheReadInputTokens != 20 {
	t.Fatalf("usage = %+v", usage)
}
```

For Chat SSE use:

```text
data: {"model":"gpt-5.6-sol","usage":{"prompt_tokens":100,"prompt_tokens_details":{"cached_tokens":20,"cache_write_tokens":30},"completion_tokens":10,"total_tokens":110}}

data: [DONE]
```

Use this exact shared case table in each named unit parser test:

```go
tests := []struct {
	name, responseModel, requestModel string
	wantInput, wantCreate, wantRead int
}{
	{"gpt56", "gpt-5.6-sol", "gpt-5.6", 50, 30, 20},
	{"older", "gpt-5.5", "gpt-5.5", 80, 0, 20},
	{"request fallback", "", "gpt-5.6", 50, 30, 20},
	{"response precedence", "gpt-5.5", "gpt-5.6", 80, 0, 20},
}
```

For handler-level coverage, update `TestChatCompletionsHandler_RecordsNonStreamOpenAIUsage` to request/respond with `gpt-5.6-sol`, add `cache_write_tokens:30`, and expect `50/30/20`. Update `TestHandleHTTPForward_InterceptedResponsesJSONParsesUsage` and `TestHandleHTTPForward_InterceptedOpenAIChatSSEParsesFinalUsageAndModel` the same way using their protocol-specific detail objects.

- [ ] **Step 2: Run focused parser tests and verify RED**

```bash
cd backend-go && go test ./internal/providers ./internal/handlers ./internal/forwardproxy -run 'CacheWrite|TestChatCompletionsHandler_RecordsNonStreamOpenAIUsage|TestHandleHTTPForward_InterceptedResponsesJSONParsesUsage|TestHandleHTTPForward_InterceptedOpenAIChatSSEParsesFinalUsageAndModel' -count=1
```

Expected: FAIL because independent parsers do not extract or gate writes.

- [ ] **Step 3: Make provider and Chat parsing model-aware**

Carry the model sent upstream on the request-scoped provider instance without changing the shared `Provider` interface:

```go
type ResponsesUpstreamProvider struct {
	requestModel string
}
```

`GetProvider` returns a fresh instance per request. In `ConvertToProviderRequest`, after suffix stripping/model mapping:

```go
if model, ok := responsesReq["model"].(string); ok {
	p.requestModel = strings.TrimSpace(model)
}
```

Change the inner converter to:

```go
func convertResponsesUsageToClaudeUsage(usageMap map[string]interface{}, responseModel, requestModel string) *types.Usage
```

For non-stream conversion, pass `asString(responsesResp["model"])` and `p.requestModel`. For both stream terminal call sites, pass the response model already extracted from the terminal payload and `p.requestModel`. Parse `cache_write_tokens`, call `NormalizeOpenAIInputTokens`, and assign all three returned buckets.

Extend Chat usage exactly:

```go
type chatUsageMetrics struct {
	InputTokens              int
	OutputTokens             int
	CacheCreationInputTokens int
	CacheReadInputTokens     int
	TotalTokens              int
	ResponseModel            string
}

func extractChatUsageFromJSON(body []byte, requestModel string) *chatUsageMetrics
func extractChatUsageFromSSE(body []byte, requestModel string) *chatUsageMetrics
```

Implement Chat parsing with:

```go
responseModel := strings.TrimSpace(gjson.GetBytes(body, "model").String())
tokens := utils.NormalizeOpenAIInputTokens(
	int(gjson.GetBytes(body, "usage.prompt_tokens").Int()),
	int(gjson.GetBytes(body, "usage.prompt_tokens_details.cached_tokens").Int()),
	int(gjson.GetBytes(body, "usage.prompt_tokens_details.cache_write_tokens").Int()),
	responseModel,
	requestModel,
)
return &chatUsageMetrics{
	InputTokens:              tokens.InputTokens,
	OutputTokens:             int(gjson.GetBytes(body, "usage.completion_tokens").Int()),
	CacheCreationInputTokens: tokens.CacheCreationInputTokens,
	CacheReadInputTokens:     tokens.CacheReadInputTokens,
	TotalTokens:              int(gjson.GetBytes(body, "usage.total_tokens").Int()),
	ResponseModel:            responseModel,
}
```

Pass `req.Model` at the two extraction caller sites, assign creation tokens/cost to request logs, and pass creation into pricing. Use `NewStreamSynthesizerForModel(upstream.ServiceType, requestModel)` in `proxy.go`.

- [ ] **Step 4: Thread request model through forward-proxy parsing**

Use explicit signatures:

```go
func parseInterceptedJSONResponse(path, requestModel string, body []byte) *utils.StreamUsage
func newInterceptedStreamParser(path, requestModel string) *StreamParserWriter
func NewTypedStreamParserWriter(serviceType string, protocol utils.FirstTokenProtocol, requestModel string) *StreamParserWriter
```

Keep the no-argument compatibility wrapper compiling:

```go
func NewStreamParserWriter() *StreamParserWriter {
	return NewTypedStreamParserWriter("claude", utils.FirstTokenProtocolClaudeSSE, "")
}
```

Update existing direct calls in `anthropic.go` and `requestlog_capture_test.go` to pass `""` when no request model is relevant.

At interceptor/server call sites:

```go
kind := detectInterceptedRequestKind(req.URL.Path)
requestModel, _ := extractInterceptedRequestMeta(kind.logType, req.URL.Path, reqBody)
parser := newInterceptedStreamParser(req.URL.Path, requestModel)
```

Pass the same `requestModel` into JSON parsing. In `NewTypedStreamParserWriter`:

```go
return &StreamParserWriter{
	synthesizer: utils.NewStreamSynthesizerForModel(serviceType, requestModel),
	detector:    detector,
}
```

In Responses JSON parsing:

```go
tokens := utils.NormalizeOpenAIInputTokens(
	rawInputTokens,
	cacheReadTokens,
	int(gjson.GetBytes(body, "usage.input_tokens_details.cache_write_tokens").Int()),
	usage.Model,
	requestModel,
)
usage.InputTokens = tokens.InputTokens
usage.CacheCreationInputTokens = tokens.CacheCreationInputTokens
usage.CacheReadInputTokens = tokens.CacheReadInputTokens
```

Use the same block in Chat JSON parsing with `prompt_tokens_details.cache_write_tokens`.

- [ ] **Step 5: Run focused parser tests and verify GREEN**

Run the Step 2 command. Expected: PASS.

- [ ] **Step 6: Commit remaining parser support**

```bash
git add backend-go/internal/providers/responses_upstream.go backend-go/internal/providers/responses_upstream_test.go backend-go/internal/handlers/chat_completions.go backend-go/internal/handlers/chat_completions_usage_test.go backend-go/internal/handlers/proxy.go backend-go/internal/forwardproxy/anthropic.go backend-go/internal/forwardproxy/interceptor.go backend-go/internal/forwardproxy/server.go backend-go/internal/forwardproxy/requestlog_capture.go backend-go/internal/forwardproxy/requestlog_capture_test.go
git commit -m "feat: propagate gpt-5.6 cache-write metrics"
```

### Task 6: Replace Reasoning Icons With Text Badges

**Files:**
- Modify: `frontend/src/components/RequestLogTable.vue`
- Modify: `frontend/src/components/AddChannelModal.vue`
- Modify: `frontend/src/services/api.ts`
- Temporary create/delete: `frontend/reasoning-badge-preview.html`
- Temporary create/delete: `frontend/src/reasoning-badge-preview.ts`
- Temporary create/delete: `tmp/gpt56-badges/capture.py`

**Interfaces:**
- Consumes: `RequestLog.reasoningEffort` string.
- Produces: label/class helpers used by compact and expanded request-log layouts.

- [ ] **Step 1: Extend suffix choices and replace icon mapping**

```ts
const thinkingSuffixLevels = ['low', 'medium', 'high', 'xhigh', 'max', 'ultra'] as const
```

Replace the gauge helper with:

```ts
const reasoningEffortLevels = new Set(['low', 'medium', 'high', 'xhigh', 'max', 'ultra'])

const getReasoningEffortLabel = (effort: string): string => effort.trim().toLowerCase()

const getReasoningEffortClass = (effort: string): string => {
  const normalized = getReasoningEffortLabel(effort)
  return reasoningEffortLevels.has(normalized) ? `effort-${normalized}` : 'effort-neutral'
}
```

Render the same badge in compact and expanded slots:

```vue
<span
  v-if="item.reasoningEffort"
  class="reasoning-effort-badge"
  :class="getReasoningEffortClass(item.reasoningEffort)"
>
  {{ getReasoningEffortLabel(item.reasoningEffort) }}
</span>
```

- [ ] **Step 2: Add stable, restrained badge styling**

Use fixed 20px height, 38-64px width constraints, 6px radius, 1px border, centered 11px semibold text, `letter-spacing: 0`, and no icon:

```css
.reasoning-effort-badge {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  min-width: 38px;
  max-width: 64px;
  height: 20px;
  padding: 0 6px;
  margin-left: 6px;
  border: 1px solid currentColor;
  border-radius: 6px;
  font-size: 11px;
  font-weight: 600;
  line-height: 1;
  letter-spacing: 0;
  text-transform: lowercase;
  white-space: nowrap;
}
```

Add the complete class palette:

```css
.effort-low { color: #2e7d32; background: rgba(46, 125, 50, 0.1); }
.effort-medium { color: #0277bd; background: rgba(2, 119, 189, 0.1); }
.effort-high { color: #a65f00; background: rgba(166, 95, 0, 0.1); }
.effort-xhigh { color: #c62828; background: rgba(198, 40, 40, 0.1); }
.effort-max { color: #ad1457; background: rgba(173, 20, 87, 0.1); }
.effort-ultra { color: #6a1b9a; background: rgba(106, 27, 154, 0.1); }
.effort-neutral { color: #616161; background: rgba(97, 97, 97, 0.1); }
```

Keep the current wrapping `v-tooltip` and replace only its gauge-icon child with the badge markup from Step 1. Update the API type comment to `low/medium/high/xhigh/max/ultra`.

- [ ] **Step 3: Run frontend checks**

```bash
cd frontend && bun run type-check
cd frontend && bun run build
cd frontend && bunx prettier --check src/components/RequestLogTable.vue src/components/AddChannelModal.vue src/services/api.ts
```

Expected: every command exits 0.

- [ ] **Step 4: Inspect desktop and mobile rendering**

Create temporary `frontend/reasoning-badge-preview.html` and `frontend/src/reasoning-badge-preview.ts` via `apply_patch`. Use this HTML:

```html
<!doctype html>
<html lang="en">
  <head>
    <meta charset="UTF-8" />
    <meta name="viewport" content="width=device-width, initial-scale=1.0" />
    <title>Request log reasoning badges</title>
  </head>
  <body>
    <div id="app"></div>
    <script type="module" src="/src/reasoning-badge-preview.ts"></script>
  </body>
</html>
```

The TypeScript mounts the real component with Vuetify/i18n and mocks its APIs:

```ts
import { createApp, h } from 'vue'
import vuetify from './plugins/vuetify'
import i18n from './plugins/i18n'
import RequestLogTable from './components/RequestLogTable.vue'
import type { RequestLog, RequestLogStats } from './services/api'
import './assets/style.css'

localStorage.setItem('requestlog-sse-enabled', 'false')
const efforts = ['low', 'medium', 'high', 'xhigh', 'max', 'ultra', 'future']
const now = new Date().toISOString()
const logs: RequestLog[] = efforts.map((reasoningEffort, index) => ({
  id: `preview-${reasoningEffort}`,
  status: 'completed',
  initialTime: now,
  completeTime: now,
  durationMs: 1200 + index,
  type: 'responses',
  providerName: 'Codex',
  model: 'claude-opus-4-6',
  responseModel: 'gpt-5.6-sol',
  reasoningEffort,
  serviceTier: index % 2 === 0 ? 'priority' : 'default',
  serviceTierOverridden: index % 3 === 0,
  inputTokens: 50,
  outputTokens: 10,
  cacheCreationInputTokens: 30,
  cacheReadInputTokens: 20,
  totalTokens: 110,
  price: 0.01,
  httpStatus: 200,
  stream: true,
  transport: 'sse',
  channelId: 1,
  channelName: 'GPT-5.6 Preview',
  endpoint: '/v1/responses',
  createdAt: now
}))
const zeroGroup = { count: 0, success: 0, failure: 0, inputTokens: 0, outputTokens: 0, cacheCreationInputTokens: 0, cacheReadInputTokens: 0, cost: 0, avgLatencyMs: 0, avgTps: 0, avgTpsSampleCount: 0 }
const stats: RequestLogStats = {
  totalRequests: logs.length,
  totalSuccess: logs.length,
  totalFailure: 0,
  totalTokens: { inputTokens: 350, outputTokens: 70, cacheCreationInputTokens: 210, cacheReadInputTokens: 140, totalTokens: 770 },
  totalCost: 0.07,
  avgLatencyMs: 1200,
  avgTps: 8,
  avgTpsSampleCount: logs.length,
  p95LatencyMs: 1300,
  byProvider: { Codex: zeroGroup },
  byModel: { 'gpt-5.6-sol': zeroGroup },
  byClient: {},
  bySession: {},
  byApiKey: {},
  timeRange: { from: now, to: now }
}
const json = (data: unknown) => new Response(JSON.stringify(data), { status: 200, headers: { 'Content-Type': 'application/json' } })
window.fetch = async input => {
  const path = new URL(typeof input === 'string' ? input : input.url, location.origin).pathname
  if (path.endsWith('/logs/stats')) return json(stats)
  if (path.endsWith('/logs/sessions/active')) return json([])
  if (path.endsWith('/logs')) return json({ requests: logs, total: logs.length, hasMore: false })
  if (path.endsWith('/keys')) return json({ keys: [], total: 0 })
  return json({})
}
createApp({ render: () => h(RequestLogTable, { currentUserRole: 'user' }) }).use(vuetify).use(i18n).mount('#app')
```

Create `tmp/gpt56-badges/capture.py` via `apply_patch`:

```python
from playwright.sync_api import sync_playwright

with sync_playwright() as p:
    browser = p.chromium.launch()
    cases = [
        ("desktop", {"width": 1440, "height": 900}, None),
        ("mobile", {"width": 390, "height": 844}, "Mozilla/5.0 (iPhone; CPU iPhone OS 17_0 like Mac OS X) AppleWebKit/605.1.15 Mobile/15E148"),
    ]
    for name, viewport, user_agent in cases:
        context = browser.new_context(viewport=viewport, user_agent=user_agent)
        page = context.new_page()
        page.goto("http://127.0.0.1:5173/reasoning-badge-preview.html", wait_until="networkidle")
        page.locator(".reasoning-effort-badge").first.wait_for()
        page.screenshot(path=f"tmp/gpt56-badges/{name}.png", full_page=True)
        page.locator(".reasoning-effort-badge").first.hover()
        page.locator(".v-overlay__content").last.wait_for(state="visible")
        page.screenshot(path=f"tmp/gpt56-badges/{name}-tooltip.png", full_page=True)
        context.close()
    browser.close()
```

Start `bun run dev --host 127.0.0.1` in `frontend/` with `exec_command`, retain its session ID, and wait only for its original output to report the URL. Run `python3 tmp/gpt56-badges/capture.py` from the repository root. Inspect all four PNGs with `view_image`, checking the real component's desktop table, mobile cards, service-tier/mapping indicators, badge fit, and tooltip. Stop Vite with `write_stdin` Ctrl-C and wait for exit. Delete both temporary frontend preview files via `apply_patch`; keep `tmp/` artifacts untracked.

- [ ] **Step 5: Commit the UI**

```bash
git add frontend/src/components/RequestLogTable.vue frontend/src/components/AddChannelModal.vue frontend/src/services/api.ts
git commit -m "feat: show reasoning effort text badges"
```

### Task 7: Full Verification And Changelog

**Files:**
- Modify: `CHANGELOG.md`

**Interfaces:**
- Consumes: all prior tasks.
- Produces: verified release note and final review evidence.

- [ ] **Step 1: Add the unreleased changelog entry**

```markdown
- feat: support GPT-5.6 max/ultra reasoning and cache-write accounting.
```

- [ ] **Step 2: Format and inspect the diff**

Run:

```bash
cd backend-go && gofmt -w internal/utils/openai_usage.go internal/utils/openai_usage_test.go internal/utils/model_suffix.go internal/utils/model_suffix_test.go internal/utils/stream_synthesizer.go internal/utils/stream_synthesizer_test.go internal/providers/responses_upstream.go internal/providers/responses_upstream_test.go internal/converters/responses_to_chat.go internal/converters/responses_to_chat_test.go internal/converters/chat_to_claude.go internal/converters/chat_to_claude_test.go internal/types/types.go internal/types/chat_types.go internal/requestlog/types.go internal/handlers/responses.go internal/handlers/first_token_stream_paths_test.go internal/handlers/responses_websocket.go internal/handlers/responses_websocket_test.go internal/handlers/responses_continue_thinking.go internal/handlers/continue_thinking_log_attribution_test.go internal/handlers/chat_completions.go internal/handlers/chat_completions_usage_test.go internal/handlers/proxy.go internal/continuethinking/usage.go internal/continuethinking/usage_test.go internal/continuethinking/fold.go internal/continuethinking/fold_helpers.go internal/continuethinking/fold_test.go internal/forwardproxy/anthropic.go internal/forwardproxy/interceptor.go internal/forwardproxy/server.go internal/forwardproxy/requestlog_capture.go internal/forwardproxy/requestlog_capture_test.go
```

Then:

```bash
git diff --check
git status --short
```

Expected: no formatting errors; only planned files and the user's pre-existing `tmp/` are present.

- [ ] **Step 3: Run the full verification suite**

```bash
cd backend-go && go test ./... -count=1
cd backend-go && make lint
cd frontend && bun run type-check
cd frontend && bun run build
cd frontend && bunx prettier --check .
```

Expected: all commands exit 0 with no test, lint, type, build, or formatting failures.

- [ ] **Step 4: Request final code review**

Ask the reviewer to verify spec compliance, response-model precedence, token arithmetic, all independent parsers, literal `ultra`, UI fallback behavior, and regression coverage. Fix every finding with a failing test first and rerun Step 3.

- [ ] **Step 5: Commit verification metadata**

```bash
git add CHANGELOG.md
git commit -m "docs: note gpt-5.6 bridge support"
```
