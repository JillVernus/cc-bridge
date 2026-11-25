export interface Param {
  label: string
  value: string
}

export interface Message {
  role: string
  content: string
}

export interface ToolUse {
  name: string
  input: string
}

export interface ParsedResult {
  params: Param[]
  system: string
  messages: Message[]
  tools: string[]
  content: string
  toolUse: ToolUse[]
  truncated?: boolean
}

export function emptyParsedResult(): ParsedResult {
  return {
    params: [],
    system: '',
    messages: [],
    tools: [],
    content: '',
    toolUse: []
  }
}

function isRecord(value: unknown): value is Record<string, unknown> {
  return typeof value === 'object' && value !== null && !Array.isArray(value)
}

const TRUNCATED_SUFFIX_RE = /(?:\r?\n)?\.\.\. \[truncated\]\s*$/
// Allow tab (\x09), LF (\x0A), CR (\x0D); reject other ASCII control bytes indicative of binary/compressed data.
// eslint-disable-next-line no-control-regex
const BINARY_CONTROL_RE = /[\x00-\x08\x0B\x0C\x0E-\x1F]/
const SSE_PREFIX_RE = /^\s*(?:event|data|id|retry):/m
const VALID_JSON_NUMBER_RE = /^-?(?:0|[1-9]\d*)(?:\.\d+)?(?:[eE][+-]?\d+)?$/

function isWhitespace(ch: string): boolean {
  return ch === ' ' || ch === '\t' || ch === '\n' || ch === '\r'
}

function isTokenDelimiter(ch: string): boolean {
  return isWhitespace(ch) || ch === ',' || ch === '}' || ch === ']'
}

function isHexDigit(ch: string): boolean {
  return (ch >= '0' && ch <= '9') || (ch >= 'a' && ch <= 'f') || (ch >= 'A' && ch <= 'F')
}

interface ScannerFrame {
  kind: 'object' | 'array'
  state: 'expectKeyOrEnd' | 'expectKey' | 'expectColon' | 'expectValue' | 'expectValueOrEnd' | 'expectCommaOrEnd'
  lastSafeEnd: number
}

function scanJSONString(
  input: string,
  start: number
): { closed: true; endIdx: number } | { closed: false; safeValueEnd: number } | null {
  const n = input.length
  let j = start + 1
  while (j < n) {
    const ch = input[j]
    if (ch === '"') {
      return { closed: true, endIdx: j }
    }
    if (ch === '\\') {
      if (j + 1 >= n) {
        return { closed: false, safeValueEnd: j }
      }
      const next = input[j + 1]
      if (next === 'u') {
        if (j + 5 >= n) {
          for (let k = j + 2; k < n; k++) {
            if (!isHexDigit(input[k])) {
              return null
            }
          }
          return { closed: false, safeValueEnd: j }
        }
        for (let k = j + 2; k <= j + 5; k++) {
          if (!isHexDigit(input[k])) {
            return null
          }
        }
        j += 6
        continue
      }
      j += 2
      continue
    }
    j++
  }
  return { closed: false, safeValueEnd: n }
}

function closeOpenFrames(prefix: string, stack: ScannerFrame[]): string | null {
  let closing = ''
  for (let i = stack.length - 1; i >= 0; i--) {
    closing += stack[i].kind === 'object' ? '}' : ']'
  }
  const candidate = prefix + closing
  try {
    JSON.parse(candidate)
    return candidate
  } catch {
    return null
  }
}

/**
 * Attempts to repair a truncated JSON object or array by rolling back incomplete
 * trailing keys/entries or closing unclosed string/literal/container delimiters.
 * Returns null if the input cannot be repaired into valid JSON.
 */
