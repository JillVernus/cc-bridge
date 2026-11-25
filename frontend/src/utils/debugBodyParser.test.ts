import { describe, expect, test } from 'bun:test'

import { parseDebugBody, repairTruncatedJSON } from './debugBodyParser'

describe('debugBodyParser', () => {
  test('parses OpenAI chat completions SSE without event: lines', () => {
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

    const res = parseDebugBody(sse, 'response')
    expect(res.truncated).toBeUndefined()
    expect(res.params).toContainEqual({ label: 'model', value: 'gpt-5' })
    expect(res.params).toContainEqual({ label: 'finish_reason', value: 'tool_calls' })
    expect(res.params).toContainEqual({ label: 'tokens', value: '100 in / 20 out / 120 total' })
    expect(res.content).toBe('[reasoning]\nthink \n\nHello world')
    expect(res.toolUse).toEqual([{ name: 'read_file', input: '{\n  "path": "a.ts"\n}' }])
  })

  test('parses Gemini ?alt=sse SSE without event: lines', () => {
    const sse = [
      'data: {"candidates":[{"content":{"role":"model","parts":[{"text":"Checking...","thought":true}]}}],"modelVersion":"gemini-2.5-pro"}',
      '',
      'data: {"candidates":[{"content":{"role":"model","parts":[{"text":"Done."},{"functionCall":{"name":"bash","args":{"cmd":"ls"}}}]}}],"usageMetadata":{"promptTokenCount":50,"candidatesTokenCount":12,"thoughtsTokenCount":8,"totalTokenCount":70}}'
    ].join('\n')

    const res = parseDebugBody(sse, 'response')
    expect(res.params).toContainEqual({ label: 'model', value: 'gemini-2.5-pro' })
    expect(res.params).toContainEqual({
      label: 'tokens',
      value: '50 in / 12 out / 8 thoughts / 70 total'
    })
    expect(res.content).toBe('[reasoning]\nChecking...\n\nDone.')
    expect(res.toolUse).toEqual([{ name: 'bash', input: '{\n  "cmd": "ls"\n}' }])
  })

  test('parses Gemini JSON array stream and Gemini request/response JSON', () => {
    const reqBody = JSON.stringify({
      systemInstruction: { parts: [{ text: 'Be concise.' }] },
      generationConfig: { maxOutputTokens: 1024, temperature: 0.2 },
      contents: [
        { role: 'user', parts: [{ text: 'Check weather' }] },
        { role: 'model', parts: [{ functionCall: { name: 'get_weather', args: { city: 'Tokyo' } } }] },
        { role: 'user', parts: [{ functionResponse: { name: 'get_weather', response: { temp: 20 } } }] }
      ],
      tools: [{ functionDeclarations: [{ name: 'get_weather' }] }, { googleSearch: {} }]
    })

    const parsedReq = parseDebugBody(reqBody, 'request')
    expect(parsedReq.system).toBe('Be concise.')
    expect(parsedReq.params).toContainEqual({ label: 'maxOutputTokens', value: '1024' })
    expect(parsedReq.params).toContainEqual({ label: 'temperature', value: '0.2' })
    expect(parsedReq.messages).toHaveLength(3)
    expect(parsedReq.messages[1].role).toBe('assistant')
    expect(parsedReq.messages[1].content).toContain('[functionCall] get_weather')
    expect(parsedReq.messages[2].content).toContain('[functionResponse get_weather]')
    expect(parsedReq.tools).toEqual(['get_weather', 'googleSearch'])

    const streamArray = JSON.stringify([
      { candidates: [{ content: { parts: [{ text: 'Hel' }] } }], modelVersion: 'gemini-2.5-flash' },
      {
        candidates: [{ content: { parts: [{ text: 'lo!' }] }, finishReason: 'STOP' }],
        usageMetadata: { promptTokenCount: 10, candidatesTokenCount: 2, totalTokenCount: 12 },
        modelVersion: 'gemini-2.5-flash'
      }
    ])
    const parsedArr = parseDebugBody(streamArray, 'response')
    expect(parsedArr.params).toContainEqual({ label: 'model', value: 'gemini-2.5-flash' })
    expect(parsedArr.params).toContainEqual({ label: 'finish_reason', value: 'STOP' })
    expect(parsedArr.content).toBe('Hello!')

    const singleResp = JSON.stringify({
      candidates: [{ content: { parts: [{ text: 'Hi' }] }, finishReason: 'STOP' }],
      usageMetadata: { promptTokenCount: 5, candidatesTokenCount: 1, totalTokenCount: 6 },
      modelVersion: 'gemini-2.5-pro'
    })
    const parsedSingle = parseDebugBody(singleResp, 'response')
    expect(parsedSingle.content).toBe('Hi')
    expect(parsedSingle.params).toContainEqual({ label: 'model', value: 'gemini-2.5-pro' })
  })

  test('parses Responses WebSocket JSONL and nested response.create request', () => {
    const wsReq = JSON.stringify({
      type: 'response.create',
      response: {
        model: 'gpt-5-codex',
        instructions: 'Follow rules',
        reasoning: { effort: 'high' },
        input: [{ type: 'message', role: 'user', content: [{ type: 'input_text', text: 'Run tests' }] }],
        tools: [{ type: 'function', name: 'exec_command' }]
      }
    })
    const parsedReq = parseDebugBody(wsReq, 'request')
    expect(parsedReq.params).toContainEqual({ label: 'model', value: 'gpt-5-codex' })
    expect(parsedReq.params).toContainEqual({ label: 'reasoning_effort', value: 'high' })
    expect(parsedReq.system).toBe('Follow rules')
    expect(parsedReq.messages).toEqual([{ role: 'user', content: 'Run tests' }])
    expect(parsedReq.tools).toEqual(['exec_command'])

    const wsResp = [
      '{"type":"response.created","response":{"id":"r1","model":"gpt-5-codex"}}',
      '{"type":"response.reasoning_summary_text.delta","delta":"Thinking"}',
      '{"type":"response.output_text.delta","delta":"All good"}',
      '{"type":"response.output_item.done","item":{"id":"fc1","type":"function_call","name":"exec_command","arguments":"{\\"cmd\\":\\"bun test\\"}"}}',
      '{"type":"response.completed","response":{"id":"r1","model":"gpt-5-codex","status":"completed","usage":{"input_tokens":50,"input_tokens_details":{"cached_tokens":10},"output_tokens":15,"total_tokens":65}}}'
    ].join('\n')

    const parsedResp = parseDebugBody(wsResp, 'response')
    expect(parsedResp.params).toContainEqual({ label: 'model', value: 'gpt-5-codex' })
    expect(parsedResp.params).toContainEqual({ label: 'status', value: 'completed' })
    expect(parsedResp.params).toContainEqual({ label: 'tokens', value: '50 in / 15 out / 65 total / 10 cache' })
    expect(parsedResp.content).toBe('[reasoning]\nThinking\n\nAll good')
    expect(parsedResp.toolUse).toEqual([{ name: 'exec_command', input: '{\n  "cmd": "bun test"\n}' }])
  })

  test('merges Claude SSE message_start and message_delta usage and handles thinking_delta', () => {
    const claudeSSE = [
      'event: message_start',
      'data: {"type":"message_start","message":{"model":"claude-sonnet-4","usage":{"input_tokens":200,"cache_read_input_tokens":150,"output_tokens":1}}}',
      '',
      'event: content_block_delta',
      'data: {"type":"content_block_delta","index":0,"delta":{"type":"thinking_delta","thinking":"Plan "}}',
      '',
      'event: content_block_start',
      'data: {"type":"content_block_start","index":1,"content_block":{"type":"tool_use","name":"Read"}}',
      '',
      'event: content_block_delta',
      'data: {"type":"content_block_delta","index":1,"delta":{"type":"input_json_delta","partial_json":"{\\"file\\":\\"x\\"}"}}',
      '',
      'event: content_block_delta',
      'data: {"type":"content_block_delta","index":2,"delta":{"type":"text_delta","text":"Answer"}}',
      '',
      'event: message_delta',
      'data: {"type":"message_delta","delta":{"stop_reason":"tool_use"},"usage":{"output_tokens":42}}'
    ].join('\n')

    const res = parseDebugBody(claudeSSE, 'response')
    expect(res.params).toContainEqual({ label: 'model', value: 'claude-sonnet-4' })
    expect(res.params).toContainEqual({ label: 'stop_reason', value: 'tool_use' })
    expect(res.params).toContainEqual({ label: 'tokens', value: '200 in / 42 out / 150 cache' })
    expect(res.content).toBe('[reasoning]\nPlan \n\nAnswer')
    expect(res.toolUse).toEqual([{ name: 'Read', input: '{\n  "file": "x"\n}' }])
  })

  test('repairs truncated JSON bodies across edge cases and marks truncated: true', () => {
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

    // Raw byte-cap truncation without trailing marker
    const rawCapped =
      '{"model":"claude-sonnet-4","system":"You are helpful","messages":[{"role":"user","content":"first"},{"role":"assistant","content":"second cut'
    const parsedRawCap = parseDebugBody(rawCapped, 'request')
    expect(parsedRawCap.truncated).toBe(true)
    expect(parsedRawCap.system).toBe('You are helpful')
    expect(parsedRawCap.messages).toEqual([
      { role: 'user', content: 'first' },
      { role: 'assistant', content: 'second cut' }
    ])
  })

  test('parses truncated SSE and truncated JSONL streams', () => {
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
    expect(sseRes.content).toBe('Part 1Part 2cut')

    const singleTruncatedSSE = 'data: {"choices":[{"delta":{"content":"only chunk"}}' + '\n... [truncated]'
    const singleSseRes = parseDebugBody(singleTruncatedSSE, 'response')
    expect(singleSseRes.truncated).toBe(true)
    expect(singleSseRes.content).toBe('only chunk')

    const truncatedJSONL = [
      '{"type":"response.created","response":{"model":"gpt-5"}}',
      '{"type":"response.output_text.delta","delta":"Hello "}',
      '{"type":"response.output_text.delta","delta":"cut'
    ].join('\n')

    const jsonlRes = parseDebugBody(truncatedJSONL, 'response')
    expect(jsonlRes.truncated).toBe(true)
    expect(jsonlRes.content).toBe('Hello cut')
  })

  test('rejects malformed non-truncated JSON syntax and skips empty trailing message shells', () => {
    expect(repairTruncatedJSON('{foo: bar}')).toBeNull()
    expect(repairTruncatedJSON('{"a" "b"}')).toBeNull()
    expect(() => parseDebugBody('{foo: bar}', 'request')).toThrow('Unable to parse body')

    const trailingEmptyMsg = '{"model":"gpt-5","messages":[{"role":"user","content":"hi"},{'
    const parsed = parseDebugBody(trailingEmptyMsg, 'request')
    expect(parsed.truncated).toBe(true)
    expect(parsed.messages).toEqual([{ role: 'user', content: 'hi' }])
  })

  test('parses JSON response whose content literally contains event: and data:', () => {
    const jsonResp = JSON.stringify({
      id: 'msg_1',
      model: 'claude-sonnet-4',
      stop_reason: 'end_turn',
      content: [{ type: 'text', text: 'Example SSE:\nevent: message_start\ndata: {"ok":true}' }]
    })

    const res = parseDebugBody(jsonResp, 'response')
    expect(res.params).toContainEqual({ label: 'model', value: 'claude-sonnet-4' })
    expect(res.content).toContain('event: message_start')
    expect(res.content).toContain('data: {"ok":true}')
  })

  test('survives null entries inside arrays without throwing', () => {
    const reqWithNulls = JSON.stringify({
      model: 'gpt-5',
      messages: [
        null,
        { role: 'assistant', content: null, tool_calls: [null, { function: { name: 'ls', arguments: '{}' } }] }
      ],
      input: [null, { type: 'message', role: 'user', content: [null, { type: 'input_text', text: 'hi' }] }],
      tools: [null, { name: 'ls' }]
    })
    const parsedReq = parseDebugBody(reqWithNulls, 'request')
    expect(parsedReq.messages).toHaveLength(2)
    expect(parsedReq.messages[0].content).toContain('[tool_call] ls')
    expect(parsedReq.messages[1].content).toBe('hi')
    expect(parsedReq.tools).toEqual(['ls'])

    const respWithNulls = JSON.stringify({
      model: 'gpt-5',
      choices: [null, { message: { content: 'ok', tool_calls: [null] }, finish_reason: 'stop' }],
      output: [null]
    })
    const parsedResp = parseDebugBody(respWithNulls, 'response')
    expect(parsedResp.content).toBe('ok')
  })

  test('renders error JSON responses and rejects binary payloads', () => {
    const errJSON = JSON.stringify({
      error: { code: 'invalid_request_error', message: 'Model not found' }
    })
    const errRes = parseDebugBody(errJSON, 'response')
    expect(errRes.params).toContainEqual({ label: 'error', value: 'invalid_request_error' })
    expect(errRes.content).toBe('[error] invalid_request_error: Model not found')

    expect(() => parseDebugBody('\x00\x01\x02binary', 'request')).toThrow('binary or compressed payload')
  })
})
