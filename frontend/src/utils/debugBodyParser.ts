export type DebugProtocol =
  'claude' | 'openai-chat' | 'responses' | 'gemini' | 'antigravity' | 'codeium' | 'error' | 'json'

export type PieceRole =
  | 'system'
  | 'developer'
  | 'user'
  | 'assistant'
  | 'thinking'
  | 'sealed'
  | 'call'
  | 'result'
  | 'image'
  | 'document'
  | 'error'
  | 'other'

export interface Param {
  label: string
  value: string
}

export interface ParsedPiece {
  role: PieceRole
  name?: string
  callId?: string
  text: string
  size?: number
  imageSrc?: string
  tokens: number
  turn?: number
}

export interface ParsedToolDefinition {
  name: string
  tag?: string
  count?: number
  description?: string
  schema: string
  tokens: number
}

export interface ParsedExtraField {
  key: string
  value: string
  tokens: number
}

export interface StreamEventSummary {
  totalEvents: number
  counts: Array<{ type: string; count: number }>
}

export interface ParsedResult {
  protocol: DebugProtocol
  params: Param[]
  systemPieces: ParsedPiece[]
  pieces: ParsedPiece[]
  tools: ParsedToolDefinition[]
  extraFields: ParsedExtraField[]
  streamSummary?: StreamEventSummary
  estimatedTokens: number
  truncated?: boolean
}

export function emptyParsedResult(protocol: DebugProtocol = 'json'): ParsedResult {
  return {
    protocol,
    params: [],
    systemPieces: [],
    pieces: [],
    tools: [],
    extraFields: [],
    estimatedTokens: 0
  }
}

/**
 * Estimates token count using Magpie's heuristic: ~4 ASCII chars per token,
 * ~1 token per non-ASCII code point (e.g. CJK).
 */