export function repairTruncatedJSON(input: string): string | null {
  const trimmed = input.trimStart()
  if (!trimmed.startsWith('{') && !trimmed.startsWith('[')) {
    return null
  }

  const n = trimmed.length
  const stack: ScannerFrame[] = []
  let i = 0
  let rootClosed = false

  while (i < n) {
    while (i < n && isWhitespace(trimmed[i])) {
      i++
    }
    if (i >= n) {
      break
    }

    const ch = trimmed[i]
    if (stack.length === 0) {
      if (rootClosed) {
        return null
      }
      if (ch === '{') {
        stack.push({ kind: 'object', state: 'expectKeyOrEnd', lastSafeEnd: i + 1 })
        i++
        continue
      }
      if (ch === '[') {
        stack.push({ kind: 'array', state: 'expectValueOrEnd', lastSafeEnd: i + 1 })
        i++
        continue
      }
      return null
    }

    const top = stack[stack.length - 1]

    if (top.kind === 'object') {
      if (top.state === 'expectKeyOrEnd' || top.state === 'expectKey') {
        if (ch === '}' && top.state === 'expectKeyOrEnd') {
          stack.pop()
          if (stack.length > 0) {
            const parent = stack[stack.length - 1]
            parent.state = 'expectCommaOrEnd'
            parent.lastSafeEnd = i + 1
          } else {
            rootClosed = true
          }
          i++
          continue
        }
        if (ch === '"') {
          const str = scanJSONString(trimmed, i)
          if (!str) {
            return null
          }
          if (!str.closed) {
            return closeOpenFrames(trimmed.slice(0, top.lastSafeEnd), stack)
          }
          top.state = 'expectColon'
          i = str.endIdx + 1
          continue
        }
        return null
      }

      if (top.state === 'expectColon') {
        if (ch === ':') {
          top.state = 'expectValue'
          i++
          continue
        }
        return null
      }

      if (top.state === 'expectCommaOrEnd') {
        if (ch === ',') {
          top.state = 'expectKey'
          i++
          continue
        }
        if (ch === '}') {
          stack.pop()
          if (stack.length > 0) {
            const parent = stack[stack.length - 1]
            parent.state = 'expectCommaOrEnd'
            parent.lastSafeEnd = i + 1
          } else {
            rootClosed = true
          }
          i++
          continue
        }
        return null
      }
    } else {
      if (top.state === 'expectValueOrEnd' && ch === ']') {
        stack.pop()
        if (stack.length > 0) {
          const parent = stack[stack.length - 1]
          parent.state = 'expectCommaOrEnd'
          parent.lastSafeEnd = i + 1
        } else {
          rootClosed = true
        }
        i++
        continue
      }

      if (top.state === 'expectCommaOrEnd') {
        if (ch === ',') {
          top.state = 'expectValue'
          i++
          continue
        }
        if (ch === ']') {
          stack.pop()
          if (stack.length > 0) {
            const parent = stack[stack.length - 1]
            parent.state = 'expectCommaOrEnd'
            parent.lastSafeEnd = i + 1
          } else {
            rootClosed = true
          }
          i++
          continue
        }
        return null
      }
    }

    // Value position: top is object(expectValue) or array(expectValueOrEnd | expectValue)
    if (ch === '{') {
      top.state = 'expectCommaOrEnd'
      stack.push({ kind: 'object', state: 'expectKeyOrEnd', lastSafeEnd: i + 1 })
      i++
      continue
    }
    if (ch === '[') {
      top.state = 'expectCommaOrEnd'
      stack.push({ kind: 'array', state: 'expectValueOrEnd', lastSafeEnd: i + 1 })
      i++
      continue
    }
    if (ch === '"') {
      const str = scanJSONString(trimmed, i)
      if (!str) {
        return null
      }
      if (!str.closed) {
        const prefix = `${trimmed.slice(0, str.safeValueEnd)}"`
        return closeOpenFrames(prefix, stack)
      }
      top.state = 'expectCommaOrEnd'
      top.lastSafeEnd = str.endIdx + 1
      i = str.endIdx + 1
      continue
    }

    let end = i
    while (end < n && !isTokenDelimiter(trimmed[end])) {
      end++
    }
    const tok = trimmed.slice(i, end)

    if (end < n) {
      if (tok === 'true' || tok === 'false' || tok === 'null' || VALID_JSON_NUMBER_RE.test(tok)) {
        top.state = 'expectCommaOrEnd'
        top.lastSafeEnd = end
        i = end
        continue
      }
      return null
    }

    // Reached EOF mid-primitive token
    if (ch === '-' || (ch >= '0' && ch <= '9')) {
      const cleanedNum = tok.replace(/(?:\.|[eE][+-]?)$/, '')
      if (cleanedNum && VALID_JSON_NUMBER_RE.test(cleanedNum)) {
        return closeOpenFrames(trimmed.slice(0, i) + cleanedNum, stack)
      }
      return closeOpenFrames(trimmed.slice(0, top.lastSafeEnd), stack)
    }

    for (const literal of ['true', 'false', 'null'] as const) {
      if (literal.startsWith(tok)) {
        return closeOpenFrames(trimmed.slice(0, i) + literal, stack)
      }
    }
    return null
  }

  if (stack.length === 0) {
    return null
  }

  const top = stack[stack.length - 1]
  const prefix = top.state === 'expectCommaOrEnd' ? trimmed : trimmed.slice(0, top.lastSafeEnd)
  return closeOpenFrames(prefix, stack)
}

export function parseDebugBody(raw: string, type: 'request' | 'response'): ParsedResult {
  if (!raw) {
    throw new Error('No body data')
  }

  let isTruncated = false
  let cleaned = raw
  if (TRUNCATED_SUFFIX_RE.test(cleaned)) {
    isTruncated = true
    cleaned = cleaned.replace(TRUNCATED_SUFFIX_RE, '')
  }

  if (BINARY_CONTROL_RE.test(cleaned)) {
    throw new Error('Unable to parse body (binary or compressed payload)')
  }

  const trimmed = cleaned.trim()
  if (!trimmed) {
    if (isTruncated) {
      return { ...emptyParsedResult(), truncated: true }
    }
    throw new Error('No body data')
  }

  if (trimmed.startsWith('{') || trimmed.startsWith('[')) {
    try {
      const obj: unknown = JSON.parse(trimmed)
      const parsed = dispatchParsedJSON(obj, type)
      if (parsed) {
        return isTruncated ? { ...parsed, truncated: true } : parsed
      }
    } catch {
      // Fall through to JSONL and truncated JSON repair
    }

    if (trimmed.startsWith('{')) {
      const jsonlParsed = tryParseJSONL(trimmed, type, isTruncated)
      if (jsonlParsed) {
        return jsonlParsed
      }
    }

    const repaired = repairTruncatedJSON(trimmed)
    if (repaired !== null) {
      try {
        const obj: unknown = JSON.parse(repaired)
        const parsed = dispatchParsedJSON(obj, type)
        if (parsed) {
          return { ...parsed, truncated: true }
        }
      } catch {
        // Fall through
      }
    }
  }

  if (SSE_PREFIX_RE.test(cleaned)) {
    const sseParsed = tryParseSSE(cleaned, isTruncated)
    if (sseParsed) {
      return sseParsed
    }
  }

  throw new Error('Unable to parse body')
}

function dispatchParsedJSON(obj: unknown, type: 'request' | 'response'): ParsedResult | null {
  if (type === 'request') {
    if (!isRecord(obj)) return null
    return parseRequest(obj)
  }
  if (Array.isArray(obj)) {
    return parseResponseArray(obj)
  }
  if (isRecord(obj)) {
    return parseResponse(obj)
  }
  return null
}

function tryParseJSONL(trimmed: string, type: 'request' | 'response', isTruncated: boolean): ParsedResult | null {
  const lines = trimmed
    .split(/\r?\n/)
    .map(l => l.trim())
    .filter(Boolean)
  if (lines.length === 0) return null

  const objects: Record<string, unknown>[] = []
  let streamTruncated = false

  for (let i = 0; i < lines.length; i++) {
    const line = lines[i]
    try {
      const parsed: unknown = JSON.parse(line)
      if (!isRecord(parsed)) {
        return null
      }
      objects.push(parsed)
    } catch {
      const isLast = i === lines.length - 1
      if (isLast && objects.length >= 1 && (isTruncated || line.startsWith('{'))) {
        if (line.startsWith('{')) {
          const repairedLine = repairTruncatedJSON(line)
          if (repairedLine) {
            const recovered = tryParseJSONRecord(repairedLine)
            if (recovered) {
              objects.push(recovered)
            }
          }
        }
        streamTruncated = true
        break
      }
      return null
    }
  }

  if (objects.length === 0 || (objects.length === 1 && !streamTruncated)) {
    return null
  }

  const effectiveTruncated = isTruncated || streamTruncated
  if (type === 'request') {
    let selected = objects[objects.length - 1]
    for (let i = objects.length - 1; i >= 0; i--) {
      if (objects[i].type === 'response.create') {
        selected = objects[i]
        break
      }
    }
    const result = parseRequest(selected)
    return effectiveTruncated ? { ...result, truncated: true } : result
  }

  return parseStreamEvents(objects, effectiveTruncated)
}

