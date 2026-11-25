import { describe, expect, test } from 'bun:test'

import { estimateTokens, parseDebugBody, repairTruncatedJSON } from './debugBodyParser'

describe('debugBodyParser (Magpie-inspired piece architecture)', () => {
  test('unwraps Antigravity / Gemini Cloud Code request envelope and SSE response', () => {
    const req = JSON.stringify({
      project: 'demo-proj',
      model: 'gemini-4-hydrogen-high',
      requestId: 'req_123',
      request: {
        systemInstruction: { parts: [{ text: 'Be helpful.' }] },
        generationConfig: {
          maxOutputTokens: 262144,
          thinkingConfig: { includeThoughts: true, thinkingLevel: 'HIGH' }
        },
        contents: [
          { role: 'user', parts: [{ text: 'Check files' }] },
          {
            role: 'model',
            parts: [
              { text: 'Thinking...', thought: true },
              { functionCall: { id: 'c1', name: 'list_dir', args: { path: '.' } } }
            ]
          },
          { role: 'user', parts: [{ functionResponse: { id: 'c1', name: 'list_dir', response: { files: ['a.ts'] } } }] }
        ],
        tools: [{ functionDeclarations: [{ name: 'list_dir', description: 'List a directory' }] }]
      }
    })

    const parsedReq = parseDebugBody(req, 'request')
    expect(parsedReq.protocol).toBe('antigravity')
    expect(parsedReq.params).toContainEqual({ label: 'model', value: 'gemini-4-hydrogen-high' })
    expect(parsedReq.params).toContainEqual({ label: 'project', value: 'demo-proj' })
    expect(parsedReq.params).toContainEqual({ label: 'maxOutputTokens', value: '262144' })
    expect(parsedReq.params).toContainEqual({ label: 'thinking_level', value: 'HIGH' })
    expect(parsedReq.systemPieces).toHaveLength(1)
    expect(parsedReq.systemPieces[0].text).toBe('Be helpful.')
    expect(parsedReq.pieces.map(p => p.role)).toEqual(['user', 'thinking', 'call', 'result'])
    expect(parsedReq.pieces[2].name).toBe('list_dir')
    expect(parsedReq.pieces[3].name).toBe('list_dir')
    expect(parsedReq.tools).toHaveLength(1)
    expect(parsedReq.tools[0].name).toBe('list_dir')
    expect(parsedReq.tools[0].description).toBe('List a directory')
    expect(parsedReq.extraFields.some(f => f.key === 'requestId' && f.value === 'req_123')).toBe(true)

    // Antigravity SSE with response envelope including usage-only trailing chunk
    const sse = [
      'data: {"response":{"candidates":[{"content":{"parts":[{"text":"Plan ","thought":true},{"text":"Hello"}]}}],"modelVersion":"gemini-4-hydrogen"}}',
      '',
      'data: {"response":{"candidates":[{"content":{"parts":[{"text":" world"}]},"finishReason":"STOP"}],"modelVersion":"gemini-4-hydrogen"}}',
      '',
      'data: {"response":{"usageMetadata":{"promptTokenCount":100,"candidatesTokenCount":20,"thoughtsTokenCount":5,"totalTokenCount":125},"modelVersion":"gemini-4-hydrogen"}}'
    ].join('\n')

    const parsedResp = parseDebugBody(sse, 'response')
    expect(parsedResp.protocol).toBe('antigravity')
    expect(parsedResp.params).toContainEqual({ label: 'model', value: 'gemini-4-hydrogen' })
    expect(parsedResp.params).toContainEqual({ label: 'finish_reason', value: 'STOP' })
    expect(parsedResp.params).toContainEqual({
      label: 'tokens',
      value: '100 in / 20 out / 5 thoughts / 125 total'
    })
    expect(parsedResp.pieces).toHaveLength(2)
    expect(parsedResp.pieces[0]).toMatchObject({ role: 'thinking', text: 'Plan ' })
    expect(parsedResp.pieces[1]).toMatchObject({ role: 'assistant', text: 'Hello world' })
    expect(parsedResp.streamSummary?.totalEvents).toBe(3)
  })

  test('parses OpenAI chat completions request/response & data-only SSE with tool_call correlation', () => {
    const req = JSON.stringify({
      model: 'gpt-5',
      messages: [
        { role: 'developer', content: 'Strict mode' },
        { role: 'user', content: 'Read a.ts' },
        {
          role: 'assistant',
          content: null,
          reasoning_content: 'Need file',
          tool_calls: [
            { id: 'call_42', type: 'function', function: { name: 'read_file', arguments: '{"path":"a.ts"}' } }
          ]
        },
        { role: 'tool', tool_call_id: 'call_42', content: 'export const x = 1' }
      ],
      tools: [{ type: 'function', function: { name: 'read_file', description: 'Reads file' } }]
    })

    const parsedReq = parseDebugBody(req, 'request')
    expect(parsedReq.protocol).toBe('openai-chat')
    expect(parsedReq.systemPieces).toHaveLength(1)
    expect(parsedReq.systemPieces[0]).toMatchObject({ role: 'developer', text: 'Strict mode' })
    expect(parsedReq.pieces.map(p => p.role)).toEqual(['user', 'thinking', 'call', 'result'])
    expect(parsedReq.pieces[3].name).toBe('read_file')
    expect(parsedReq.pieces[3].callId).toBe('call_42')

    const sse = [
      'data: {"id":"chatcmpl-1","model":"gpt-5","choices":[{"index":0,"delta":{"role":"assistant","reasoning_content":"think "},"finish_reason":null}]}',
      '',
      'data: {"id":"chatcmpl-1","model":"gpt-5","choices":[{"index":0,"delta":{"content":"Hello "},"finish_reason":null}]}',
      '',
      'data: {"id":"chatcmpl-1","model":"gpt-5","choices":[{"index":0,"delta":{"content":"world","tool_calls":[{"index":0,"id":"call_1","type":"function","function":{"name":"read_file","arguments":"{\\"path\\":"}}]},"finish_reason":null}]}',
      '',
      'data: {"id":"chatcmpl-1","model":"gpt-5","choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"function":{"arguments":"\\"a.ts\\"}"}}]},"finish_reason":"tool_calls"}],"usage":{"prompt_tokens":100,"completion_tokens":20,"total_tokens":120}}',
      '',
      'data: [DONE]'
    ].join('\n')

    const parsedResp = parseDebugBody(sse, 'response')
    expect(parsedResp.protocol).toBe('openai-chat')
    expect(parsedResp.params).toContainEqual({ label: 'model', value: 'gpt-5' })
    expect(parsedResp.params).toContainEqual({ label: 'finish_reason', value: 'tool_calls' })
    expect(parsedResp.params).toContainEqual({ label: 'tokens', value: '100 in / 20 out / 120 total' })
    expect(parsedResp.pieces.map(p => p.role)).toEqual(['thinking', 'assistant', 'call'])
    expect(parsedResp.pieces[0].text).toBe('think ')
    expect(parsedResp.pieces[1].text).toBe('Hello world')
    expect(parsedResp.pieces[2]).toMatchObject({ name: 'read_file', text: '{\n  "path": "a.ts"\n}' })
  })

  test('parses Responses API namespaces, sealed reasoning, generalized tool calls, and authoritative JSONL output', () => {
    const wsReq = JSON.stringify({
      type: 'response.create',
      response: {
        model: 'gpt-5-codex',
        instructions: 'Follow rules',
        reasoning: { effort: 'high' },
        tools: [
          { type: 'namespace', name: 'functions', tools: [{ type: 'function', name: 'exec_command' }] },
          { type: 'namespace', name: 'mcp__github__tools', tools: [{ name: 'list_prs' }, { name: 'get_pr' }] }
        ],
        input: [
          { type: 'message', role: 'user', content: [{ type: 'input_text', text: 'Run tests' }] },
          { type: 'reasoning', summary: [], encrypted_content: 'ZW5jcnlwdGVkX3JlYXNvbmluZ19ibG9jaw==' },
          { type: 'local_shell_call', call_id: 'sh1', name: 'shell', action: { command: ['bun', 'test'] } },
          { type: 'local_shell_call_output', call_id: 'sh1', output: 'ok' },
          { type: 'apply_patch_call', call_id: 'ap1', name: 'apply_patch', input: '*** Begin Patch' },
          { type: 'mystery_custom_item', foo: 'bar' }
        ]
      }
    })

    const parsedReq = parseDebugBody(wsReq, 'request')
    expect(parsedReq.protocol).toBe('responses')
    expect(parsedReq.params).toContainEqual({ label: 'model', value: 'gpt-5-codex' })
    expect(parsedReq.params).toContainEqual({ label: 'reasoning_effort', value: 'high' })
    expect(parsedReq.systemPieces[0].text).toBe('Follow rules')
    expect(parsedReq.tools.map(t => t.name)).toEqual(['exec_command', 'github'])
    expect(parsedReq.tools[1]).toMatchObject({ tag: 'mcp', count: 2 })
    expect(parsedReq.pieces.map(p => p.role)).toEqual(['user', 'sealed', 'call', 'result', 'call', 'other'])
    expect(parsedReq.pieces[1].size).toBeGreaterThan(0)
    expect(parsedReq.pieces[3].name).toBe('shell')
    expect(parsedReq.pieces[5].name).toBe('mystery_custom_item')

    // Authoritative completed Responses JSONL (includes sealed reasoning + shell_call + assistant message)
    const wsResp = [
      '{"type":"response.created","response":{"id":"r1","model":"gpt-5-codex"}}',
      '{"type":"response.reasoning_summary_text.delta","item_id":"rs1","delta":"Thinking"}',
      '{"type":"response.output_text.delta","item_id":"m1","delta":"All good"}',
      '{"type":"response.completed","response":{"id":"r1","model":"gpt-5-codex","status":"completed","output":[{"id":"rs1","type":"reasoning","summary":[{"text":"Thinking"}],"encrypted_content":"abc12345"},{"id":"sc1","type":"shell_call","call_id":"c_sc1","name":"shell","action":{"cmd":"bun test"}},{"id":"m1","type":"message","role":"assistant","content":[{"type":"output_text","text":"All good"}]}],"usage":{"input_tokens":50,"input_tokens_details":{"cached_tokens":10},"output_tokens":15,"total_tokens":65}}}'
    ].join('\n')

    const parsedResp = parseDebugBody(wsResp, 'response')
    expect(parsedResp.protocol).toBe('responses')
    expect(parsedResp.params).toContainEqual({ label: 'model', value: 'gpt-5-codex' })
    expect(parsedResp.params).toContainEqual({ label: 'status', value: 'completed' })
    expect(parsedResp.params).toContainEqual({ label: 'tokens', value: '50 in / 15 out / 65 total / 10 cache' })
    expect(parsedResp.pieces.map(p => p.role)).toEqual(['thinking', 'call', 'assistant'])
    expect(parsedResp.pieces[0]).toMatchObject({ text: 'Thinking', size: 8 })
    expect(parsedResp.pieces[1].name).toBe('shell')
    expect(parsedResp.pieces[2].text).toBe('All good')
  })

  test('merges Claude SSE usage, preserves block order, handles redacted_thinking and safe images', () => {
    const claudeReq = JSON.stringify({
      model: 'claude-sonnet-4',
      system: [{ type: 'text', text: 'System A' }],
      messages: [
        {
          role: 'user',
          content: [
            { type: 'image', source: { type: 'base64', media_type: 'image/png', data: 'iVBORw0KGgo=' } },
            { type: 'image', source: { type: 'base64', media_type: 'image/svg+xml', data: 'PHN2Zz48L3N2Zz4=' } },
            { type: 'text', text: 'Inspect this' }
          ]
        },
        {
          role: 'assistant',
          content: [
            { type: 'redacted_thinking', data: 'sealed-bytes' },
            { type: 'tool_use', id: 'tu_1', name: 'Read', input: { file: 'x.ts' } }
          ]
        },
        {
          role: 'user',
          content: [{ type: 'tool_result', tool_use_id: 'tu_1', content: 'file content' }]
        }
      ]
    })

    const parsedReq = parseDebugBody(claudeReq, 'request')
    expect(parsedReq.protocol).toBe('claude')
    expect(parsedReq.pieces[0]).toMatchObject({ role: 'image', name: 'image/png' })
    expect(parsedReq.pieces[0].imageSrc).toStartWith('data:image/png;base64,')
    // SVG must NOT produce an <img src> data URL
    expect(parsedReq.pieces[1].imageSrc).toBeUndefined()
    expect(parsedReq.pieces[3]).toMatchObject({ role: 'sealed', size: 12 })
    expect(parsedReq.pieces[5]).toMatchObject({ role: 'result', name: 'Read', text: 'file content' })

    const claudeSSE = [
      'event: message_start',
      'data: {"type":"message_start","message":{"model":"claude-sonnet-4","usage":{"input_tokens":200,"cache_read_input_tokens":150,"output_tokens":1}}}',
      '',
      'event: content_block_start',
      'data: {"type":"content_block_start","index":0,"content_block":{"type":"thinking","thinking":""}}',
      '',
      'event: content_block_delta',
      'data: {"type":"content_block_delta","index":0,"delta":{"type":"thinking_delta","thinking":"Plan "}}',
      '',
      'event: content_block_start',
      'data: {"type":"content_block_start","index":1,"content_block":{"type":"tool_use","id":"t1","name":"Read"}}',
      '',
      'event: content_block_delta',
      'data: {"type":"content_block_delta","index":1,"delta":{"type":"input_json_delta","partial_json":"{\\"file\\":\\"x\\"}"}}',
      '',
      'event: content_block_start',
      'data: {"type":"content_block_start","index":2,"content_block":{"type":"text","text":""}}',
      '',
      'event: content_block_delta',
      'data: {"type":"content_block_delta","index":2,"delta":{"type":"text_delta","text":"Answer"}}',
      '',
      'event: message_delta',
      'data: {"type":"message_delta","delta":{"stop_reason":"tool_use"},"usage":{"output_tokens":42}}'
    ].join('\n')

    const parsedResp = parseDebugBody(claudeSSE, 'response')
    expect(parsedResp.protocol).toBe('claude')
    expect(parsedResp.params).toContainEqual({ label: 'model', value: 'claude-sonnet-4' })
    expect(parsedResp.params).toContainEqual({ label: 'stop_reason', value: 'tool_use' })
    expect(parsedResp.params).toContainEqual({ label: 'tokens', value: '200 in / 42 out / 150 cache' })
    expect(parsedResp.pieces.map(p => p.role)).toEqual(['thinking', 'call', 'assistant'])
    expect(parsedResp.pieces[0].text).toBe('Plan ')
    expect(parsedResp.pieces[1]).toMatchObject({ name: 'Read', text: '{\n  "file": "x"\n}' })
    expect(parsedResp.pieces[2].text).toBe('Answer')
  })

  test('never silently drops unknown fields (zero-data-loss extraFields fallback)', () => {
    const customReq = JSON.stringify({
      model: 'custom-model-v1',
      customPayload: { alpha: 1, beta: 'hello' },
      metadata: { user_id: 'u_99' }
    })

    const res = parseDebugBody(customReq, 'request')
    expect(res.params).toContainEqual({ label: 'model', value: 'custom-model-v1' })
    expect(res.extraFields.map(f => f.key)).toEqual(['customPayload', 'metadata'])
    expect(res.extraFields[0].value).toContain('"alpha": 1')
  })

  test('parses Gemini JSON array stream', () => {
    const streamArray = JSON.stringify([
      { candidates: [{ content: { parts: [{ text: 'Hel' }] } }], modelVersion: 'gemini-2.5-flash' },
      {
        candidates: [{ content: { parts: [{ text: 'lo!' }] }, finishReason: 'STOP' }],
        usageMetadata: { promptTokenCount: 10, candidatesTokenCount: 2, totalTokenCount: 12 },
        modelVersion: 'gemini-2.5-flash'
      }
    ])
    const parsedArr = parseDebugBody(streamArray, 'response')
    expect(parsedArr.protocol).toBe('gemini')
    expect(parsedArr.params).toContainEqual({ label: 'model', value: 'gemini-2.5-flash' })
    expect(parsedArr.params).toContainEqual({ label: 'finish_reason', value: 'STOP' })
    expect(parsedArr.pieces).toHaveLength(1)
    expect(parsedArr.pieces[0]).toMatchObject({ role: 'assistant', text: 'Hello!' })
  })

  test('repairs truncated JSON, truncated SSE, and truncated JSONL streams', () => {
    const cases: Array<[string, string]> = [
      ['mid-string', '{"model":"claude-sonnet-4","messages":[{"role":"user","content":"hel'],
      ['trailing backslash', '{"model":"gpt-5","messages":[{"role":"user","content":"abc\\'],
      ['incomplete unicode escape', '{"model":"gpt-5","messages":[{"role":"user","content":"abc\\u00'],
      ['mid-key', '{"model":"gpt-5","mess'],
      ['after colon', '{"model":"gpt-5","messages": '],
      ['after comma', '{"model":"gpt-5","stream":true,'],
      ['mid-literal', '{"model":"gpt-5","stream":tru'],
      ['mid-number exponent', '{"model":"gpt-5","temperature":1e+']
    ]

    for (const [label, snippet] of cases) {
      const repaired = repairTruncatedJSON(snippet)
      expect(repaired, label).not.toBeNull()
      expect(() => JSON.parse(repaired!), label).not.toThrow()

      const parsed = parseDebugBody(`${snippet}\n... [truncated]`, 'request')
      expect(parsed.truncated, label).toBe(true)
      expect(parsed.params.find(p => p.label === 'model')?.value, label).toBeTruthy()
    }

    const truncatedSSE =
      [
        'data: {"choices":[{"delta":{"content":"Part 1"}}]}',
        '',
        'data: {"choices":[{"delta":{"content":"Part 2"}}]}',
        '',
        'data: {"choices":[{"delta":{"content":"cut'
      ].join('\n') + '\n... [truncated]'

    const sseRes = parseDebugBody(truncatedSSE, 'response')
    expect(sseRes.truncated).toBe(true)
    expect(sseRes.pieces[0].text).toBe('Part 1Part 2cut')

    const singleTruncatedSSE = 'data: {"choices":[{"delta":{"content":"only chunk"}}' + '\n... [truncated]'
    const singleSseRes = parseDebugBody(singleTruncatedSSE, 'response')
    expect(singleSseRes.truncated).toBe(true)
    expect(singleSseRes.pieces[0].text).toBe('only chunk')

    // Truncated Responses JSONL where item 1 finished and item 2 is mid-delta
    const truncatedJSONL = [
      '{"type":"response.created","response":{"model":"gpt-5"}}',
      '{"type":"response.output_item.done","item":{"id":"rs1","type":"reasoning","summary":[{"text":"Done thought"}]}}',
      '{"type":"response.output_text.delta","item_id":"m2","delta":"Hello "}',
      '{"type":"response.output_text.delta","item_id":"m2","delta":"cut'
    ].join('\n')

    const jsonlRes = parseDebugBody(truncatedJSONL, 'response')
    expect(jsonlRes.truncated).toBe(true)
    expect(jsonlRes.pieces.map(p => p.role)).toEqual(['thinking', 'assistant'])
    expect(jsonlRes.pieces[0].text).toBe('Done thought')
    expect(jsonlRes.pieces[1].text).toBe('Hello cut')
  })

  test('handles JSON containing literal event:/data:, malformed non-truncated JSON, nulls, errors, and binary', () => {
    const jsonResp = JSON.stringify({
      id: 'msg_1',
      model: 'claude-sonnet-4',
      stop_reason: 'end_turn',
      content: [{ type: 'text', text: 'Example SSE:\nevent: message_start\ndata: {"ok":true}' }]
    })
    const res = parseDebugBody(jsonResp, 'response')
    expect(res.pieces[0].text).toContain('event: message_start')

    expect(repairTruncatedJSON('{foo: bar}')).toBeNull()
    expect(repairTruncatedJSON('{"a" "b"}')).toBeNull()
    expect(() => parseDebugBody('{foo: bar}', 'request')).toThrow('Unable to parse body')

    const trailingEmptyMsg = '{"model":"gpt-5","messages":[{"role":"user","content":"hi"},{'
    const parsedEmptyTail = parseDebugBody(trailingEmptyMsg, 'request')
    expect(parsedEmptyTail.truncated).toBe(true)
    expect(parsedEmptyTail.pieces).toHaveLength(1)

    const errJSON = JSON.stringify({ error: { code: 'invalid_request_error', message: 'Model not found' } })
    const errRes = parseDebugBody(errJSON, 'response')
    expect(errRes.protocol).toBe('error')
    expect(errRes.params).toContainEqual({ label: 'error', value: 'invalid_request_error' })
    expect(errRes.pieces[0]).toMatchObject({ role: 'error', text: 'invalid_request_error: Model not found' })

    expect(() => parseDebugBody('\x00\x01\x02binary', 'request')).toThrow('binary or compressed payload')

    expect(estimateTokens('hello world')).toBe(3)
    expect(estimateTokens('你好世界')).toBe(4)
  })

  test('preserves complete Responses items when trailing response.completed or output_item.done is truncated', () => {
    const truncatedCompleted =
      [
        '{"type":"response.created","response":{"id":"r1","model":"gpt-5-codex"}}',
        '{"type":"response.output_item.done","item":{"id":"rs1","type":"reasoning","summary":[{"text":"Full reasoning summary"}]}}',
        '{"type":"response.output_text.delta","item_id":"m1","delta":"Complete streamed answer."}',
        '{"type":"response.output_item.done","item":{"id":"m1","type":"message","role":"assistant","content":[{"type":"output_text","text":"Complete streamed answer."}]}}',
        '{"type":"response.output_item.done","item":{"id":"fc1","type":"function_call","call_id":"c1","name":"read_file","arguments":"{\\"path\\":\\"a.ts\\"}"}}',
        '{"type":"response.completed","response":{"id":"r1","model":"gpt-5-codex","status":"completed","output":[{"id":"rs1","type":"reasoning","summary":[{"text":"Full'
      ].join('\n') + '\n... [truncated]'

    const res = parseDebugBody(truncatedCompleted, 'response')
    expect(res.truncated).toBe(true)
    expect(res.pieces.map(p => p.role)).toEqual(['thinking', 'assistant', 'call'])
    expect(res.pieces[0].text).toBe('Full reasoning summary')
    expect(res.pieces[1].text).toBe('Complete streamed answer.')
    expect(res.pieces[2].name).toBe('read_file')

    const truncatedItemDone =
      [
        '{"type":"response.created","response":{"id":"r2","model":"gpt-5"}}',
        '{"type":"response.output_text.delta","item_id":"m1","delta":"Full streamed text."}',
        '{"type":"response.output_item.done","item":{"id":"m1","type":"message","role":"assistant","content":[{"type":"output_text","text":"Fu'
      ].join('\n') + '\n... [truncated]'

    const res2 = parseDebugBody(truncatedItemDone, 'response')
    expect(res2.truncated).toBe(true)
    expect(res2.pieces).toHaveLength(1)
    expect(res2.pieces[0].text).toBe('Full streamed text.')
  })

  test('handles mid-stream SSE errors without type, Responses .done/refusal/index-only tool calls, and event-typed Chat usage', () => {
    const midStreamErr = [
      'data: {"choices":[{"delta":{"content":"Partial"}}]}',
      '',
      'data: {"error":{"code":503,"message":"Upstream overloaded"}}'
    ].join('\n')
    const errRes = parseDebugBody(midStreamErr, 'response')
    expect(errRes.pieces.map(p => p.role)).toEqual(['assistant', 'error'])
    expect(errRes.pieces[1].text).toBe('503: Upstream overloaded')

    const doneOnlyResponses = [
      'event: response.created',
      'data: {"type":"response.created","response":{"id":"r1","model":"gpt-5"}}',
      '',
      'event: response.output_text.done',
      'data: {"type":"response.output_text.done","item_id":"msg_1","text":"Hi there"}',
      '',
      'event: response.refusal.done',
      'data: {"type":"response.refusal.done","item_id":"msg_2","refusal":"Cannot comply"}',
      '',
      'event: response.output_item.added',
      'data: {"type":"response.output_item.added","output_index":2,"item":{"type":"function_call","name":"lookup"}}',
      '',
      'event: response.function_call_arguments.delta',
      'data: {"type":"response.function_call_arguments.delta","output_index":2,"delta":"{\\"q\\":\\"x\\"}"}'
    ].join('\n')
    const doneRes = parseDebugBody(doneOnlyResponses, 'response')
    expect(doneRes.pieces.map(p => p.role)).toEqual(['assistant', 'other', 'call'])
    expect(doneRes.pieces[0].text).toBe('Hi there')
    expect(doneRes.pieces[1]).toMatchObject({ name: 'refusal', text: 'Cannot comply' })
    expect(doneRes.pieces[2]).toMatchObject({ name: 'lookup', text: '{\n  "q": "x"\n}' })

    const chatWithEventHeader = [
      'event: chunk',
      'data: {"model":"gpt-5","choices":[{"delta":{"content":"ok"}}]}',
      '',
      'event: chunk',
      'data: {"model":"gpt-5","choices":[],"usage":{"prompt_tokens":12,"completion_tokens":3,"total_tokens":15}}'
    ].join('\n')
    const chatRes = parseDebugBody(chatWithEventHeader, 'response')
    expect(chatRes.params).toContainEqual({ label: 'tokens', value: '12 in / 3 out / 15 total' })
  })

  test('preserves inline Responses call outputs/errors, non-Gemini arrays, URL images in tool_result, thoughtSignature, thinking.effort, and input_file base64', () => {
    const builtinCallResp = JSON.stringify({
      object: 'response',
      model: 'gpt-5',
      output: [
        { type: 'mcp_call', id: 'mc1', name: 'search_docs', arguments: '{"q":"auth"}', output: 'matched 3 docs' },
        {
          type: 'code_interpreter_call',
          id: 'ci1',
          code: 'print(1+1)',
          outputs: [{ type: 'logs', logs: '2' }],
          error: 'timeout'
        }
      ]
    })
    const builtinRes = parseDebugBody(builtinCallResp, 'response')
    expect(builtinRes.pieces.map(p => p.role)).toEqual(['call', 'result', 'call', 'result', 'error'])
    expect(builtinRes.pieces[1]).toMatchObject({ name: 'search_docs', text: 'matched 3 docs' })
    expect(builtinRes.pieces[4]).toMatchObject({ text: 'timeout' })

    const genericArr = parseDebugBody('[{"id":"m1","name":"alpha"}]', 'response')
    expect(genericArr.extraFields.some(f => f.key === 'id' && f.value === 'm1')).toBe(true)

    const primArr = parseDebugBody('[1, 2, 3]', 'response')
    expect(primArr.extraFields).toHaveLength(1)
    expect(primArr.extraFields[0].key).toBe('items')

    const claudeReq = JSON.stringify({
      model: 'claude-sonnet-4',
      thinking: { type: 'adaptive', effort: 'high', extra_flag: true },
      messages: [
        {
          role: 'user',
          content: [
            {
              type: 'tool_result',
              tool_use_id: 'tu1',
              content: [{ type: 'image', source: { type: 'url', url: 'https://example.com/a.png' } }]
            },
            { type: 'input_file', filename: 'spec.pdf', file_data: 'data:application/pdf;base64,JVBERi0xLjQ=' }
          ]
        }
      ]
    })
    const claudeRes = parseDebugBody(claudeReq, 'request')
    expect(claudeRes.params).toContainEqual({ label: 'thinking_effort', value: 'high' })
    expect(claudeRes.extraFields.some(f => f.key === 'thinking.extra_flag')).toBe(true)
    expect(claudeRes.pieces[0]).toMatchObject({ role: 'image', name: 'url', text: 'https://example.com/a.png' })
    expect(claudeRes.pieces[1]).toMatchObject({ role: 'document', name: 'spec.pdf', text: '' })
    expect(claudeRes.pieces[1].size).toBeGreaterThan(0)

    const geminiReq = JSON.stringify({
      model: 'gemini-3-pro',
      request: {
        generationConfig: { maxOutputTokens: 4096, responseSchema: { type: 'OBJECT' }, stopSequences: ['END'] },
        contents: [
          {
            role: 'model',
            parts: [
              { text: '', thoughtSignature: 'CiQ123456' },
              { thought: true, thoughtSignature: 'CiQabcdef' }
            ]
          }
        ]
      }
    })
    const geminiRes = parseDebugBody(geminiReq, 'request')
    expect(geminiRes.pieces.map(p => p.role)).toEqual(['sealed', 'sealed'])
    expect(geminiRes.extraFields.some(f => f.key === 'request.generationConfig.responseSchema')).toBe(true)
    expect(geminiRes.extraFields.some(f => f.key === 'request.generationConfig.stopSequences')).toBe(true)
  })

  test('parses large Gemini SSE and multi-line SSE payloads in linear time', () => {
    const chunks = Array.from(
      { length: 4000 },
      (_, i) => `data: {"response":{"candidates":[{"content":{"parts":[{"text":"chunk-${i} "}]}}]}}`
    ).join('\n\n')
    const t0 = performance.now()
    const res = parseDebugBody(chunks, 'response')
    const elapsed = performance.now() - t0
    expect(res.pieces).toHaveLength(1)
    expect(res.pieces[0].text.startsWith('chunk-0 chunk-1')).toBe(true)
    expect(elapsed).toBeLessThan(1000)

    const multiLineEvent =
      'data: {\n' +
      Array.from({ length: 500 }, (_, i) => `data:   "k${i}": ${i},`).join('\n') +
      '\ndata:   "choices": [{"delta": {"content": "ok"}}]\ndata: }\n\n'
    const t1 = performance.now()
    const multiRes = parseDebugBody(multiLineEvent, 'response')
    expect(multiRes.pieces[0].text).toBe('ok')
    expect(performance.now() - t1).toBeLessThan(500)
  })

  test('does not leak internal _repaired or _sseEvent markers into extraFields or error text', () => {
    const truncatedWSReq =
      '{"type":"session.update","model":"gpt-5"}\n' +
      '{"type":"response.create","model":"gpt-5-codex","input":[{"type":"message","role":"user","content":"hello\n... [truncated]'
    const reqRes = parseDebugBody(truncatedWSReq, 'request')
    expect(reqRes.truncated).toBe(true)
    expect(reqRes.extraFields.some(f => f.key === '_repaired' || f.key === '_sseEvent')).toBe(false)

    const rawErrSSE = 'event: error\ndata: {"reason":"overloaded"\n... [truncated]'
    const errRes = parseDebugBody(rawErrSSE, 'response')
    expect(errRes.pieces[0].role).toBe('error')
    expect(errRes.pieces[0].text).not.toContain('_repaired')
    expect(errRes.pieces[0].text).not.toContain('_sseEvent')
  })
})