export function estimateTokens(text: string): number {
  if (!text) return 0
  let ascii = 0
  let nonAscii = 0
  for (let i = 0; i < text.length; i++) {
    const code = text.charCodeAt(i)
    if (code < 0x80) {
      ascii++
    } else {
      // Skip low surrogate so astral characters count once
      if (code >= 0xd800 && code <= 0xdbff && i + 1 < text.length) {
        i++
      }
      nonAscii++
    }
  }
  return Math.floor((ascii + 3) / 4) + nonAscii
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
const SAFE_IMAGE_MIME_TYPES = new Set(['image/png', 'image/jpeg', 'image/jpg', 'image/gif', 'image/webp'])
const DATA_IMAGE_URL_RE = /^data:(image\/(?:png|jpeg|jpg|gif|webp));base64,([A-Za-z0-9+/=\s]+)$/i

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
 * Returns null if the input is malformed mid-stream or cannot be repaired.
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
          if (!str) return null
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

    // Value position: object(expectValue) or array(expectValueOrEnd | expectValue)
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
      if (!str) return null
      if (!str.closed) {
        return closeOpenFrames(`${trimmed.slice(0, str.safeValueEnd)}"`, stack)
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

    // EOF mid-primitive token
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

function makePiece(
  role: PieceRole,
  text: string,
  extra?: Partial<Omit<ParsedPiece, 'role' | 'text' | 'tokens'>> & { tokens?: number }
): ParsedPiece {
  const tokens = extra?.tokens ?? (role === 'sealed' ? Math.floor(((extra?.size ?? 0) * 3) / 16) : estimateTokens(text))
  const piece: ParsedPiece = { role, text, tokens }
  if (extra?.name) piece.name = extra.name
  if (extra?.callId) piece.callId = extra.callId
  if (extra?.size != null) piece.size = extra.size
  if (extra?.imageSrc) piece.imageSrc = extra.imageSrc
  if (extra?.turn != null) piece.turn = extra.turn
  return piece
}

function estimateBase64Bytes(data: string): number {
  const clean = data.replace(/\s+/g, '')
  const padding = clean.endsWith('==') ? 2 : clean.endsWith('=') ? 1 : 0
  return Math.max(0, Math.floor((clean.length * 3) / 4) - padding)
}

function makeImagePieceFromBase64(
  mimeRaw: string | undefined,
  dataRaw: string | undefined,
  turn?: number
): ParsedPiece {
  const mime = (mimeRaw || '').trim().toLowerCase()
  const data = typeof dataRaw === 'string' ? dataRaw.trim() : ''
  const size = data ? estimateBase64Bytes(data) : undefined
  if (mime && SAFE_IMAGE_MIME_TYPES.has(mime) && data) {
    return makePiece('image', '', {
      name: mime,
      size,
      imageSrc: `data:${mime};base64,${data}`,
      tokens: 1600,
      turn
    })
  }
  const role: PieceRole = mime.startsWith('image/') ? 'image' : 'document'
  return makePiece(role, '', {
    name: mime || role,
    size,
    tokens: 1600,
    turn
  })
}

function makeImagePieceFromURL(urlVal: unknown, turn?: number): ParsedPiece {
  const url =
    typeof urlVal === 'string'
      ? urlVal.trim()
      : isRecord(urlVal) && typeof urlVal.url === 'string'
        ? urlVal.url.trim()
        : ''
  if (!url) {
    return makePiece('image', '', { tokens: 1600, turn })
  }
  const match = DATA_IMAGE_URL_RE.exec(url)
  if (match) {
    const mime = match[1].toLowerCase()
    const b64 = match[2].replace(/\s+/g, '')
    return makePiece('image', '', {
      name: mime,
      size: estimateBase64Bytes(b64),
      imageSrc: `data:${mime};base64,${b64}`,
      tokens: 1600,
      turn
    })
  }
  // Never load remote URLs into <img>; show URL as text safely.
  return makePiece('image', url, { name: 'url', tokens: 1600, turn })
}

function finalizeResult(result: ParsedResult, truncated?: boolean): ParsedResult {
  let total = 0
  for (const p of result.systemPieces) total += p.tokens
  for (const p of result.pieces) total += p.tokens
  for (const t of result.tools) total += t.tokens
  result.estimatedTokens = total
  if (truncated) {
    result.truncated = true
  }
  return result
}

function collectExtraFields(source: Record<string, unknown>, consumed: Set<string>, prefix = ''): ParsedExtraField[] {
  const extras: ParsedExtraField[] = []
  for (const [k, v] of Object.entries(source)) {
    if (consumed.has(k) || v === undefined || v === null) continue
    const formatted = typeof v === 'string' ? v : formatJSONish(v)
    if (!formatted) continue
    const fullKey = prefix ? `${prefix}.${k}` : k
    extras.push({
      key: fullKey,
      value: formatted,
      tokens: estimateTokens(formatted)
    })
  }
  return extras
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
        return finalizeResult(parsed, isTruncated)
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
          return finalizeResult(parsed, true)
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

function tryParseJSONRecord(raw: string): Record<string, unknown> | null {
  try {
    const val: unknown = JSON.parse(raw)
    return isRecord(val) ? val : null
  } catch {
    return null
  }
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
            if (recovered && Object.keys(recovered).length > 0) {
              objects.push({ ...recovered, _repaired: true })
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
    return finalizeResult(parseRequest(stripInternalEventFields(selected)), effectiveTruncated)
  }

  return parseStreamEvents(objects, effectiveTruncated)
}

function tryParseSSE(cleaned: string, isTruncated: boolean): ParsedResult | null {
  const events: Record<string, unknown>[] = []
  let sawDone = false
  let lastFlushFailed = false
  let dataBuffer: string[] = []
  let currentEventName = ''

  const flushBuffer = (preParsed?: Record<string, unknown> | null) => {
    if (dataBuffer.length === 0) return
    const eventHint = currentEventName
    if (preParsed) {
      dataBuffer = []
      currentEventName = ''
      if (!preParsed.type && eventHint) {
        events.push({ ...preParsed, _sseEvent: eventHint })
      } else {
        events.push(preParsed)
      }
      lastFlushFailed = false
      return
    }
    const payload = dataBuffer.length === 1 ? dataBuffer[0].trim() : dataBuffer.join('\n').trim()
    dataBuffer = []
    currentEventName = ''
    if (!payload) return
    if (payload === '[DONE]') {
      sawDone = true
      lastFlushFailed = false
      return
    }
    const parsed = tryParseJSONRecord(payload)
    if (parsed) {
      if (!parsed.type && eventHint) {
        events.push({ ...parsed, _sseEvent: eventHint })
      } else {
        events.push(parsed)
      }
      lastFlushFailed = false
    } else {
      if (payload.startsWith('{')) {
        const repaired = repairTruncatedJSON(payload)
        if (repaired) {
          const recovered = tryParseJSONRecord(repaired)
          if (recovered && Object.keys(recovered).length > 0) {
            const tagged: Record<string, unknown> = { ...recovered, _repaired: true }
            if (!tagged.type && eventHint) {
              tagged._sseEvent = eventHint
            }
            events.push(tagged)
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
      // Only check eager flush for single-line self-contained payloads (avoids O(K^2) on multi-line JSON)
      if (dataBuffer.length === 1) {
        const first = dataBuffer[0].trim()
        if (first === '[DONE]') {
          flushBuffer()
        } else if (first.startsWith('{') && first.endsWith('}')) {
          const preParsed = tryParseJSONRecord(first)
          if (preParsed) {
            flushBuffer(preParsed)
          }
        }
      }
      dataBuffer.push(dataPart)
      continue
    }
    if (trimmedLine.startsWith('event:')) {
      if (dataBuffer.length > 0) {
        flushBuffer()
      }
      currentEventName = trimmedLine.slice(6).trim()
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
  const input = usage.input_tokens ?? usage.prompt_tokens ?? usage.promptTokenCount
  const output = usage.output_tokens ?? usage.completion_tokens ?? usage.candidatesTokenCount
  const thoughts =
    usage.thoughtsTokenCount ??
    (isRecord(usage.output_tokens_details) ? usage.output_tokens_details.reasoning_tokens : undefined) ??
    (isRecord(usage.completion_tokens_details) ? usage.completion_tokens_details.reasoning_tokens : undefined)
  const total = usage.total_tokens ?? usage.totalTokenCount
  const cacheWrite =
    usage.cache_creation_input_tokens ??
    (isRecord(usage.input_tokens_details) ? usage.input_tokens_details.cache_write_tokens : undefined) ??
    (isRecord(usage.prompt_tokens_details) ? usage.prompt_tokens_details.cache_write_tokens : undefined)
  const cacheRead =
    usage.cache_read_input_tokens ??
    usage.cachedContentTokenCount ??
    (isRecord(usage.input_tokens_details) ? usage.input_tokens_details.cached_tokens : undefined) ??
    (isRecord(usage.prompt_tokens_details) ? usage.prompt_tokens_details.cached_tokens : undefined)

  if (input != null) parts.push(`${input} in`)
  if (output != null) parts.push(`${output} out`)
  if (thoughts != null && Number(thoughts) > 0) parts.push(`${thoughts} thoughts`)
  if (total != null) parts.push(`${total} total`)
  if (cacheWrite != null && Number(cacheWrite) > 0) parts.push(`${cacheWrite} cache_write`)
  if (cacheRead != null && Number(cacheRead) > 0) parts.push(`${cacheRead} cache`)

  return parts.join(' / ')
}

function formatErrorText(errVal: unknown): string {
  if (typeof errVal === 'string') return errVal
  if (isRecord(errVal)) {
    const msg = errVal.message ?? errVal.error ?? errVal.detail
    const code = errVal.code ?? errVal.type ?? errVal.status
    if (msg != null && code != null) {
      return `${String(code)}: ${String(msg)}`
    }
    if (msg != null) return String(msg)
    return JSON.stringify(errVal, null, 2)
  }
  return String(errVal ?? '')
}

function pushUniqueParam(params: Param[], label: string, value: unknown): void {
  if (value == null || value === '') return
  const strVal = String(value)
  if (params.some(p => p.label === label && p.value === strVal)) return
  params.push({ label, value: strVal })
}

// --- Tool definitions extraction (Claude, OpenAI, Responses namespaces, Gemini) ---

function extractResponsesTool(rawTool: unknown, out: ParsedToolDefinition[]): void {
  if (!isRecord(rawTool)) return
  const toolType = typeof rawTool.type === 'string' ? rawTool.type : ''
  const fn = isRecord(rawTool.function) ? rawTool.function : undefined
  const rawName =
    (typeof rawTool.name === 'string' && rawTool.name) || (typeof fn?.name === 'string' && fn.name) || toolType

  // Namespace tools (Codex / OpenAI Responses: functions unwrapped, MCP grouped or expanded)
  if (toolType === 'namespace' || Array.isArray(rawTool.tools)) {
    const nested = Array.isArray(rawTool.tools) ? rawTool.tools : []
    if (rawName === 'functions' || !rawName) {
      for (const child of nested) {
        extractResponsesTool(child, out)
      }
      return
    }
    let tag = 'namespace'
    let displayName = rawName
    if (displayName.startsWith('mcp__')) {
      tag = 'mcp'
      const rest = displayName.slice(5)
      displayName = rest.split('__')[0].replace(/_+$/, '') || displayName
    }
    const schema = formatJSONish(rawTool)
    out.push({
      name: displayName,
      tag,
      count: nested.length || undefined,
      description: typeof rawTool.description === 'string' ? rawTool.description : undefined,
      schema,
      tokens: estimateTokens(schema)
    })
    return
  }

  // Gemini tool containers
  if (Array.isArray(rawTool.functionDeclarations)) {
    for (const decl of rawTool.functionDeclarations) {
      if (!isRecord(decl)) continue
      const name = typeof decl.name === 'string' && decl.name ? decl.name : 'unknown'
      const schema = formatJSONish(decl)
      out.push({
        name,
        tag: 'function',
        description: typeof decl.description === 'string' ? decl.description : undefined,
        schema,
        tokens: estimateTokens(schema)
      })
    }
    return
  }

  if (!rawName) {
    for (const builtinKey of [
      'googleSearch',
      'googleSearchRetrieval',
      'codeExecution',
      'urlContext',
      'enterpriseWebSearch'
    ]) {
      if (rawTool[builtinKey] != null) {
        const schema = formatJSONish(rawTool)
        out.push({ name: builtinKey, tag: 'builtin', schema, tokens: estimateTokens(schema) })
        return
      }
    }
  }

  const name = rawName || 'unknown'
  let tag: string | undefined
  if (name.startsWith('mcp__')) {
    tag = 'mcp'
  } else if (toolType && toolType !== 'function' && toolType !== 'custom') {
    tag = toolType
  }
  const description =
    (typeof rawTool.description === 'string' && rawTool.description) ||
    (typeof fn?.description === 'string' && fn.description) ||
    undefined
  const schema = formatJSONish(rawTool)
  out.push({
    name,
    tag,
    description,
    schema,
    tokens: estimateTokens(schema)
  })
}

// --- Gemini / Antigravity parts parser ---

function parseGeminiPartsToPieces(
  parts: unknown,
  defaultRole: PieceRole,
  callNames: Map<string, string>,
  out: ParsedPiece[],
  turn?: number
): void {
  if (!Array.isArray(parts)) return
  for (const rawPart of parts) {
    if (!isRecord(rawPart)) continue

    if (typeof rawPart.text === 'string' && rawPart.text !== '') {
      if (rawPart.thought === true) {
        out.push(makePiece('thinking', rawPart.text, { turn }))
      } else {
        out.push(makePiece(defaultRole, rawPart.text, { turn }))
      }
      continue
    }

    if (isRecord(rawPart.functionCall)) {
      const fc = rawPart.functionCall
      const name = String(fc.name || 'unknown')
      const callId = typeof fc.id === 'string' && fc.id ? fc.id : undefined
      callNames.set(callId ?? `name:${name}`, name)
      out.push(makePiece('call', formatJSONish(fc.args ?? {}), { name, callId, turn }))
      continue
    }

    if (isRecord(rawPart.functionResponse)) {
      const fr = rawPart.functionResponse
      const callId = typeof fr.id === 'string' && fr.id ? fr.id : undefined
      const name = String(fr.name || (callId ? callNames.get(callId) : '') || 'tool')
      out.push(makePiece('result', formatJSONish(fr.response ?? {}), { name, callId, turn }))
      continue
    }

    const inlineData = isRecord(rawPart.inlineData)
      ? rawPart.inlineData
      : isRecord(rawPart.inline_data)
        ? rawPart.inline_data
        : undefined
    if (inlineData) {
      const mime = typeof inlineData.mimeType === 'string' ? inlineData.mimeType : String(inlineData.mime_type || '')
      const data = typeof inlineData.data === 'string' ? inlineData.data : undefined
      out.push(makeImagePieceFromBase64(mime, data, turn))
      continue
    }

    const fileData = isRecord(rawPart.fileData)
      ? rawPart.fileData
      : isRecord(rawPart.file_data)
        ? rawPart.file_data
        : undefined
    if (fileData) {
      const mime = typeof fileData.mimeType === 'string' ? fileData.mimeType : String(fileData.mime_type || 'file')
      const uri = typeof fileData.fileUri === 'string' ? fileData.fileUri : String(fileData.file_uri || '')
      out.push(makePiece('document', uri || formatJSONish(fileData), { name: mime, turn }))
      continue
    }

    if (isRecord(rawPart.executableCode)) {
      const lang = typeof rawPart.executableCode.language === 'string' ? rawPart.executableCode.language : 'code'
      const code =
        typeof rawPart.executableCode.code === 'string'
          ? rawPart.executableCode.code
          : formatJSONish(rawPart.executableCode)
      out.push(makePiece('call', code, { name: `executableCode (${lang})`, turn }))
      continue
    }

    if (isRecord(rawPart.codeExecutionResult)) {
      const outcome =
        typeof rawPart.codeExecutionResult.outcome === 'string' ? rawPart.codeExecutionResult.outcome : 'result'
      const output =
        typeof rawPart.codeExecutionResult.output === 'string'
          ? rawPart.codeExecutionResult.output
          : formatJSONish(rawPart.codeExecutionResult)
      out.push(makePiece('result', output, { name: `codeExecution (${outcome})`, turn }))
      continue
    }

    if (typeof rawPart.thoughtSignature === 'string') {
      out.push(makePiece('sealed', '', { name: 'thoughtSignature', size: rawPart.thoughtSignature.length, turn }))
      continue
    }

    if (typeof rawPart.text === 'string' && rawPart.text === '') {
      continue
    }

    out.push(makePiece('other', formatJSONish(rawPart), { name: 'part', turn }))
  }
}

// --- Claude / OpenAI message content blocks parser ---

function parseImageBlockToPiece(rawBlock: Record<string, unknown>, turn?: number): ParsedPiece | null {
  const blockType = typeof rawBlock.type === 'string' ? rawBlock.type : ''
  if (blockType === 'image') {
    if (isRecord(rawBlock.source)) {
      const src = rawBlock.source
      if (src.type === 'base64') {
        return makeImagePieceFromBase64(
          typeof src.media_type === 'string' ? src.media_type : undefined,
          typeof src.data === 'string' ? src.data : undefined,
          turn
        )
      }
      if (typeof src.url === 'string') {
        return makeImagePieceFromURL(src.url, turn)
      }
      return makePiece('image', formatJSONish(src), { name: String(src.type || 'image'), turn })
    }
    return makePiece('image', '', { turn })
  }
  if (blockType === 'image_url' || blockType === 'input_image') {
    return makeImagePieceFromURL(rawBlock.image_url ?? rawBlock.url, turn)
  }
  return null
}

function parseDataUrlOrBase64Size(raw: string): { mime?: string; size: number } {
  const trimmed = raw.trim()
  const match = /^data:([^;,\s]+);base64,([A-Za-z0-9+/=\s]+)$/i.exec(trimmed)
  if (match) {
    return { mime: match[1].toLowerCase(), size: estimateBase64Bytes(match[2]) }
  }
  return { size: estimateBase64Bytes(trimmed) }
}

function parseContentBlocksToPieces(
  content: unknown,
  defaultRole: PieceRole,
  callNames: Map<string, string>,
  out: ParsedPiece[],
  turn?: number
): void {
  if (content == null) return
  if (typeof content === 'string') {
    if (content) out.push(makePiece(defaultRole, content, { turn }))
    return
  }
  if (!Array.isArray(content)) {
    out.push(makePiece(defaultRole, formatJSONish(content), { turn }))
    return
  }

  for (const rawBlock of content) {
    if (typeof rawBlock === 'string') {
      if (rawBlock) out.push(makePiece(defaultRole, rawBlock, { turn }))
      continue
    }
    if (!isRecord(rawBlock)) continue
    const blockType = typeof rawBlock.type === 'string' ? rawBlock.type : ''

    if (blockType === 'text' || blockType === 'input_text' || blockType === 'output_text') {
      const text = typeof rawBlock.text === 'string' ? rawBlock.text : ''
      if (text) out.push(makePiece(defaultRole, text, { turn }))
      continue
    }

    if (blockType === 'thinking') {
      const text =
        typeof rawBlock.thinking === 'string'
          ? rawBlock.thinking
          : typeof rawBlock.text === 'string'
            ? rawBlock.text
            : ''
      if (text) out.push(makePiece('thinking', text, { turn }))
      continue
    }

    if (blockType === 'redacted_thinking') {
      const size = typeof rawBlock.data === 'string' ? rawBlock.data.length : 0
      out.push(makePiece('sealed', '', { name: 'redacted_thinking', size, turn }))
      continue
    }

    if (blockType === 'refusal') {
      const text = typeof rawBlock.refusal === 'string' ? rawBlock.refusal : formatJSONish(rawBlock)
      out.push(makePiece('other', text, { name: 'refusal', turn }))
      continue
    }

    if (blockType === 'tool_use' || blockType === 'server_tool_use' || blockType === 'mcp_tool_use') {
      const name = String(rawBlock.name || blockType)
      const callId = typeof rawBlock.id === 'string' && rawBlock.id ? rawBlock.id : undefined
      if (callId) callNames.set(callId, name)
      out.push(makePiece('call', formatJSONish(rawBlock.input ?? {}), { name, callId, turn }))
      continue
    }

    if (
      blockType === 'tool_result' ||
      blockType === 'web_search_tool_result' ||
      blockType === 'web_fetch_tool_result' ||
      blockType === 'mcp_tool_result'
    ) {
      const callId = typeof rawBlock.tool_use_id === 'string' && rawBlock.tool_use_id ? rawBlock.tool_use_id : undefined
      const name = (callId ? callNames.get(callId) : undefined) || (blockType !== 'tool_result' ? blockType : 'tool')
      const inner = rawBlock.content
      if (typeof inner === 'string') {
        out.push(makePiece('result', inner, { name, callId, turn }))
      } else if (Array.isArray(inner)) {
        const textChunks: string[] = []
        for (const sub of inner) {
          if (typeof sub === 'string') {
            textChunks.push(sub)
            continue
          }
          if (!isRecord(sub)) continue
          const imgPiece = parseImageBlockToPiece(sub, turn)
          if (imgPiece) {
            if (textChunks.length) {
              out.push(makePiece('result', textChunks.join('\n'), { name, callId, turn }))
              textChunks.length = 0
            }
            out.push(imgPiece)
          } else if (sub.type === 'text' || sub.type === 'input_text' || sub.type === 'output_text') {
            textChunks.push(String(sub.text || ''))
          } else {
            textChunks.push(formatJSONish(sub))
          }
        }
        if (textChunks.length || inner.length === 0) {
          out.push(makePiece('result', textChunks.join('\n'), { name, callId, turn }))
        }
      } else if (inner != null) {
        out.push(makePiece('result', formatJSONish(inner), { name, callId, turn }))
      } else {
        out.push(makePiece('result', '', { name, callId, turn }))
      }
      continue
    }

    const imagePiece = parseImageBlockToPiece(rawBlock, turn)
    if (imagePiece) {
      out.push(imagePiece)
      continue
    }

    if (blockType === 'document' || blockType === 'input_file' || blockType === 'file') {
      const src = isRecord(rawBlock.source) ? rawBlock.source : undefined
      const fileName =
        (typeof rawBlock.filename === 'string' && rawBlock.filename) ||
        (typeof rawBlock.title === 'string' && rawBlock.title) ||
        (typeof src?.media_type === 'string' && src.media_type) ||
        ''
      if (src?.type === 'base64' && typeof src.data === 'string') {
        out.push(makePiece('document', '', { name: fileName || blockType, size: estimateBase64Bytes(src.data), turn }))
      } else if (typeof rawBlock.file_data === 'string' && rawBlock.file_data.trim()) {
        const parsedFile = parseDataUrlOrBase64Size(rawBlock.file_data)
        out.push(
          makePiece('document', '', {
            name: fileName || parsedFile.mime || blockType,
            size: parsedFile.size,
            turn
          })
        )
      } else if (typeof rawBlock.file_url === 'string' && rawBlock.file_url) {
        out.push(makePiece('document', rawBlock.file_url, { name: fileName || blockType, turn }))
      } else if (typeof rawBlock.file_id === 'string' && rawBlock.file_id) {
        out.push(makePiece('document', rawBlock.file_id, { name: fileName || blockType, turn }))
      } else {
        out.push(makePiece('document', formatJSONish(src ?? rawBlock), { name: fileName || blockType, turn }))
      }
      continue
    }

    out.push(makePiece('other', formatJSONish(rawBlock), { name: blockType || 'block', turn }))
  }
}

// --- Unified Responses API item parser (used for BOTH request `input` and response `output`!) ---

function parseResponsesItemToPieces(
  rawItem: unknown,
  callNames: Map<string, string>,
  systemPieces: ParsedPiece[],
  pieces: ParsedPiece[],
  tools: ParsedToolDefinition[],
  turnState: { turn: number },
  isRequest: boolean
): void {
  if (!isRecord(rawItem)) return
  const itemType = typeof rawItem.type === 'string' && rawItem.type ? rawItem.type : rawItem.role ? 'message' : ''

  if (itemType === 'additional_tools') {
    if (Array.isArray(rawItem.tools)) {
      for (const t of rawItem.tools) {
        extractResponsesTool(t, tools)
      }
    }
    return
  }

  if (itemType === 'message') {
    const roleRaw = String(rawItem.role || (isRequest ? 'user' : 'assistant'))
    if (isRequest && (roleRaw === 'system' || roleRaw === 'developer')) {
      const pieceRole: PieceRole = roleRaw === 'developer' ? 'developer' : 'system'
      parseContentBlocksToPieces(rawItem.content, pieceRole, callNames, systemPieces)
      return
    }
    if (isRequest && roleRaw === 'user') {
      turnState.turn++
    }
    const pieceRole: PieceRole =
      roleRaw === 'user' ? 'user' : roleRaw === 'assistant' ? 'assistant' : roleRaw === 'tool' ? 'result' : 'other'
    parseContentBlocksToPieces(
      rawItem.content,
      pieceRole,
      callNames,
      pieces,
      isRequest ? turnState.turn || 1 : undefined
    )
    return
  }

  if (itemType === 'reasoning') {
    const textParts: string[] = []
    if (Array.isArray(rawItem.summary)) {
      for (const s of rawItem.summary) {
        if (typeof s === 'string' && s) textParts.push(s)
        else if (isRecord(s) && typeof s.text === 'string' && s.text) textParts.push(s.text)
      }
    } else if (typeof rawItem.summary === 'string' && rawItem.summary) {
      textParts.push(rawItem.summary)
    }
    if (Array.isArray(rawItem.content)) {
      for (const c of rawItem.content) {
        if (typeof c === 'string' && c) textParts.push(c)
        else if (isRecord(c) && typeof c.text === 'string' && c.text) textParts.push(c.text)
      }
    } else if (typeof rawItem.content === 'string' && rawItem.content) {
      textParts.push(rawItem.content)
    }

    const encrypted = typeof rawItem.encrypted_content === 'string' ? rawItem.encrypted_content : ''
    const summaryText = textParts.join('\n\n')
    const turn = isRequest ? turnState.turn || 1 : undefined

    if (summaryText) {
      pieces.push(
        makePiece('thinking', summaryText, {
          size: encrypted ? encrypted.length : undefined,
          turn
        })
      )
    } else if (encrypted) {
      pieces.push(makePiece('sealed', '', { name: 'reasoning', size: encrypted.length, turn }))
    }
    return
  }

  // All tool / action call item types (generalized: any `*_call` or `tool_use`)
  if (
    itemType === 'function_call' ||
    itemType === 'tool_call' ||
    itemType === 'custom_tool_call' ||
    itemType === 'local_shell_call' ||
    itemType === 'shell_call' ||
    itemType === 'apply_patch_call' ||
    itemType === 'web_search_call' ||
    itemType === 'file_search_call' ||
    itemType === 'code_interpreter_call' ||
    itemType === 'computer_call' ||
    itemType === 'mcp_call' ||
    itemType === 'image_generation_call' ||
    itemType === 'tool_search_call' ||
    itemType.endsWith('_call')
  ) {
    const callId =
      (typeof rawItem.call_id === 'string' && rawItem.call_id) ||
      (typeof rawItem.id === 'string' && rawItem.id) ||
      undefined
    const name =
      (typeof rawItem.name === 'string' && rawItem.name) ||
      (typeof rawItem.server_label === 'string' && rawItem.server_label ? `${rawItem.server_label}` : '') ||
      itemType
    if (callId) callNames.set(callId, name)

    const payload =
      rawItem.arguments ??
      rawItem.input ??
      rawItem.action ??
      rawItem.operation ??
      rawItem.command ??
      rawItem.code ??
      rawItem.queries ??
      rawItem.query ??
      rawItem
    const turn = isRequest ? turnState.turn || 1 : undefined
    pieces.push(
      makePiece('call', formatJSONish(payload), {
        name,
        callId,
        turn
      })
    )
    // Built-in Responses items (mcp_call, code_interpreter_call, file_search_call, etc.)
    // can carry execution outputs and errors inline alongside the call input.
    const inlineOutput = rawItem.output ?? rawItem.outputs ?? rawItem.results
    if (inlineOutput != null) {
      const outText = typeof inlineOutput === 'string' ? inlineOutput : formatJSONish(inlineOutput)
      if (outText) {
        pieces.push(makePiece('result', outText, { name, callId, turn }))
      }
    }
    if (rawItem.error != null) {
      pieces.push(makePiece('error', formatErrorText(rawItem.error), { name, callId, turn }))
    }
    return
  }

  // All tool / action output item types (generalized: any `*_output` or `tool_result`)
  if (
    itemType === 'function_call_output' ||
    itemType === 'tool_result' ||
    itemType === 'custom_tool_call_output' ||
    itemType === 'local_shell_call_output' ||
    itemType === 'shell_call_output' ||
    itemType === 'apply_patch_call_output' ||
    itemType === 'computer_call_output' ||
    itemType === 'mcp_call_output' ||
    itemType === 'tool_search_output' ||
    itemType.endsWith('_output')
  ) {
    if (itemType === 'tool_search_output' && Array.isArray(rawItem.tools)) {
      for (const t of rawItem.tools) {
        extractResponsesTool(t, tools)
      }
    }
    const callId =
      (typeof rawItem.call_id === 'string' && rawItem.call_id) ||
      (typeof rawItem.tool_use_id === 'string' && rawItem.tool_use_id) ||
      undefined
    const name =
      (callId ? callNames.get(callId) : undefined) || (typeof rawItem.name === 'string' && rawItem.name) || itemType
    const turn = isRequest ? turnState.turn || 1 : undefined
    const outputVal = rawItem.output ?? rawItem.content ?? rawItem.result
    if (typeof outputVal === 'string') {
      pieces.push(makePiece('result', outputVal, { name, callId, turn }))
    } else if (Array.isArray(outputVal)) {
      const innerPieces: ParsedPiece[] = []
      parseContentBlocksToPieces(outputVal, 'result', callNames, innerPieces, turn)
      if (innerPieces.length > 0) {
        for (const p of innerPieces) {
          if (p.role === 'result') {
            p.name = p.name || name
            p.callId = p.callId || callId
          }
          pieces.push(p)
        }
      } else {
        pieces.push(makePiece('result', formatJSONish(outputVal), { name, callId, turn }))
      }
    } else if (outputVal != null) {
      pieces.push(makePiece('result', formatJSONish(outputVal), { name, callId, turn }))
    } else {
      pieces.push(makePiece('result', '', { name, callId, turn }))
    }
    return
  }

  if (itemType === 'compaction' || itemType === 'compaction_summary') {
    const rawStr = formatJSONish(rawItem)
    pieces.push(
      makePiece('sealed', typeof rawItem.summary === 'string' ? rawItem.summary : '', {
        name: itemType,
        size: rawStr.length,
        turn: isRequest ? turnState.turn || 1 : undefined
      })
    )
    return
  }

  // Never silently drop unknown items!
  pieces.push(
    makePiece('other', formatJSONish(rawItem), {
      name: itemType || 'item',
      turn: isRequest ? turnState.turn || 1 : undefined
    })
  )
}

// --- Request Parser ---

function detectRequestProtocol(
  rawObj: Record<string, unknown>,
  unwrapped: Record<string, unknown>,
  isAntigravityEnvelope: boolean
): DebugProtocol {
  if (typeof unwrapped.format === 'string' && unwrapped.format.toLowerCase().includes('codeium')) {
    return 'codeium'
  }
  if (isAntigravityEnvelope) return 'antigravity'
  if (
    Array.isArray(unwrapped.contents) ||
    isRecord(unwrapped.systemInstruction) ||
    isRecord(unwrapped.system_instruction) ||
    isRecord(unwrapped.generationConfig) ||
    isRecord(unwrapped.generation_config)
  ) {
    return 'gemini'
  }
  if (
    rawObj.type === 'response.create' ||
    unwrapped.input !== undefined ||
    unwrapped.instructions !== undefined ||
    unwrapped.previous_response_id !== undefined ||
    unwrapped.max_output_tokens !== undefined
  ) {
    return 'responses'
  }
  if (unwrapped.system !== undefined || isRecord(unwrapped.thinking) || unwrapped.anthropic_version !== undefined) {
    return 'claude'
  }
  if (Array.isArray(unwrapped.messages)) {
    const hasAnthropicBlock = unwrapped.messages.some(
      m =>
        isRecord(m) &&
        Array.isArray(m.content) &&
        m.content.some(b => isRecord(b) && (b.type === 'tool_use' || b.type === 'tool_result' || b.type === 'thinking'))
    )
    return hasAnthropicBlock ? 'claude' : 'openai-chat'
  }
  return 'json'
}

function isGeminiRequestEnvelope(obj: Record<string, unknown>): boolean {
  if (!isRecord(obj.request)) return false
  const inner = obj.request
  return (
    Array.isArray(inner.contents) ||
    isRecord(inner.systemInstruction) ||
    isRecord(inner.system_instruction) ||
    isRecord(inner.generationConfig) ||
    isRecord(inner.generation_config) ||
    Array.isArray(inner.tools) ||
    Array.isArray(inner.messages) ||
    inner.input !== undefined ||
    obj.project !== undefined
  )
}

function parseRequest(rawObj: Record<string, unknown>): ParsedResult {
  const outerConsumed = new Set<string>()
  const innerConsumed = new Set<string>()

  let innerObj: Record<string, unknown> | null = null
  let innerPrefix = ''
  let isAntigravityEnvelope = false

  if (rawObj.type === 'response.create' && isRecord(rawObj.response)) {
    outerConsumed.add('type')
    outerConsumed.add('response')
    innerObj = rawObj.response
    innerPrefix = 'response'
  } else if (isGeminiRequestEnvelope(rawObj)) {
    outerConsumed.add('request')
    innerObj = rawObj.request as Record<string, unknown>
    innerPrefix = 'request'
    isAntigravityEnvelope = true
  }

  const obj: Record<string, unknown> = innerObj ? { ...rawObj, ...innerObj } : rawObj
  const markConsumed = (key: string) => {
    if (key in rawObj) outerConsumed.add(key)
    if (innerObj && key in innerObj) innerConsumed.add(key)
  }

  const protocol = detectRequestProtocol(rawObj, obj, isAntigravityEnvelope)
  const params: Param[] = []
  const systemPieces: ParsedPiece[] = []
  const pieces: ParsedPiece[] = []
  const tools: ParsedToolDefinition[] = []
  const callNames = new Map<string, string>()

  // Standard params
  const paramKeys: Array<[string, string]> = [
    ['model', 'model'],
    ['max_output_tokens', 'max_output_tokens'],
    ['max_tokens', 'max_tokens'],
    ['max_completion_tokens', 'max_completion_tokens'],
    ['temperature', 'temperature'],
    ['top_p', 'top_p'],
    ['top_k', 'top_k'],
    ['stream', 'stream'],
    ['service_tier', 'service_tier'],
    ['speed', 'speed'],
    ['previous_response_id', 'previous_response_id'],
    ['store', 'store']
  ]
  for (const [key, label] of paramKeys) {
    if (obj[key] != null) {
      pushUniqueParam(params, label, obj[key])
      markConsumed(key)
    }
  }

  if (rawObj.project != null) {
    pushUniqueParam(params, 'project', rawObj.project)
    outerConsumed.add('project')
  }

  const nestedExtras: ParsedExtraField[] = []
  const prefixFor = (key: string) => (innerPrefix && innerObj && key in innerObj ? `${innerPrefix}.${key}` : key)

  if (obj.reasoning_effort != null) {
    pushUniqueParam(params, 'reasoning_effort', obj.reasoning_effort)
    markConsumed('reasoning_effort')
  }
  if (isRecord(obj.reasoning)) {
    const reasoningConsumed = new Set<string>()
    if (obj.reasoning.effort != null) {
      pushUniqueParam(params, 'reasoning_effort', obj.reasoning.effort)
      reasoningConsumed.add('effort')
    }
    if (obj.reasoning.summary != null) {
      pushUniqueParam(params, 'reasoning_summary', obj.reasoning.summary)
      reasoningConsumed.add('summary')
    }
    nestedExtras.push(...collectExtraFields(obj.reasoning, reasoningConsumed, prefixFor('reasoning')))
    markConsumed('reasoning')
  }
  if (isRecord(obj.thinking)) {
    const thinkingConsumed = new Set<string>()
    if (obj.thinking.budget_tokens != null) {
      pushUniqueParam(params, 'thinking', `${obj.thinking.type || 'enabled'} (${obj.thinking.budget_tokens})`)
      thinkingConsumed.add('type')
      thinkingConsumed.add('budget_tokens')
    } else if (obj.thinking.type != null) {
      pushUniqueParam(params, 'thinking', obj.thinking.type)
      thinkingConsumed.add('type')
    }
    if (obj.thinking.effort != null) {
      pushUniqueParam(params, 'thinking_effort', obj.thinking.effort)
      thinkingConsumed.add('effort')
    }
    nestedExtras.push(...collectExtraFields(obj.thinking, thinkingConsumed, prefixFor('thinking')))
    markConsumed('thinking')
  }

  // Gemini / Antigravity generationConfig / generation_config
  const genCfgKey = isRecord(obj.generationConfig)
    ? 'generationConfig'
    : isRecord(obj.generation_config)
      ? 'generation_config'
      : ''
  if (genCfgKey) {
    const gc = obj[genCfgKey] as Record<string, unknown>
    const gcConsumed = new Set<string>([
      'maxOutputTokens',
      'max_output_tokens',
      'temperature',
      'topP',
      'top_p',
      'topK',
      'top_k',
      'responseMimeType',
      'response_mime_type',
      'thinkingConfig',
      'thinking_config'
    ])
    pushUniqueParam(params, 'maxOutputTokens', gc.maxOutputTokens ?? gc.max_output_tokens)
    pushUniqueParam(params, 'temperature', gc.temperature)
    pushUniqueParam(params, 'topP', gc.topP ?? gc.top_p)
    pushUniqueParam(params, 'topK', gc.topK ?? gc.top_k)
    pushUniqueParam(params, 'responseMimeType', gc.responseMimeType ?? gc.response_mime_type)
    const thinkingCfgKey = isRecord(gc.thinkingConfig)
      ? 'thinkingConfig'
      : isRecord(gc.thinking_config)
        ? 'thinking_config'
        : ''
    if (thinkingCfgKey) {
      const thinkingCfg = gc[thinkingCfgKey] as Record<string, unknown>
      const tcConsumed = new Set<string>(['thinkingLevel', 'thinking_level', 'thinkingBudget', 'thinking_budget'])
      if (thinkingCfg.thinkingLevel != null || thinkingCfg.thinking_level != null) {
        pushUniqueParam(params, 'thinking_level', thinkingCfg.thinkingLevel ?? thinkingCfg.thinking_level)
      }
      if (thinkingCfg.thinkingBudget != null || thinkingCfg.thinking_budget != null) {
        pushUniqueParam(params, 'thinking_budget', thinkingCfg.thinkingBudget ?? thinkingCfg.thinking_budget)
      }
      nestedExtras.push(...collectExtraFields(thinkingCfg, tcConsumed, `${prefixFor(genCfgKey)}.${thinkingCfgKey}`))
    }
    nestedExtras.push(...collectExtraFields(gc, gcConsumed, prefixFor(genCfgKey)))
    markConsumed(genCfgKey)
  }

  // System prompt: Responses `instructions`
  if (typeof obj.instructions === 'string') {
    if (obj.instructions.trim()) {
      systemPieces.push(makePiece('system', obj.instructions))
    }
    markConsumed('instructions')
  }

  // System prompt: Claude / Codeium `system`
  if (obj.system != null) {
    parseContentBlocksToPieces(obj.system, 'system', callNames, systemPieces)
    markConsumed('system')
  }

  // System prompt: Gemini / Antigravity `systemInstruction` / `system_instruction`
  const sysInstrKey =
    obj.systemInstruction != null ? 'systemInstruction' : obj.system_instruction != null ? 'system_instruction' : ''
  if (sysInstrKey) {
    const sysVal = obj[sysInstrKey]
    if (typeof sysVal === 'string') {
      if (sysVal) systemPieces.push(makePiece('system', sysVal))
    } else if (isRecord(sysVal)) {
      parseGeminiPartsToPieces(sysVal.parts, 'system', callNames, systemPieces)
    }
    markConsumed(sysInstrKey)
  }

  // Tools
  if (Array.isArray(obj.tools)) {
    for (const tool of obj.tools) {
      extractResponsesTool(tool, tools)
    }
    markConsumed('tools')
  }

  // OpenAI / Claude `messages`
  if (Array.isArray(obj.messages)) {
    let turn = 0
    for (const msg of obj.messages) {
      if (!isRecord(msg)) continue
      const hasRole = typeof msg.role === 'string' && msg.role.trim() !== ''
      const roleRaw = hasRole ? String(msg.role) : 'unknown'

      if (roleRaw === 'system' || roleRaw === 'developer') {
        const pieceRole: PieceRole = roleRaw === 'developer' ? 'developer' : 'system'
        parseContentBlocksToPieces(msg.content, pieceRole, callNames, systemPieces)
        continue
      }

      if (roleRaw === 'user') {
        turn++
      }
      const curTurn = turn || 1

      if (roleRaw === 'tool') {
        const callId = typeof msg.tool_call_id === 'string' && msg.tool_call_id ? msg.tool_call_id : undefined
        const name = (callId ? callNames.get(callId) : undefined) || (typeof msg.name === 'string' ? msg.name : 'tool')
        const before = pieces.length
        parseContentBlocksToPieces(msg.content, 'result', callNames, pieces, curTurn)
        for (let idx = before; idx < pieces.length; idx++) {
          if (pieces[idx].role === 'result') {
            pieces[idx].name = pieces[idx].name || name
            pieces[idx].callId = pieces[idx].callId || callId
          }
        }
        if (pieces.length === before) {
          pieces.push(makePiece('result', '', { name, callId, turn: curTurn }))
        }
        continue
      }

      const beforeCount = pieces.length
      const reasoning = msg.reasoning_content ?? msg.reasoning
      if (typeof reasoning === 'string' && reasoning) {
        pieces.push(makePiece('thinking', reasoning, { turn: curTurn }))
      }

      const pieceRole: PieceRole = roleRaw === 'user' ? 'user' : roleRaw === 'assistant' ? 'assistant' : 'other'
      parseContentBlocksToPieces(msg.content, pieceRole, callNames, pieces, curTurn)

      if (typeof msg.refusal === 'string' && msg.refusal) {
        pieces.push(makePiece('other', msg.refusal, { name: 'refusal', turn: curTurn }))
      }

      if (Array.isArray(msg.tool_calls)) {
        for (const tc of msg.tool_calls) {
          if (!isRecord(tc)) continue
          const fn = isRecord(tc.function) ? tc.function : undefined
          const name = String(fn?.name ?? tc.name ?? 'unknown')
          const callId = typeof tc.id === 'string' && tc.id ? tc.id : undefined
          if (callId) callNames.set(callId, name)
          pieces.push(
            makePiece('call', formatJSONish(fn?.arguments ?? tc.arguments ?? {}), { name, callId, turn: curTurn })
          )
        }
      }

      // Skip trailing empty `{}` produced when truncating right after opening `{` in messages
      if (!hasRole && pieces.length === beforeCount) {
        continue
      }
    }
    markConsumed('messages')
  }

  // Responses API / Codeium / Embeddings `input`
  if (obj.input != null) {
    if (typeof obj.input === 'string') {
      pieces.push(makePiece('user', obj.input, { turn: 1 }))
    } else if (Array.isArray(obj.input)) {
      const turnState = { turn: 0 }
      for (const rawItem of obj.input) {
        if (typeof rawItem === 'string') {
          turnState.turn++
          pieces.push(makePiece('user', rawItem, { turn: turnState.turn }))
          continue
        }
        parseResponsesItemToPieces(rawItem, callNames, systemPieces, pieces, tools, turnState, true)
      }
    } else {
      pieces.push(makePiece('user', formatJSONish(obj.input), { turn: 1 }))
    }
    markConsumed('input')
  }

  // Gemini / Antigravity `contents`
  if (Array.isArray(obj.contents)) {
    let turn = 0
    for (const entry of obj.contents) {
      if (!isRecord(entry)) continue
      const roleRaw = String(entry.role || 'user')
      if (roleRaw !== 'model' && roleRaw !== 'assistant') {
        turn++
      }
      const curTurn = turn || 1
      const defaultRole: PieceRole = roleRaw === 'model' || roleRaw === 'assistant' ? 'assistant' : 'user'
      parseGeminiPartsToPieces(entry.parts, defaultRole, callNames, pieces, curTurn)
    }
    markConsumed('contents')
  }

  // Legacy completions `prompt`
  if (obj.prompt != null && pieces.length === 0) {
    if (typeof obj.prompt === 'string') {
      pieces.push(makePiece('user', obj.prompt, { turn: 1 }))
    } else if (Array.isArray(obj.prompt)) {
      for (const p of obj.prompt) {
        pieces.push(makePiece('user', typeof p === 'string' ? p : formatJSONish(p), { turn: 1 }))
      }
    } else {
      pieces.push(makePiece('user', formatJSONish(obj.prompt), { turn: 1 }))
    }
    markConsumed('prompt')
  }

  // Remaining unconsumed fields -> extraFields (zero data loss!)
  const extraFields: ParsedExtraField[] = [
    ...nestedExtras,
    ...collectExtraFields(rawObj, outerConsumed),
    ...(innerObj ? collectExtraFields(innerObj, innerConsumed, innerPrefix) : [])
  ]

  return finalizeResult({
    protocol,
    params,
    systemPieces,
    pieces,
    tools,
    extraFields,
    estimatedTokens: 0
  })
}

// --- Response Parser (single JSON object, JSON array, SSE, JSONL) ---

function detectResponseProtocol(rawObj: Record<string, unknown>, responseObj: Record<string, unknown>): DebugProtocol {
  if (typeof responseObj.format === 'string' && responseObj.format.toLowerCase().includes('codeium')) {
    return 'codeium'
  }
  if (
    Array.isArray(responseObj.candidates) ||
    isRecord(responseObj.usageMetadata) ||
    isRecord(responseObj.cpaUsageMetadata)
  ) {
    return isRecord(rawObj.response) ? 'antigravity' : 'gemini'
  }
  if (Array.isArray(responseObj.output) || responseObj.object === 'response') {
    return 'responses'
  }
  if (Array.isArray(responseObj.choices)) {
    return 'openai-chat'
  }
  if (Array.isArray(responseObj.content) || responseObj.type === 'message') {
    return 'claude'
  }
  if (responseObj.error != null || rawObj.error != null || typeof responseObj.detail === 'string') {
    return 'error'
  }
  return 'json'
}

function parseResponse(rawObj: Record<string, unknown>): ParsedResult {
  const outerConsumed = new Set<string>()
  const innerConsumed = new Set<string>()
  let responseObj = rawObj
  let hasEnvelope = false

  if (isRecord(rawObj.response)) {
    responseObj = rawObj.response
    outerConsumed.add('response')
    hasEnvelope = true
  }

  const markConsumed = (key: string) => {
    if (hasEnvelope) {
      if (key in responseObj) innerConsumed.add(key)
      if (key in rawObj && key !== 'response') outerConsumed.add(key)
    } else if (key in rawObj) {
      outerConsumed.add(key)
    }
  }

  const protocol = detectResponseProtocol(rawObj, responseObj)
  const params: Param[] = []
  const pieces: ParsedPiece[] = []
  const tools: ParsedToolDefinition[] = []
  const callNames = new Map<string, string>()

  const model = responseObj.model ?? responseObj.modelVersion ?? responseObj.actual_model ?? rawObj.model
  if (model != null) {
    pushUniqueParam(params, 'model', model)
    markConsumed('model')
    markConsumed('modelVersion')
    markConsumed('actual_model')
  }
  if (responseObj.status != null) {
    pushUniqueParam(params, 'status', responseObj.status)
    markConsumed('status')
  }
  if (responseObj.service_tier != null) {
    pushUniqueParam(params, 'service_tier', responseObj.service_tier)
    markConsumed('service_tier')
  }

  let finishReason = ''
  let finishLabel = 'finish_reason'
  if (responseObj.stop_reason != null) {
    finishReason = String(responseObj.stop_reason)
    finishLabel = 'stop_reason'
    markConsumed('stop_reason')
  } else if (responseObj.finish_reason != null) {
    finishReason = String(responseObj.finish_reason)
    markConsumed('finish_reason')
  }

  // Claude content blocks
  if (Array.isArray(responseObj.content)) {
    parseContentBlocksToPieces(responseObj.content, 'assistant', callNames, pieces)
    markConsumed('content')
  }

  // OpenAI choices
  if (Array.isArray(responseObj.choices)) {
    for (const choice of responseObj.choices) {
      if (!isRecord(choice)) continue
      if (!finishReason && choice.finish_reason) {
        finishReason = String(choice.finish_reason)
      }
      const msg = isRecord(choice.message) ? choice.message : undefined
      if (msg) {
        const reasoning = msg.reasoning_content ?? msg.reasoning
        if (typeof reasoning === 'string' && reasoning) {
          pieces.push(makePiece('thinking', reasoning))
        }
        parseContentBlocksToPieces(msg.content, 'assistant', callNames, pieces)
        if (typeof msg.refusal === 'string' && msg.refusal) {
          pieces.push(makePiece('other', msg.refusal, { name: 'refusal' }))
        }
        if (Array.isArray(msg.tool_calls)) {
          for (const tc of msg.tool_calls) {
            if (!isRecord(tc)) continue
            const fn = isRecord(tc.function) ? tc.function : undefined
            const name = String(fn?.name ?? tc.name ?? 'unknown')
            const callId = typeof tc.id === 'string' && tc.id ? tc.id : undefined
            if (callId) callNames.set(callId, name)
            pieces.push(makePiece('call', formatJSONish(fn?.arguments ?? tc.arguments ?? '{}'), { name, callId }))
          }
        }
      } else if (typeof choice.text === 'string' && choice.text) {
        pieces.push(makePiece('assistant', choice.text))
      }
    }
    markConsumed('choices')
  }

  // Responses API / Codeium output items
  if (Array.isArray(responseObj.output)) {
    const systemStub: ParsedPiece[] = []
    const turnState = { turn: 0 }
    for (const item of responseObj.output) {
      parseResponsesItemToPieces(item, callNames, systemStub, pieces, tools, turnState, false)
    }
    markConsumed('output')
  }

  // Gemini / Antigravity candidates
  if (Array.isArray(responseObj.candidates)) {
    for (const cand of responseObj.candidates) {
      if (!isRecord(cand)) continue
      if (!finishReason && cand.finishReason) {
        finishReason = String(cand.finishReason)
      }
      const candContent = isRecord(cand.content) ? cand.content : undefined
      parseGeminiPartsToPieces(candContent?.parts, 'assistant', callNames, pieces)
    }
    markConsumed('candidates')
  }

  if (finishReason) {
    pushUniqueParam(params, finishLabel, finishReason)
  }

  const usageObj = isRecord(responseObj.usage)
    ? responseObj.usage
    : isRecord(responseObj.usageMetadata)
      ? responseObj.usageMetadata
      : isRecord(responseObj.cpaUsageMetadata)
        ? responseObj.cpaUsageMetadata
        : undefined
  if (usageObj) {
    const formatted = formatUsageTokens(usageObj)
    if (formatted) pushUniqueParam(params, 'tokens', formatted)
    markConsumed('usage')
    markConsumed('usageMetadata')
    markConsumed('cpaUsageMetadata')
  }

  // Error responses
  const errObj = responseObj.error ?? rawObj.error
  if (errObj != null) {
    if (isRecord(errObj)) {
      const code = errObj.code ?? errObj.type ?? errObj.status
      if (code != null) pushUniqueParam(params, 'error', code)
    }
    pieces.push(makePiece('error', formatErrorText(errObj)))
    markConsumed('error')
  } else if (typeof responseObj.detail === 'string' && pieces.length === 0) {
    pieces.push(makePiece('error', responseObj.detail))
    markConsumed('detail')
  }

  const extraFields: ParsedExtraField[] = [
    ...collectExtraFields(rawObj, outerConsumed),
    ...(hasEnvelope ? collectExtraFields(responseObj, innerConsumed, 'response') : [])
  ]

  return finalizeResult({
    protocol,
    params,
    systemPieces: [],
    pieces,
    tools,
    extraFields,
    estimatedTokens: 0
  })
}

function mergeAdjacentTextPieces(rawPieces: ParsedPiece[]): ParsedPiece[] {
  const groups: Array<{ piece: ParsedPiece; chunks?: string[] }> = []
  for (const piece of rawPieces) {
    const prev = groups[groups.length - 1]
    if (
      prev &&
      prev.piece.role === piece.role &&
      (piece.role === 'assistant' || piece.role === 'thinking') &&
      !prev.piece.name &&
      !piece.name &&
      prev.piece.size == null &&
      piece.size == null
    ) {
      if (!prev.chunks) {
        prev.chunks = [prev.piece.text]
      }
      prev.chunks.push(piece.text)
    } else {
      groups.push({ piece: { ...piece } })
    }
  }
  return groups.map(g => {
    if (!g.chunks) return g.piece
    const joined = g.chunks.join('')
    return { ...g.piece, text: joined, tokens: estimateTokens(joined) }
  })
}

function parseResponseArray(items: unknown[]): ParsedResult {
  if (items.length === 0) {
    return emptyParsedResult('json')
  }

  const validItems = items.filter(isRecord)
  if (validItems.length === 0) {
    const formatted = formatJSONish(items)
    return finalizeResult({
      protocol: 'json',
      params: [],
      systemPieces: [],
      pieces: [],
      tools: [],
      extraFields: formatted ? [{ key: 'items', value: formatted, tokens: estimateTokens(formatted) }] : [],
      estimatedTokens: 0
    })
  }

  let protocol: DebugProtocol = 'json'
  let model = ''
  let finishReason = ''
  let lastUsage: Record<string, unknown> | null = null
  const params: Param[] = []
  const rawPieces: ParsedPiece[] = []
  const tools: ParsedToolDefinition[] = []
  const extraFields: ParsedExtraField[] = []
  const callNames = new Map<string, string>()

  for (let i = 0; i < validItems.length; i++) {
    const item = validItems[i]
    const resp = isRecord(item.response) ? item.response : item
    if (Array.isArray(resp.candidates) || isRecord(resp.usageMetadata) || isRecord(resp.cpaUsageMetadata)) {
      protocol = isRecord(item.response) ? 'antigravity' : 'gemini'
    }
    if (resp.modelVersion) model = String(resp.modelVersion)
    else if (!model && resp.model) model = String(resp.model)

    if (isRecord(resp.usageMetadata)) lastUsage = resp.usageMetadata
    else if (isRecord(resp.cpaUsageMetadata)) lastUsage = resp.cpaUsageMetadata
    else if (isRecord(resp.usage)) lastUsage = resp.usage

    if (Array.isArray(resp.candidates)) {
      for (const cand of resp.candidates) {
        if (!isRecord(cand)) continue
        if (cand.finishReason) finishReason = String(cand.finishReason)
        const candContent = isRecord(cand.content) ? cand.content : undefined
        parseGeminiPartsToPieces(candContent?.parts, 'assistant', callNames, rawPieces)
      }
    } else {
      const single = parseResponse(item)
      if (protocol === 'json' && single.protocol !== 'json') protocol = single.protocol
      for (const p of single.params) pushUniqueParam(params, p.label, p.value)
      rawPieces.push(...single.pieces)
      tools.push(...single.tools)
      const prefix = validItems.length > 1 ? `[${i}].` : ''
      for (const f of single.extraFields) {
        extraFields.push({ ...f, key: `${prefix}${f.key}` })
      }
    }
  }

  if (model) pushUniqueParam(params, 'model', model)
  if (finishReason) pushUniqueParam(params, 'finish_reason', finishReason)
  if (lastUsage) {
    const formatted = formatUsageTokens(lastUsage)
    if (formatted) pushUniqueParam(params, 'tokens', formatted)
  }

  if (rawPieces.length === 0 && params.length === 0 && extraFields.length === 0) {
    const formatted = formatJSONish(items)
    if (formatted) {
      extraFields.push({ key: 'items', value: formatted, tokens: estimateTokens(formatted) })
    }
  }

  return finalizeResult({
    protocol,
    params,
    systemPieces: [],
    pieces: mergeAdjacentTextPieces(rawPieces),
    tools,
    extraFields,
    estimatedTokens: 0
  })
}

// --- Unified Stream Event Reducer (Claude SSE, OpenAI Chat SSE, Responses SSE/JSONL, Gemini/Antigravity SSE) ---

interface ClaudeBlockAccumulator {
  role: PieceRole
  name?: string
  callId?: string
  parts: string[]
  size?: number
}

function responsesEventItemKey(evt: Record<string, unknown>, item?: Record<string, unknown>): string {
  if (item && typeof item.id === 'string' && item.id) return item.id
  if (typeof evt.item_id === 'string' && evt.item_id) return evt.item_id
  if (evt.output_index != null) return `idx:${evt.output_index}`
  return ''
}

function stripInternalEventFields(evt: Record<string, unknown>): Record<string, unknown> {
  if (!('_repaired' in evt) && !('_sseEvent' in evt)) return evt
  const clean: Record<string, unknown> = {}
  for (const [k, v] of Object.entries(evt)) {
    if (k === '_repaired' || k === '_sseEvent') continue
    clean[k] = v
  }
  return clean
}

function parseStreamEvents(events: Record<string, unknown>[], truncated: boolean): ParsedResult {
  const params: Param[] = []
  const eventCounts = new Map<string, number>()

  let protocol: DebugProtocol = 'json'
  let model = ''
  let stopReason = ''
  let stopReasonLabel = 'stop_reason'
  let status = ''
  let serviceTier = ''
  let usage: Record<string, unknown> | null = null

  // Claude ordered blocks by index
  const claudeBlocks = new Map<number, ClaudeBlockAccumulator>()
  let claudeFallbackIdx = 100000

  // OpenAI Chat streamed accumulators
  const openAIReasoningParts: string[] = []
  const openAITextParts: string[] = []
  const openAIRefusalParts: string[] = []
  const openAIToolCalls = new Map<string, { name: string; callId?: string; argParts: string[] }>()

  // Responses API authoritative completed items (Magpie pattern!) + per-item delta fallbacks
  let responsesCompletedOutput: unknown[] | null = null
  let responsesRepairedCompletedOutput: unknown[] | null = null
  const responsesDoneItems = new Map<string, unknown>()
  const responsesDoneOrder: string[] = []
  const responsesDoneItemIDs = new Set<string>()
  const responsesTextByItem = new Map<string, string[]>()
  const responsesReasoningByItem = new Map<string, string[]>()
  const responsesRefusalByItem = new Map<string, string[]>()
  const responsesToolCalls = new Map<string, { name: string; callId?: string; argParts: string[] }>()
  let hasResponsesEvents = false

  // Gemini / Antigravity streamed pieces
  const geminiPieces: ParsedPiece[] = []
  const geminiCallNames = new Map<string, string>()

  const errorMessages: string[] = []
  const unrecognizedEvents: Record<string, unknown>[] = []

  for (const evt of events) {
    const isRepaired = evt._repaired === true
    const evtType = typeof evt.type === 'string' ? evt.type : typeof evt._sseEvent === 'string' ? evt._sseEvent : ''
    const countKey =
      evtType ||
      (Array.isArray(evt.choices)
        ? 'chat.completion.chunk'
        : isRecord(evt.response) && Array.isArray(evt.response.candidates)
          ? 'antigravity.chunk'
          : Array.isArray(evt.candidates)
            ? 'gemini.chunk'
            : evt.error != null
              ? 'error'
              : 'event')
    eventCounts.set(countKey, (eventCounts.get(countKey) ?? 0) + 1)

    if (!model && evt.model) model = String(evt.model)
    if (!model && evt.modelVersion) model = String(evt.modelVersion)

    let handled = false
    let usageHandled = false

    // 1. Claude SSE events
    if (evtType === 'message_start') {
      protocol = 'claude'
      handled = true
      const msg = isRecord(evt.message) ? evt.message : undefined
      if (msg?.model) model = String(msg.model)
      if (isRecord(msg?.usage)) {
        usage = { ...(usage ?? {}), ...msg.usage }
        usageHandled = true
      }
    } else if (evtType === 'content_block_start') {
      protocol = 'claude'
      handled = true
      const idx = typeof evt.index === 'number' ? evt.index : claudeFallbackIdx++
      const block = isRecord(evt.content_block) ? evt.content_block : undefined
      const bType = typeof block?.type === 'string' ? block.type : 'text'
      if (bType === 'tool_use' || bType === 'server_tool_use' || bType === 'mcp_tool_use') {
        const initInput =
          block?.input != null && (typeof block.input !== 'object' || Object.keys(block.input as object).length > 0)
            ? [formatJSONish(block.input)]
            : []
        claudeBlocks.set(idx, {
          role: 'call',
          name: String(block?.name || bType),
          callId: typeof block?.id === 'string' ? block.id : undefined,
          parts: initInput
        })
      } else if (bType === 'thinking') {
        claudeBlocks.set(idx, {
          role: 'thinking',
          parts: typeof block?.thinking === 'string' && block.thinking ? [block.thinking] : []
        })
      } else if (bType === 'redacted_thinking') {
        claudeBlocks.set(idx, {
          role: 'sealed',
          name: 'redacted_thinking',
          parts: [],
          size: typeof block?.data === 'string' ? block.data.length : 0
        })
      } else if (bType === 'text') {
        claudeBlocks.set(idx, {
          role: 'assistant',
          parts: typeof block?.text === 'string' && block.text ? [block.text] : []
        })
      } else {
        claudeBlocks.set(idx, {
          role: 'other',
          name: bType,
          parts: block ? [formatJSONish(block)] : []
        })
      }
    } else if (evtType === 'content_block_delta') {
      protocol = 'claude'
      handled = true
      const idx = typeof evt.index === 'number' ? evt.index : Number(evt.index ?? 0)
      const delta = isRecord(evt.delta) ? evt.delta : undefined
      if (delta?.type === 'text_delta') {
        const bucket = claudeBlocks.get(idx) ?? { role: 'assistant' as PieceRole, parts: [] }
        bucket.parts.push(String(delta.text || ''))
        claudeBlocks.set(idx, bucket)
      } else if (delta?.type === 'thinking_delta') {
        const bucket = claudeBlocks.get(idx) ?? { role: 'thinking' as PieceRole, parts: [] }
        bucket.parts.push(String(delta.thinking || ''))
        claudeBlocks.set(idx, bucket)
      } else if (delta?.type === 'input_json_delta') {
        const bucket = claudeBlocks.get(idx)
        if (bucket) bucket.parts.push(String(delta.partial_json || ''))
      }
    } else if (evtType === 'content_block_stop' || evtType === 'message_stop' || evtType === 'ping') {
      if (protocol === 'json' && evtType !== 'ping') protocol = 'claude'
      handled = true
    } else if (evtType === 'message_delta') {
      protocol = 'claude'
      handled = true
      const delta = isRecord(evt.delta) ? evt.delta : undefined
      if (delta?.stop_reason) stopReason = String(delta.stop_reason)
      if (isRecord(evt.usage)) {
        usage = { ...(usage ?? {}), ...evt.usage }
        usageHandled = true
      }
    }

    // 2. OpenAI / Codex Responses SSE & WebSocket JSONL events
    if (evtType.startsWith('response.')) {
      protocol = 'responses'
      hasResponsesEvents = true
      handled = true

      if (evtType === 'response.created' || evtType === 'response.in_progress') {
        const resp = isRecord(evt.response) ? evt.response : undefined
        if (!model && resp?.model) model = String(resp.model)
        if (!serviceTier && resp?.service_tier) serviceTier = String(resp.service_tier)
      } else if (evtType === 'response.output_text.delta') {
        if (evt.delta != null) {
          const itemKey = responsesEventItemKey(evt) || '__default_msg__'
          const bucket = responsesTextByItem.get(itemKey) ?? []
          bucket.push(String(evt.delta))
          responsesTextByItem.set(itemKey, bucket)
        }
      } else if (evtType === 'response.output_text.done') {
        if (typeof evt.text === 'string' && evt.text) {
          const itemKey = responsesEventItemKey(evt) || '__default_msg__'
          if (!isRepaired || !responsesTextByItem.has(itemKey)) {
            if (!responsesTextByItem.has(itemKey)) {
              responsesTextByItem.set(itemKey, [evt.text])
            }
          }
        }
      } else if (evtType === 'response.content_part.done') {
        const part = isRecord(evt.part) ? evt.part : undefined
        if (part) {
          const itemKey = responsesEventItemKey(evt) || '__default_msg__'
          if (part.type === 'output_text' && typeof part.text === 'string' && part.text) {
            if (!responsesTextByItem.has(itemKey)) {
              responsesTextByItem.set(itemKey, [part.text])
            }
          } else if (part.type === 'refusal' && typeof part.refusal === 'string' && part.refusal) {
            if (!responsesRefusalByItem.has(itemKey)) {
              responsesRefusalByItem.set(itemKey, [part.refusal])
            }
          }
        }
      } else if (evtType === 'response.reasoning_summary_text.delta' || evtType === 'response.reasoning_text.delta') {
        const text = evt.delta ?? evt.text
        if (text != null) {
          const itemKey = responsesEventItemKey(evt) || '__default_reasoning__'
          const bucket = responsesReasoningByItem.get(itemKey) ?? []
          bucket.push(String(text))
          responsesReasoningByItem.set(itemKey, bucket)
        }
      } else if (evtType === 'response.reasoning_summary_text.done' || evtType === 'response.reasoning_text.done') {
        if (typeof evt.text === 'string' && evt.text) {
          const itemKey = responsesEventItemKey(evt) || '__default_reasoning__'
          if (!responsesReasoningByItem.has(itemKey)) {
            responsesReasoningByItem.set(itemKey, [evt.text])
          }
        }
      } else if (evtType === 'response.refusal.delta') {
        if (evt.delta != null) {
          const itemKey = responsesEventItemKey(evt) || '__default_refusal__'
          const bucket = responsesRefusalByItem.get(itemKey) ?? []
          bucket.push(String(evt.delta))
          responsesRefusalByItem.set(itemKey, bucket)
        }
      } else if (evtType === 'response.refusal.done') {
        if (typeof evt.refusal === 'string' && evt.refusal) {
          const itemKey = responsesEventItemKey(evt) || '__default_refusal__'
          if (!responsesRefusalByItem.has(itemKey)) {
            responsesRefusalByItem.set(itemKey, [evt.refusal])
          }
        }
      } else if (evtType === 'response.output_item.added') {
        const item = isRecord(evt.item) ? evt.item : undefined
        const itemType = typeof item?.type === 'string' ? item.type : ''
        if (itemType.endsWith('_call') || itemType === 'tool_call') {
          const itemId = responsesEventItemKey(evt, item)
          if (itemId) {
            const name = String(item?.name || itemType)
            const callId = typeof item?.call_id === 'string' ? item.call_id : itemId
            const bucket = responsesToolCalls.get(itemId) ?? { name, callId, argParts: [] }
            bucket.name = name
            const initialArgs = item?.arguments ?? item?.input
            if (initialArgs != null && String(initialArgs) !== '') {
              bucket.argParts.push(typeof initialArgs === 'string' ? initialArgs : JSON.stringify(initialArgs))
            }
            responsesToolCalls.set(itemId, bucket)
          }
        }
      } else if (evtType === 'response.output_item.done') {
        const item = isRecord(evt.item) ? evt.item : undefined
        if (item) {
          const key = responsesEventItemKey(evt, item) || `seq:${responsesDoneOrder.length}`
          const candidateKeys = [
            key,
            typeof item.id === 'string' ? item.id : '',
            typeof evt.item_id === 'string' ? evt.item_id : '',
            evt.output_index != null ? `idx:${evt.output_index}` : ''
          ].filter(Boolean)
          const hasExistingDeltas = candidateKeys.some(
            k =>
              responsesTextByItem.has(k) ||
              responsesReasoningByItem.has(k) ||
              responsesRefusalByItem.has(k) ||
              responsesToolCalls.has(k)
          )
          // Never let a repaired/truncated output_item.done overwrite an existing done item or suppress fuller deltas
          if (!isRepaired || (!responsesDoneItems.has(key) && !hasExistingDeltas)) {
            if (!responsesDoneItems.has(key)) {
              responsesDoneOrder.push(key)
            }
            responsesDoneItems.set(key, item)
            for (const k of candidateKeys) {
              responsesDoneItemIDs.add(k)
            }
          }
        }
      } else if (
        evtType === 'response.function_call_arguments.delta' ||
        evtType === 'response.function_call_arguments.done' ||
        evtType === 'response.custom_tool_call_input.delta' ||
        evtType === 'response.custom_tool_call_input.done'
      ) {
        const itemId = responsesEventItemKey(evt)
        if (itemId) {
          const bucket = responsesToolCalls.get(itemId) ?? { name: 'unknown', argParts: [] }
          const isDone = evtType.endsWith('.done')
          const fragment = isDone ? (evt.arguments ?? evt.input) : evt.delta
          if (fragment != null && String(fragment) !== '') {
            if (isDone) {
              if (!isRepaired || bucket.argParts.length === 0) {
                bucket.argParts = [typeof fragment === 'string' ? fragment : JSON.stringify(fragment)]
              }
            } else {
              bucket.argParts.push(String(fragment))
            }
          }
          responsesToolCalls.set(itemId, bucket)
        }
      } else if (
        evtType === 'response.completed' ||
        evtType === 'response.done' ||
        evtType === 'response.incomplete' ||
        evtType === 'response.failed'
      ) {
        const resp = isRecord(evt.response) ? evt.response : undefined
        if (resp?.model) model = String(resp.model)
        if (resp?.status) status = String(resp.status)
        if (resp?.service_tier) serviceTier = String(resp.service_tier)
        if (isRecord(resp?.usage)) {
          usage = { ...(usage ?? {}), ...resp.usage }
          usageHandled = true
        }
        if (isRecord(resp?.error)) errorMessages.push(formatErrorText(resp.error))
        if (Array.isArray(resp?.output) && resp.output.length > 0) {
          if (isRepaired) {
            responsesRepairedCompletedOutput = resp.output
          } else {
            responsesCompletedOutput = resp.output
          }
        }
      }
    } else if (evtType === 'error') {
      handled = true
      if (protocol === 'json') protocol = 'error'
      errorMessages.push(formatErrorText(evt.error ?? stripInternalEventFields(evt)))
    }

    // 3. OpenAI Chat Completions SSE
    if (Array.isArray(evt.choices)) {
      protocol = 'openai-chat'
      handled = true
      for (let choiceIdx = 0; choiceIdx < evt.choices.length; choiceIdx++) {
        const choice = evt.choices[choiceIdx]
        if (!isRecord(choice)) continue
        const delta = isRecord(choice.delta) ? choice.delta : undefined
        if (delta) {
          const reasoning = delta.reasoning_content ?? delta.reasoning
          if (typeof reasoning === 'string' && reasoning) openAIReasoningParts.push(reasoning)
          if (typeof delta.content === 'string' && delta.content) openAITextParts.push(delta.content)
          if (typeof delta.refusal === 'string' && delta.refusal) openAIRefusalParts.push(delta.refusal)
          if (Array.isArray(delta.tool_calls)) {
            for (const tc of delta.tool_calls) {
              if (!isRecord(tc)) continue
              const tcIdx = tc.index != null ? String(tc.index) : '0'
              const key = `${choiceIdx}:${tcIdx}`
              const fn = isRecord(tc.function) ? tc.function : undefined
              const bucket = openAIToolCalls.get(key) ?? { name: 'unknown', argParts: [] }
              if (typeof tc.id === 'string' && tc.id) bucket.callId = tc.id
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
    if (!usageHandled && !evtType.startsWith('response.') && isRecord(evt.usage)) {
      handled = true
      usage = { ...(usage ?? {}), ...evt.usage }
    }

    // 4. Gemini / Antigravity SSE (always unwrap evt.response even when candidates is absent!)
    const hasResponseEnvelope = isRecord(evt.response) && !evtType.startsWith('response.')
    const geminiResp = hasResponseEnvelope ? (evt.response as Record<string, unknown>) : evt
    if (
      Array.isArray(geminiResp.candidates) ||
      isRecord(geminiResp.usageMetadata) ||
      isRecord(geminiResp.cpaUsageMetadata)
    ) {
      protocol = hasResponseEnvelope ? 'antigravity' : 'gemini'
      handled = true
      if (geminiResp.modelVersion) model = String(geminiResp.modelVersion)
      if (Array.isArray(geminiResp.candidates)) {
        for (const cand of geminiResp.candidates) {
          if (!isRecord(cand)) continue
          if (cand.finishReason) {
            stopReason = String(cand.finishReason)
            stopReasonLabel = 'finish_reason'
          }
          const candContent = isRecord(cand.content) ? cand.content : undefined
          parseGeminiPartsToPieces(candContent?.parts, 'assistant', geminiCallNames, geminiPieces)
        }
      }
      if (isRecord(geminiResp.usageMetadata)) {
        usage = { ...(usage ?? {}), ...geminiResp.usageMetadata }
      } else if (isRecord(geminiResp.cpaUsageMetadata)) {
        usage = { ...(usage ?? {}), ...geminiResp.cpaUsageMetadata }
      }
    }

    // 5. Mid-stream error frames without `type: "error"` (e.g. OpenAI / Gemini / gateway `{"error": {...}}`)
    if (evtType !== 'error' && evt.error != null) {
      handled = true
      if (protocol === 'json') protocol = 'error'
      errorMessages.push(formatErrorText(evt.error))
    } else if (hasResponseEnvelope && evt.response != null && isRecord(evt.response) && evt.response.error != null) {
      handled = true
      if (protocol === 'json') protocol = 'error'
      errorMessages.push(formatErrorText(evt.response.error))
    }

    if (!handled) {
      unrecognizedEvents.push(stripInternalEventFields(evt))
    }
  }

  // Assemble ordered pieces from whichever protocol(s) fired
  const pieces: ParsedPiece[] = []
  const tools: ParsedToolDefinition[] = []

  // Claude pieces (ordered by block index)
  if (claudeBlocks.size > 0) {
    const sortedIndices = [...claudeBlocks.keys()].sort((a, b) => a - b)
    for (const idx of sortedIndices) {
      const b = claudeBlocks.get(idx)!
      const joined = b.parts.join('')
      if (b.role === 'call') {
        pieces.push(makePiece('call', formatJSONish(joined), { name: b.name, callId: b.callId }))
      } else if (b.role === 'sealed') {
        pieces.push(makePiece('sealed', '', { name: b.name, size: b.size }))
      } else if (joined) {
        pieces.push(makePiece(b.role, joined, { name: b.name }))
      }
    }
  }

  // Responses API pieces: prefer complete authoritative output, never let a repaired terminal event discard earlier items/deltas
  if (hasResponsesEvents) {
    const hasEarlierItemsOrDeltas =
      responsesDoneOrder.length > 0 ||
      responsesTextByItem.size > 0 ||
      responsesReasoningByItem.size > 0 ||
      responsesRefusalByItem.size > 0 ||
      responsesToolCalls.size > 0

    const authoritative =
      responsesCompletedOutput ??
      (responsesDoneOrder.length > 0
        ? responsesDoneOrder.map(k => responsesDoneItems.get(k))
        : !hasEarlierItemsOrDeltas
          ? responsesRepairedCompletedOutput
          : null)

    const coveredIds = new Set<string>(responsesDoneItemIDs)
    if (authoritative && authoritative.length > 0) {
      const callNames = new Map<string, string>()
      const systemStub: ParsedPiece[] = []
      const turnState = { turn: 0 }
      for (const item of authoritative) {
        if (isRecord(item) && typeof item.id === 'string' && item.id) {
          coveredIds.add(item.id)
        }
        parseResponsesItemToPieces(item, callNames, systemStub, pieces, tools, turnState, false)
      }
    }

    const hasCompleteTerminalOutput = Boolean(responsesCompletedOutput && responsesCompletedOutput.length > 0)
    if (!hasCompleteTerminalOutput) {
      const hasAnyThinking = pieces.some(p => p.role === 'thinking' || p.role === 'sealed')
      for (const [itemKey, parts] of responsesReasoningByItem.entries()) {
        if (itemKey === '__default_reasoning__' ? hasAnyThinking : coveredIds.has(itemKey)) continue
        const joined = parts.join('')
        if (joined) pieces.push(makePiece('thinking', joined))
      }

      const hasAnyAssistant = pieces.some(p => p.role === 'assistant')
      for (const [itemKey, parts] of responsesTextByItem.entries()) {
        if (itemKey === '__default_msg__' ? hasAnyAssistant : coveredIds.has(itemKey)) continue
        const joined = parts.join('')
        if (joined) pieces.push(makePiece('assistant', joined))
      }

      const hasAnyRefusal = pieces.some(p => p.role === 'other' && p.name === 'refusal')
      for (const [itemKey, parts] of responsesRefusalByItem.entries()) {
        if (itemKey === '__default_refusal__' ? hasAnyRefusal : coveredIds.has(itemKey)) continue
        const joined = parts.join('')
        if (joined) pieces.push(makePiece('other', joined, { name: 'refusal' }))
      }

      for (const [itemId, bucket] of responsesToolCalls.entries()) {
        if (coveredIds.has(itemId)) continue
        pieces.push(
          makePiece('call', formatJSONish(bucket.argParts.join('')), {
            name: bucket.name,
            callId: bucket.callId
          })
        )
      }
    }
  }

  // OpenAI Chat pieces
  if (openAIReasoningParts.length > 0) {
    pieces.push(makePiece('thinking', openAIReasoningParts.join('')))
  }
  if (openAITextParts.length > 0) {
    pieces.push(makePiece('assistant', openAITextParts.join('')))
  }
  if (openAIRefusalParts.length > 0) {
    pieces.push(makePiece('other', openAIRefusalParts.join(''), { name: 'refusal' }))
  }
  for (const bucket of openAIToolCalls.values()) {
    pieces.push(
      makePiece('call', formatJSONish(bucket.argParts.join('')), { name: bucket.name, callId: bucket.callId })
    )
  }

  // Gemini / Antigravity pieces (merged consecutive text/thinking chunks)
  if (geminiPieces.length > 0) {
    pieces.push(...mergeAdjacentTextPieces(geminiPieces))
  }

  // Stream errors
  for (const errMsg of errorMessages) {
    pieces.push(makePiece('error', errMsg))
  }

  // Params
  if (model) pushUniqueParam(params, 'model', model)
  if (status) pushUniqueParam(params, 'status', status)
  if (serviceTier) pushUniqueParam(params, 'service_tier', serviceTier)
  if (stopReason) pushUniqueParam(params, stopReasonLabel, stopReason)
  if (usage) {
    const formatted = formatUsageTokens(usage)
    if (formatted) pushUniqueParam(params, 'tokens', formatted)
  }

  // If no standard pieces were produced from unrecognized events, surface sample events in extraFields
  const extraFields: ParsedExtraField[] = []
  if (pieces.length === 0 && unrecognizedEvents.length > 0) {
    const sample = unrecognizedEvents.slice(-5)
    for (let i = 0; i < sample.length; i++) {
      const formatted = formatJSONish(sample[i])
      extraFields.push({
        key: `event[${unrecognizedEvents.length - sample.length + i}]`,
        value: formatted,
        tokens: estimateTokens(formatted)
      })
    }
  }

  const streamSummary: StreamEventSummary = {
    totalEvents: events.length,
    counts: [...eventCounts.entries()].map(([type, count]) => ({ type, count }))
  }

  return finalizeResult(
    {
      protocol,
      params,
      systemPieces: [],
      pieces,
      tools,
      extraFields,
      streamSummary,
      estimatedTokens: 0
    },
    truncated
  )
}

function formatJSONish(value: unknown): string {
  if (typeof value === 'string') {
    const trimmed = value.trim()
    if (!trimmed) return ''
    try {
      return JSON.stringify(JSON.parse(trimmed), null, 2)
    } catch {
      return value
    }
  }
  if (value == null) return ''
  if (typeof value === 'object') {
    try {
      return JSON.stringify(value, null, 2)
    } catch {
      return String(value)
    }
  }
  return String(value)
}