function tryParseJSONRecord(raw: string): Record<string, unknown> | null {
  try {
    const val: unknown = JSON.parse(raw)
    return isRecord(val) ? val : null
  } catch {
    return null
  }
}

function tryParseSSE(cleaned: string, isTruncated: boolean): ParsedResult | null {
  const events: Record<string, unknown>[] = []
  let sawDone = false
  let lastFlushFailed = false
  let dataBuffer: string[] = []

  const flushBuffer = () => {
    if (dataBuffer.length === 0) return
    const payload = dataBuffer.join('\n').trim()
    dataBuffer = []
    if (!payload) return
    if (payload === '[DONE]') {
      sawDone = true
      lastFlushFailed = false
      return
    }
    const parsed = tryParseJSONRecord(payload)
    if (parsed) {
      events.push(parsed)
      lastFlushFailed = false
    } else {
      if (payload.startsWith('{')) {
        const repaired = repairTruncatedJSON(payload)
        if (repaired) {
          const recovered = tryParseJSONRecord(repaired)
          if (recovered) {
            events.push(recovered)
          }
        }
      }
      lastFlushFailed = true
    }
  }

  const lines = cleaned.split(/\r?\n/)
  for (const rawLine of lines) {
    const trimmedLine = rawLine.trimStart()
    if (trimmedLine === '') {
      flushBuffer()
      continue
    }
    if (trimmedLine.startsWith(':')) {
      continue
    }
    if (trimmedLine.startsWith('data:')) {
      const afterColon = trimmedLine.slice(5)
      const dataPart = afterColon.startsWith(' ') ? afterColon.slice(1) : afterColon
      if (dataBuffer.length > 0) {
        const current = dataBuffer.join('\n').trim()
        if (current === '[DONE]' || tryParseJSONRecord(current) !== null) {
          flushBuffer()
        }
      }
      dataBuffer.push(dataPart)
      continue
    }
    if (trimmedLine.startsWith('event:') && dataBuffer.length > 0) {
      flushBuffer()
    }
  }
  flushBuffer()

  if (events.length === 0 && !sawDone) {
    return null
  }

  return parseStreamEvents(events, isTruncated || lastFlushFailed)
}

function formatUsageTokens(usage: Record<string, unknown>): string {
  const parts: string[] = []
  if (usage.input_tokens != null) parts.push(`${usage.input_tokens} in`)
  if (usage.prompt_tokens != null) parts.push(`${usage.prompt_tokens} in`)
  if (usage.promptTokenCount != null) parts.push(`${usage.promptTokenCount} in`)

  if (usage.output_tokens != null) parts.push(`${usage.output_tokens} out`)
  if (usage.completion_tokens != null) parts.push(`${usage.completion_tokens} out`)
  if (usage.candidatesTokenCount != null) parts.push(`${usage.candidatesTokenCount} out`)
  if (usage.thoughtsTokenCount != null) parts.push(`${usage.thoughtsTokenCount} thoughts`)

  if (usage.total_tokens != null) parts.push(`${usage.total_tokens} total`)
  if (usage.totalTokenCount != null) parts.push(`${usage.totalTokenCount} total`)

  if (usage.cache_creation_input_tokens) parts.push(`${usage.cache_creation_input_tokens} cache_write`)
  if (usage.cache_read_input_tokens) parts.push(`${usage.cache_read_input_tokens} cache`)
  if (usage.cachedContentTokenCount) parts.push(`${usage.cachedContentTokenCount} cache`)

  const inputDetails = isRecord(usage.input_tokens_details) ? usage.input_tokens_details : undefined
  if (inputDetails?.cached_tokens != null) parts.push(`${inputDetails.cached_tokens} cache`)

  const promptDetails = isRecord(usage.prompt_tokens_details) ? usage.prompt_tokens_details : undefined
  if (promptDetails?.cached_tokens != null && inputDetails?.cached_tokens == null) {
    parts.push(`${promptDetails.cached_tokens} cache`)
  }

  return parts.join(' / ')
}

function formatErrorText(errVal: unknown): string {
  if (typeof errVal === 'string') return errVal
  if (isRecord(errVal)) {
    const msg = errVal.message ?? errVal.error ?? errVal.detail
    const code = errVal.code ?? errVal.type
    if (msg != null && code != null) {
      return `${code}: ${String(msg)}`
    }
    if (msg != null) return String(msg)
    return JSON.stringify(errVal, null, 2)
  }
  return String(errVal ?? '')
}

function parseGeminiParts(parts: unknown): { text: string; thinking: string; toolCalls: ToolUse[] } {
  if (!Array.isArray(parts)) {
    return { text: '', thinking: '', toolCalls: [] }
  }
  const textParts: string[] = []
  const thinkingParts: string[] = []
  const toolCalls: ToolUse[] = []

  for (const rawPart of parts) {
    if (!isRecord(rawPart)) continue
    if (typeof rawPart.text === 'string') {
      if (rawPart.thought === true) {
        thinkingParts.push(rawPart.text)
      } else {
        textParts.push(rawPart.text)
      }
      continue
    }
    if (isRecord(rawPart.functionCall)) {
      const fc = rawPart.functionCall
      toolCalls.push({
        name: String(fc.name || 'unknown'),
        input: formatJSONish(fc.args ?? {})
      })
      continue
    }
    if (isRecord(rawPart.functionResponse)) {
      const fr = rawPart.functionResponse
      const name = String(fr.name || 'unknown')
      const resp = formatJSONish(fr.response ?? {})
      textParts.push(`[functionResponse ${name}]\n${resp}`)
      continue
    }
    if (isRecord(rawPart.inlineData) || isRecord(rawPart.fileData)) {
      textParts.push('[media]')
    }
  }

  return {
    text: textParts.join('\n'),
    thinking: thinkingParts.join('\n'),
    toolCalls
  }
}

function extractGeminiContentText(parts: unknown): string {
  const parsed = parseGeminiParts(parts)
  const sections: string[] = []
  if (parsed.thinking) {
    sections.push(`[thinking]\n${parsed.thinking}`)
  }
  if (parsed.text) {
    sections.push(parsed.text)
  }
  for (const tc of parsed.toolCalls) {
    sections.push(`[functionCall] ${tc.name}\n${tc.input}`)
  }
  return sections.filter(Boolean).join('\n')
}

function parseRequest(rawObj: Record<string, unknown>): ParsedResult {
  const obj =
    rawObj.type === 'response.create' && isRecord(rawObj.response) ? { ...rawObj, ...rawObj.response } : rawObj

  const params: Param[] = []
  const messages: Message[] = []
  let system = ''
  const tools: string[] = []

  if (obj.model) params.push({ label: 'model', value: String(obj.model) })
  if (obj.max_output_tokens != null) params.push({ label: 'max_output_tokens', value: String(obj.max_output_tokens) })
  if (obj.max_tokens != null) params.push({ label: 'max_tokens', value: String(obj.max_tokens) })
  if (obj.max_completion_tokens != null) {
    params.push({ label: 'max_completion_tokens', value: String(obj.max_completion_tokens) })
  }
  if (obj.temperature != null) params.push({ label: 'temperature', value: String(obj.temperature) })
  if (obj.top_p != null) params.push({ label: 'top_p', value: String(obj.top_p) })
  if (obj.top_k != null) params.push({ label: 'top_k', value: String(obj.top_k) })
  if (obj.stream != null) params.push({ label: 'stream', value: String(obj.stream) })

  const reasoningObj = isRecord(obj.reasoning) ? obj.reasoning : undefined
  const reasoningEffort = obj.reasoning_effort ?? reasoningObj?.effort
  if (reasoningEffort != null) params.push({ label: 'reasoning_effort', value: String(reasoningEffort) })

  if (isRecord(obj.thinking)) {
    if (obj.thinking.budget_tokens != null) {
      params.push({ label: 'thinking', value: `${obj.thinking.type || 'enabled'} (${obj.thinking.budget_tokens})` })
    } else if (obj.thinking.type != null) {
      params.push({ label: 'thinking', value: String(obj.thinking.type) })
    }
  }
  if (obj.service_tier != null) params.push({ label: 'service_tier', value: String(obj.service_tier) })
  if (obj.speed != null) params.push({ label: 'speed', value: String(obj.speed) })
  if (obj.previous_response_id) params.push({ label: 'previous_response_id', value: String(obj.previous_response_id) })
  if (obj.store != null) params.push({ label: 'store', value: String(obj.store) })

  // Gemini generationConfig
  if (isRecord(obj.generationConfig)) {
    const gc = obj.generationConfig
    if (gc.maxOutputTokens != null) params.push({ label: 'maxOutputTokens', value: String(gc.maxOutputTokens) })
    if (gc.temperature != null) params.push({ label: 'temperature', value: String(gc.temperature) })
    if (gc.topP != null) params.push({ label: 'topP', value: String(gc.topP) })
    if (gc.topK != null) params.push({ label: 'topK', value: String(gc.topK) })
  }

  // Responses API format: instructions as system prompt
  if (typeof obj.instructions === 'string' && obj.instructions.trim()) {
    system = obj.instructions
  }

  // System prompt - Claude format (string or array)
  if (obj.system != null) {
    if (typeof obj.system === 'string') {
      system = obj.system
    } else if (Array.isArray(obj.system)) {
      system = obj.system
        .map(b => {
          if (typeof b === 'string') return b
          if (isRecord(b)) return typeof b.text === 'string' ? b.text : JSON.stringify(b)
          return ''
        })
        .filter(Boolean)
        .join('\n')
    }
  }

  // Gemini systemInstruction / system_instruction
  const sysInstr = isRecord(obj.systemInstruction)
    ? obj.systemInstruction
    : isRecord(obj.system_instruction)
      ? obj.system_instruction
      : undefined
  if (sysInstr && !system) {
    system = extractGeminiContentText(sysInstr.parts)
  }

  // OpenAI / Claude format: messages array
  if (Array.isArray(obj.messages)) {
    for (const msg of obj.messages) {
      if (!isRecord(msg)) continue
      const role = String(msg.role || 'unknown')
      if ((role === 'system' || role === 'developer') && !system) {
        system = extractContent(msg.content)
        continue
      }

      const sections: string[] = []
      const reasoning = msg.reasoning_content ?? msg.reasoning
      if (typeof reasoning === 'string' && reasoning) {
        sections.push(`[thinking]\n${reasoning}`)
      }
      const mainContent = extractContent(msg.content)
      if (mainContent) {
        sections.push(mainContent)
      }
      if (Array.isArray(msg.tool_calls)) {
        for (const tc of msg.tool_calls) {
          if (!isRecord(tc)) continue
          const fn = isRecord(tc.function) ? tc.function : undefined
          const name = String(fn?.name ?? tc.name ?? 'unknown')
          const args = formatJSONish(fn?.arguments ?? tc.arguments ?? {})
          sections.push(`[tool_call] ${name}\n${args}`)
        }
      }

      if (!msg.role && sections.length === 0) {
        continue
      }
      messages.push({ role, content: sections.join('\n') })
    }
  }

  // Responses API / Codeium format: input can be string or item array
  if (obj.input != null) {
    if (typeof obj.input === 'string') {
      messages.push({ role: 'user', content: obj.input })
    } else if (Array.isArray(obj.input)) {
      for (const rawItem of obj.input) {
        if (!isRecord(rawItem)) continue
        const itemType = String(rawItem.type || 'message')
        if (itemType === 'message') {
          const role = String(rawItem.role || 'user')
          const content = extractContent(rawItem.content)
          if (content) messages.push({ role, content })
          continue
        }
        if (itemType === 'reasoning') {
          const summaryText = extractReasoningSummary(rawItem.summary)
          const contentText = extractContent(rawItem.content)
          const body = summaryText || contentText
          if (body) messages.push({ role: 'assistant', content: `[reasoning]\n${body}` })
          continue
        }
        if (itemType === 'function_call' || itemType === 'tool_call' || itemType === 'custom_tool_call') {
          const name = String(rawItem.name || 'unknown')
          const args = formatJSONish(rawItem.arguments ?? rawItem.input ?? {})
          messages.push({ role: 'assistant', content: `[${itemType}] ${name}\n${args}` })
          continue
        }
        if (
          itemType === 'function_call_output' ||
          itemType === 'tool_result' ||
          itemType === 'custom_tool_call_output'
        ) {
          const callID = String(rawItem.call_id || rawItem.tool_use_id || '')
          const output = extractContent(rawItem.output ?? rawItem.content)
          const prefix = callID ? `[${itemType} ${callID}]` : `[${itemType}]`
          messages.push({ role: 'tool', content: output ? `${prefix}\n${output}` : prefix })
          continue
        }
        const content = extractContent(rawItem.content ?? rawItem.text)
        if (content) {
          messages.push({ role: String(rawItem.role || 'user'), content: `[${itemType}]\n${content}` })
        }
      }
    }
  }

  // Gemini format: contents array
  if (Array.isArray(obj.contents)) {
    for (const entry of obj.contents) {
      if (!isRecord(entry)) continue
      const rawRole = String(entry.role || 'user')
      const role = rawRole === 'model' ? 'assistant' : rawRole
      const content = extractGeminiContentText(entry.parts)
      if (content) {
        messages.push({ role, content })
      }
    }
  }

  // Tools (Claude, OpenAI, Responses, Gemini)
  if (Array.isArray(obj.tools)) {
    for (const tool of obj.tools) {
      if (!isRecord(tool)) continue
      if (Array.isArray(tool.functionDeclarations)) {
        for (const decl of tool.functionDeclarations) {
          if (isRecord(decl) && decl.name) {
            tools.push(String(decl.name))
          }
        }
        continue
      }
      const fn = isRecord(tool.function) ? tool.function : undefined
      const name =
        (typeof tool.name === 'string' && tool.name) ||
        (typeof fn?.name === 'string' && fn.name) ||
        (typeof tool.type === 'string' && tool.type) ||
        (tool.googleSearch != null
          ? 'googleSearch'
          : tool.codeExecution != null
            ? 'codeExecution'
            : tool.urlContext != null
              ? 'urlContext'
              : 'unknown')
      tools.push(name)
    }
  }

  return { params, system, messages, tools, content: '', toolUse: [] }
}

function extractReasoningSummary(summary: unknown): string {
  if (typeof summary === 'string') return summary
  if (!Array.isArray(summary)) return ''
  return summary
    .map(part => {
      if (typeof part === 'string') return part
      if (isRecord(part)) return String(part.text || '')
      return ''
    })
    .filter(Boolean)
    .join('\n')
}

function parseResponseArray(items: unknown[]): ParsedResult {
  const validItems = items.filter(isRecord)
  if (validItems.length === 0) {
    return emptyParsedResult()
  }

  let model = ''
  let finishReason = ''
  let lastUsage: Record<string, unknown> | null = null
  const textParts: string[] = []
  const thinkingParts: string[] = []
  const toolUse: ToolUse[] = []

  for (const item of validItems) {
    const resp = isRecord(item.response) ? item.response : item
    if (resp.modelVersion) model = String(resp.modelVersion)
    else if (!model && resp.model) model = String(resp.model)

    if (isRecord(resp.usageMetadata)) lastUsage = resp.usageMetadata
    else if (isRecord(resp.usage)) lastUsage = resp.usage

    if (Array.isArray(resp.candidates)) {
      for (const cand of resp.candidates) {
        if (!isRecord(cand)) continue
        if (cand.finishReason) finishReason = String(cand.finishReason)
        const candContent = isRecord(cand.content) ? cand.content : undefined
        const parsed = parseGeminiParts(candContent?.parts)
        if (parsed.thinking) thinkingParts.push(parsed.thinking)
        if (parsed.text) textParts.push(parsed.text)
        toolUse.push(...parsed.toolCalls)
      }
    } else {
      const single = parseResponse(resp)
      if (single.content) textParts.push(single.content)
      toolUse.push(...single.toolUse)
    }
  }

  const params: Param[] = []
  if (model) params.push({ label: 'model', value: model })
  if (finishReason) params.push({ label: 'finish_reason', value: finishReason })
  if (lastUsage) {
    const formatted = formatUsageTokens(lastUsage)
    if (formatted) params.push({ label: 'tokens', value: formatted })
  }

  const sections: string[] = []
  if (thinkingParts.length) {
    sections.push(`[thinking]\n${thinkingParts.join('')}`)
  }
  if (textParts.length) {
    sections.push(textParts.join(''))
  }

  return {
    params,
    system: '',
    messages: [],
    tools: [],
    content: sections.join('\n\n'),
    toolUse
  }
}

function parseResponse(obj: Record<string, unknown>): ParsedResult {
  const responseObj = isRecord(obj.response) ? obj.response : obj

  const params: Param[] = []
  const contentSections: string[] = []
  const toolUse: ToolUse[] = []

  const model = responseObj.model ?? responseObj.modelVersion ?? responseObj.actual_model
  if (model) params.push({ label: 'model', value: String(model) })
  if (responseObj.status) params.push({ label: 'status', value: String(responseObj.status) })
  if (responseObj.service_tier) params.push({ label: 'service_tier', value: String(responseObj.service_tier) })

  let finishReason =
    responseObj.stop_reason != null
      ? String(responseObj.stop_reason)
      : responseObj.finish_reason != null
        ? String(responseObj.finish_reason)
        : ''

  // Claude format content blocks
  if (Array.isArray(responseObj.content)) {
    const thinkingParts: string[] = []
    const textParts: string[] = []
    for (const block of responseObj.content) {
      if (!isRecord(block)) continue
      if (block.type === 'text') {
        textParts.push(String(block.text || ''))
      } else if (block.type === 'thinking') {
        if (block.thinking) thinkingParts.push(String(block.thinking))
      } else if (block.type === 'redacted_thinking') {
        thinkingParts.push('[redacted_thinking]')
      } else if (block.type === 'tool_use' || block.type === 'server_tool_use') {
        toolUse.push({
          name: String(block.name || 'unknown'),
          input: formatJSONish(block.input ?? {})
        })
      }
    }
    if (thinkingParts.length) contentSections.push(`[thinking]\n${thinkingParts.join('\n')}`)
    if (textParts.length) contentSections.push(textParts.join('\n'))
  }

  // OpenAI format choices
  if (Array.isArray(responseObj.choices)) {
    const thinkingParts: string[] = []
    const textParts: string[] = []
    for (const choice of responseObj.choices) {
      if (!isRecord(choice)) continue
      if (!finishReason && choice.finish_reason) {
        finishReason = String(choice.finish_reason)
      }
      const msg = isRecord(choice.message) ? choice.message : undefined
      if (!msg) continue
      const reasoning = msg.reasoning_content ?? msg.reasoning
      if (typeof reasoning === 'string' && reasoning) {
        thinkingParts.push(reasoning)
      }
      if (msg.content != null) {
        const text = extractContent(msg.content)
        if (text) textParts.push(text)
      }
      if (typeof msg.refusal === 'string' && msg.refusal) {
        textParts.push(`[refusal] ${msg.refusal}`)
      }
      if (Array.isArray(msg.tool_calls)) {
        for (const tc of msg.tool_calls) {
          if (!isRecord(tc)) continue
          const fn = isRecord(tc.function) ? tc.function : undefined
          toolUse.push({
            name: String(fn?.name ?? tc.name ?? 'unknown'),
            input: formatJSONish(fn?.arguments ?? tc.arguments ?? '{}')
          })
        }
      }
    }
    if (thinkingParts.length) contentSections.push(`[thinking]\n${thinkingParts.join('\n')}`)
    if (textParts.length) contentSections.push(textParts.join('\n'))
  }

  // Codex Responses API / Codeium format
  if (Array.isArray(responseObj.output)) {
    const reasoningParts: string[] = []
    const textParts: string[] = []
    for (const item of responseObj.output) {
      if (!isRecord(item)) continue
      const itemType = String(item.type || '')
      if (itemType === 'message') {
        const text = extractContent(item.content)
        if (text) textParts.push(text)
        continue
      }
      if (itemType === 'reasoning') {
        const joined = extractReasoningSummary(item.summary) || extractContent(item.content)
        if (joined) reasoningParts.push(joined)
        continue
      }
      if (itemType === 'function_call' || itemType === 'tool_call' || itemType === 'custom_tool_call') {
        toolUse.push({
          name: String(item.name || 'unknown'),
          input: formatJSONish(item.arguments ?? item.input ?? {})
        })
        continue
      }
      if (itemType === 'function_call_output' || itemType === 'tool_result' || itemType === 'custom_tool_call_output') {
        const output = extractContent(item.output ?? item.content)
        const callID = String(item.call_id || item.tool_use_id || '')
        const prefix = callID ? `[${itemType} ${callID}]` : `[${itemType}]`
        textParts.push(output ? `${prefix}\n${output}` : prefix)
      }
    }
    if (reasoningParts.length) contentSections.push(`[reasoning]\n${reasoningParts.join('\n')}`)
    if (textParts.length) contentSections.push(textParts.join('\n'))
  }

  // Gemini format candidates
  if (Array.isArray(responseObj.candidates)) {
    const thinkingParts: string[] = []
    const textParts: string[] = []
    for (const cand of responseObj.candidates) {
      if (!isRecord(cand)) continue
      if (!finishReason && cand.finishReason) {
        finishReason = String(cand.finishReason)
      }
      const candContent = isRecord(cand.content) ? cand.content : undefined
      const parsed = parseGeminiParts(candContent?.parts)
      if (parsed.thinking) thinkingParts.push(parsed.thinking)
      if (parsed.text) textParts.push(parsed.text)
      toolUse.push(...parsed.toolCalls)
    }
    if (thinkingParts.length) contentSections.push(`[thinking]\n${thinkingParts.join('\n')}`)
    if (textParts.length) contentSections.push(textParts.join('\n'))
  }

  if (finishReason) {
    const label = responseObj.stop_reason != null ? 'stop_reason' : 'finish_reason'
    params.push({ label, value: finishReason })
  }

  const usage = isRecord(responseObj.usage)
    ? responseObj.usage
    : isRecord(responseObj.usageMetadata)
      ? responseObj.usageMetadata
      : undefined
  if (usage) {
    const formatted = formatUsageTokens(usage)
    if (formatted) params.push({ label: 'tokens', value: formatted })
  }

  // Error responses (OpenAI / Claude / Gemini / proxy errors)
  const errObj = responseObj.error ?? obj.error
  if (errObj != null) {
    if (isRecord(errObj)) {
      const code = errObj.code ?? errObj.type ?? errObj.status
      if (code != null) params.push({ label: 'error', value: String(code) })
    }
    if (contentSections.length === 0) {
      contentSections.push(`[error] ${formatErrorText(errObj)}`)
    }
  } else if (typeof responseObj.detail === 'string' && contentSections.length === 0) {
    contentSections.push(`[error] ${responseObj.detail}`)
  }

  return {
    params,
    system: '',
    messages: [],
    tools: [],
    content: contentSections.filter(Boolean).join('\n\n'),
    toolUse
  }
}

function parseStreamEvents(events: Record<string, unknown>[], truncated: boolean): ParsedResult {
  const params: Param[] = []
  const textParts: string[] = []
  const reasoningParts: string[] = []
  const errorParts: string[] = []
  const toolUse: ToolUse[] = []

  let model = ''
  let stopReason = ''
  let stopReasonLabel = 'stop_reason'
  let status = ''
  let usage: Record<string, unknown> | null = null
  let hasCodexTextDelta = false

  // Claude tool_use input JSON fragments by block index
  const toolInputBuffers: Map<number, { name: string; jsonParts: string[] }> = new Map()
  // OpenAI streamed tool_calls accumulated by choiceIndex:toolCallIndex
  const openAIToolCalls: Map<string, { name: string; argParts: string[] }> = new Map()
  // Codex Responses function/custom tool call args by item_id
  const codexToolCalls: Map<string, { name: string; argParts: string[] }> = new Map()
  const finalizedCodexToolItemIDs = new Set<string>()

  for (const evt of events) {
    const evtType = typeof evt.type === 'string' ? evt.type : undefined

    if (!model && evt.model) model = String(evt.model)
    if (!model && evt.modelVersion) model = String(evt.modelVersion)

    // Claude SSE events
    if (evtType === 'content_block_delta') {
      const delta = isRecord(evt.delta) ? evt.delta : undefined
      if (delta?.type === 'text_delta') {
        textParts.push(String(delta.text || ''))
      } else if (delta?.type === 'thinking_delta') {
        reasoningParts.push(String(delta.thinking || ''))
      } else if (delta?.type === 'input_json_delta') {
        const idx = typeof evt.index === 'number' ? evt.index : Number(evt.index ?? 0)
        const buf = toolInputBuffers.get(idx)
        if (buf) buf.jsonParts.push(String(delta.partial_json || ''))
      }
    } else if (evtType === 'content_block_start') {
      const block = isRecord(evt.content_block) ? evt.content_block : undefined
      if (block?.type === 'tool_use' || block?.type === 'server_tool_use') {
        const idx = typeof evt.index === 'number' ? evt.index : Number(evt.index ?? 0)
        toolInputBuffers.set(idx, {
          name: String(block.name || 'unknown'),
          jsonParts: []
        })
      }
    } else if (evtType === 'message_delta') {
      const delta = isRecord(evt.delta) ? evt.delta : undefined
      if (delta?.stop_reason) stopReason = String(delta.stop_reason)
      if (isRecord(evt.usage)) {
        usage = { ...(usage ?? {}), ...evt.usage }
      }
    } else if (evtType === 'message_start') {
      const msg = isRecord(evt.message) ? evt.message : undefined
      if (msg?.model) model = String(msg.model)
      if (isRecord(msg?.usage)) {
        usage = { ...(usage ?? {}), ...msg.usage }
      }
    }

    // Codex Responses SSE / JSONL events
    if (evtType === 'response.created' || evtType === 'response.in_progress') {
      const response = isRecord(evt.response) ? evt.response : undefined
      if (!model && response?.model) model = String(response.model)
    } else if (evtType === 'response.output_text.delta') {
      const deltaText = evt.delta
      if (deltaText != null) {
        hasCodexTextDelta = true
        textParts.push(String(deltaText))
      }
    } else if (evtType === 'response.reasoning_summary_text.delta' || evtType === 'response.reasoning_text.delta') {
      const reasoningText = evt.delta ?? evt.text
      if (reasoningText != null) reasoningParts.push(String(reasoningText))
    } else if (evtType === 'response.output_item.added' || evtType === 'response.output_item.done') {
      const item = isRecord(evt.item) ? evt.item : undefined
      const itemType = String(item?.type || '')
      if (itemType === 'function_call' || itemType === 'tool_call' || itemType === 'custom_tool_call') {
        const itemID = String(item?.id || evt.item_id || '')
        const current = itemID ? codexToolCalls.get(itemID) : undefined
        const name = String(item?.name || current?.name || 'unknown')
        const args = item?.arguments ?? item?.input

        if (evtType === 'response.output_item.done') {
          let input = '{}'
          const argsText = args == null ? '' : typeof args === 'string' ? args : JSON.stringify(args)
          if (argsText.trim() !== '') {
            input = formatJSONish(argsText)
          } else if (current && current.argParts.length) {
            input = formatJSONish(current.argParts.join(''))
          }
          toolUse.push({ name, input })
          if (itemID) finalizedCodexToolItemIDs.add(itemID)
        } else if (itemID) {
          const bucket = current || { name, argParts: [] }
          bucket.name = name
          if (args != null && String(args) !== '') {
            bucket.argParts.push(typeof args === 'string' ? args : JSON.stringify(args))
          }
          codexToolCalls.set(itemID, bucket)
        }
      } else if (itemType === 'message' && evtType === 'response.output_item.done' && !hasCodexTextDelta) {
        const msgText = extractContent(item?.content)
        if (msgText) textParts.push(msgText)
      }
    } else if (
      evtType === 'response.function_call_arguments.delta' ||
      evtType === 'response.function_call_arguments.done' ||
      evtType === 'response.custom_tool_call_input.delta' ||
      evtType === 'response.custom_tool_call_input.done'
    ) {
      const itemID = String(evt.item_id || '')
      if (itemID) {
        const bucket = codexToolCalls.get(itemID) || { name: 'unknown', argParts: [] }
        const isDone = evtType.endsWith('.done')
        const fragment = isDone ? (evt.arguments ?? evt.input) : evt.delta
        if (fragment != null && String(fragment) !== '') {
          if (isDone) {
            bucket.argParts = [typeof fragment === 'string' ? fragment : JSON.stringify(fragment)]
          } else {
            bucket.argParts.push(String(fragment))
          }
        }
        codexToolCalls.set(itemID, bucket)
      }
    } else if (
      evtType === 'response.completed' ||
      evtType === 'response.done' ||
      evtType === 'response.incomplete' ||
      evtType === 'response.failed'
    ) {
      const response = isRecord(evt.response) ? evt.response : undefined
      if (response?.model) model = String(response.model)
      if (response?.status) status = String(response.status)
      if (isRecord(response?.usage)) {
        usage = { ...(usage ?? {}), ...response.usage }
      }
      if (isRecord(response?.error)) {
        errorParts.push(formatErrorText(response.error))
      }
      if (
        Array.isArray(response?.output) &&
        textParts.length === 0 &&
        toolUse.length === 0 &&
        reasoningParts.length === 0
      ) {
        const parsedResponse = parseResponse({ response })
        if (parsedResponse.content) textParts.push(parsedResponse.content)
        if (parsedResponse.toolUse.length) toolUse.push(...parsedResponse.toolUse)
      }
    } else if (evtType === 'error') {
      errorParts.push(formatErrorText(evt.error ?? evt))
    }

    // OpenAI SSE format (choices + optional top-level usage)
    if (Array.isArray(evt.choices)) {
      for (let choiceIdx = 0; choiceIdx < evt.choices.length; choiceIdx++) {
        const choice = evt.choices[choiceIdx]
        if (!isRecord(choice)) continue
        const delta = isRecord(choice.delta) ? choice.delta : undefined
        if (delta) {
          const reasoning = delta.reasoning_content ?? delta.reasoning
          if (typeof reasoning === 'string' && reasoning) {
            reasoningParts.push(reasoning)
          }
          if (typeof delta.content === 'string' && delta.content) {
            textParts.push(delta.content)
          }
          if (Array.isArray(delta.tool_calls)) {
            for (const tc of delta.tool_calls) {
              if (!isRecord(tc)) continue
              const tcIdx = tc.index != null ? String(tc.index) : '0'
              const key = `${choiceIdx}:${tcIdx}`
              const fn = isRecord(tc.function) ? tc.function : undefined
              const bucket = openAIToolCalls.get(key) || { name: 'unknown', argParts: [] }
              const name = fn?.name ?? tc.name
              if (typeof name === 'string' && name) bucket.name = name
              const args = fn?.arguments ?? tc.arguments
              if (typeof args === 'string' && args) bucket.argParts.push(args)
              openAIToolCalls.set(key, bucket)
            }
          }
        }
        if (choice.finish_reason) {
          stopReason = String(choice.finish_reason)
          stopReasonLabel = 'finish_reason'
        }
      }
    }
    if (!evtType && isRecord(evt.usage)) {
      usage = { ...(usage ?? {}), ...evt.usage }
    }

    // Gemini SSE format
    const geminiResp = isRecord(evt.response) && Array.isArray(evt.response.candidates) ? evt.response : evt
    if (Array.isArray(geminiResp.candidates)) {
      if (geminiResp.modelVersion) model = String(geminiResp.modelVersion)
      for (const cand of geminiResp.candidates) {
        if (!isRecord(cand)) continue
        if (cand.finishReason) {
          stopReason = String(cand.finishReason)
          stopReasonLabel = 'finish_reason'
        }
        const candContent = isRecord(cand.content) ? cand.content : undefined
        const parsed = parseGeminiParts(candContent?.parts)
        if (parsed.thinking) reasoningParts.push(parsed.thinking)
        if (parsed.text) textParts.push(parsed.text)
        toolUse.push(...parsed.toolCalls)
      }
    }
    if (isRecord(geminiResp.usageMetadata)) {
      usage = { ...(usage ?? {}), ...geminiResp.usageMetadata }
    }
  }

  // Finalize buffered tool calls
  for (const buf of toolInputBuffers.values()) {
    toolUse.push({ name: buf.name, input: formatJSONish(buf.jsonParts.join('')) })
  }
  for (const bucket of openAIToolCalls.values()) {
    toolUse.push({ name: bucket.name, input: formatJSONish(bucket.argParts.join('')) })
  }
  for (const [itemID, bucket] of codexToolCalls.entries()) {
    if (finalizedCodexToolItemIDs.has(itemID)) continue
    if (!bucket.argParts.length) continue
    toolUse.push({ name: bucket.name, input: formatJSONish(bucket.argParts.join('')) })
  }

  if (model) params.push({ label: 'model', value: model })
  if (status) params.push({ label: 'status', value: status })
  if (stopReason) params.push({ label: stopReasonLabel, value: stopReason })
  if (usage) {
    const formatted = formatUsageTokens(usage)
    if (formatted) params.push({ label: 'tokens', value: formatted })
  }

  const contentSections: string[] = []
  if (reasoningParts.length) {
    contentSections.push(`[reasoning]\n${reasoningParts.join('')}`)
  }
  const mainText = textParts.join('')
  if (mainText) {
    contentSections.push(mainText)
  }
  if (errorParts.length) {
    contentSections.push(`[error] ${errorParts.join('\n')}`)
  }

  const result: ParsedResult = {
    params,
    system: '',
    messages: [],
    tools: [],
    content: contentSections.join('\n\n'),
    toolUse
  }
  if (truncated) {
    result.truncated = true
  }
  return result
}

function extractContent(content: unknown): string {
  if (content == null) return ''
  if (typeof content === 'string') return content
  if (Array.isArray(content)) {
    return content
      .map(rawBlock => {
        if (typeof rawBlock === 'string') return rawBlock
        if (!isRecord(rawBlock)) return ''
        const b = rawBlock
        if (b.type === 'text' || b.type === 'input_text' || b.type === 'output_text') {
          return String(b.text || '')
        }
        if (b.type === 'thinking') {
          return b.thinking ? `[thinking]\n${String(b.thinking)}` : '[thinking]'
        }
        if (b.type === 'redacted_thinking') return '[redacted_thinking]'
        if (b.type === 'refusal') return `[refusal] ${String(b.refusal || '')}`.trim()
        if (b.type === 'image' || b.type === 'image_url' || b.type === 'input_image') return '[image]'
        if (b.type === 'tool_result') {
          const inner = b.content
          if (typeof inner === 'string') return inner
          if (Array.isArray(inner)) {
            return inner
              .map(ib => {
                if (typeof ib === 'string') return ib
                if (!isRecord(ib)) return ''
                return ib.type === 'text' || ib.type === 'input_text' || ib.type === 'output_text'
                  ? String(ib.text || '')
                  : `[${ib.type || 'unknown'}]`
              })
              .filter(Boolean)
              .join('\n')
          }
          return `[tool_result: ${b.tool_use_id ?? ''}]`
        }
        if (b.type === 'tool_use' || b.type === 'server_tool_use') {
          return `[${b.type}: ${b.name ?? 'unknown'}]`
        }
        return `[${b.type || 'unknown'}]`
      })
      .filter(Boolean)
      .join('\n')
  }
  if (isRecord(content)) return JSON.stringify(content, null, 2)
  return String(content)
}

function formatJSONish(value: unknown): string {
  if (typeof value === 'string') {
    const trimmed = value.trim()
    if (!trimmed) return '{}'
    try {
      return JSON.stringify(JSON.parse(trimmed), null, 2)
    } catch {
      return value
    }
  }
  if (value == null) return '{}'
  if (typeof value === 'object') {
    try {
      return JSON.stringify(value, null, 2)
    } catch {
      return String(value)
    }
  }
  return String(value)
}
