<template>
  <div class="parsed-body">
    <!-- Parse error fallback -->
    <div v-if="parseError" class="text-medium-emphasis text-caption">
      {{ parseError }}
    </div>

    <template v-else>
      <!-- Top bar: protocol badge, params, estimated tokens, truncation notice -->
      <div class="params-row mb-3 d-flex flex-wrap align-center ga-1">
        <v-chip size="x-small" color="primary" variant="flat" class="text-uppercase font-weight-bold">
          {{ protocolLabel }}
        </v-chip>

        <v-chip v-if="parsed.truncated" size="x-small" color="warning" variant="tonal">
          <v-icon start size="x-small">mdi-content-cut</v-icon>
          {{ t('debugModal.truncatedParsed') }}
        </v-chip>

        <v-chip v-for="(p, i) in parsed.params" :key="`${i}-${p.label}`" size="x-small" variant="tonal">
          <span class="text-medium-emphasis mr-1">{{ p.label }}:</span>
          <span class="font-weight-medium">{{ p.value }}</span>
        </v-chip>

        <v-chip v-if="parsed.estimatedTokens > 0" size="x-small" variant="outlined" color="secondary">
          {{ t('debugModal.parsedSections.estimatedTokens', { tokens: formatCompactCount(parsed.estimatedTokens) }) }}
        </v-chip>
      </div>

      <div v-if="isEmptyParsed" class="text-medium-emphasis text-caption">
        {{ t('debugModal.emptyParsedBody') }}
      </div>

      <template v-else>
        <!-- System Prompt Section (Requests) -->
        <div v-if="parsed.systemPieces.length" class="parsed-section mb-3">
          <button type="button" class="section-toggle" @click="toggleSection('system')">
            <v-icon size="small" class="mr-1">
              {{ isSectionOpen('system') ? 'mdi-chevron-down' : 'mdi-chevron-right' }}
            </v-icon>
            <span class="section-label">{{ t('debugModal.parsedSections.system') }}</span>
            <v-chip size="x-small" variant="tonal" class="ml-2">{{ parsed.systemPieces.length }}</v-chip>
            <span v-if="systemTokens > 0" class="section-meta ml-auto">
              {{ t('debugModal.parsedSections.estimatedTokens', { tokens: formatCompactCount(systemTokens) }) }}
            </span>
          </button>

          <div v-if="isSectionOpen('system')" class="section-body mt-2">
            <div
              v-for="(piece, idx) in parsed.systemPieces"
              :key="`sys-${idx}`"
              class="piece-card mb-2"
              :class="`role-${piece.role}`"
            >
              <div class="piece-header">
                <v-icon size="x-small" class="mr-1">{{ roleIcon(piece.role) }}</v-icon>
                <span class="piece-role">{{ roleLabel(piece.role) }}</span>
                <code v-if="piece.name" class="piece-name ml-2">{{ piece.name }}</code>
                <span v-if="piece.tokens > 0" class="piece-meta ml-auto">
                  {{ t('debugModal.parsedSections.estimatedTokens', { tokens: formatCompactCount(piece.tokens) }) }}
                </span>
                <v-btn
                  v-if="piece.text"
                  icon
                  variant="text"
                  size="x-small"
                  class="ml-1"
                  :title="t('common.copy')"
                  @click.stop="copyPiece(`sys-${idx}`, piece.text)"
                >
                  <v-icon size="x-small">
                    {{ copiedKey === `sys-${idx}` ? 'mdi-check' : 'mdi-content-copy' }}
                  </v-icon>
                </v-btn>
              </div>
              <div class="piece-body">
                <div class="message-text">{{ visibleText(`sys-${idx}`, piece.text) }}</div>
                <v-btn
                  v-if="remainingChars(`sys-${idx}`, piece.text) > 0"
                  variant="text"
                  size="x-small"
                  color="primary"
                  class="mt-1 px-1"
                  @click="showMoreText(`sys-${idx}`)"
                >
                  {{
                    t('debugModal.parsedSections.showMore', {
                      count: remainingChars(`sys-${idx}`, piece.text).toLocaleString()
                    })
                  }}
                </v-btn>
              </div>
            </div>
          </div>
        </div>

        <!-- Conversation (Request) / Output (Response) Pieces -->
        <div v-if="parsed.pieces.length" class="parsed-section mb-3">
          <button type="button" class="section-toggle" @click="toggleSection('pieces')">
            <v-icon size="small" class="mr-1">
              {{ isSectionOpen('pieces') ? 'mdi-chevron-down' : 'mdi-chevron-right' }}
            </v-icon>
            <span class="section-label">
              {{
                type === 'request' ? t('debugModal.parsedSections.conversation') : t('debugModal.parsedSections.output')
              }}
            </span>
            <v-chip size="x-small" variant="tonal" class="ml-2">{{ parsed.pieces.length }}</v-chip>
            <span v-if="piecesTokens > 0" class="section-meta ml-auto">
              {{ t('debugModal.parsedSections.estimatedTokens', { tokens: formatCompactCount(piecesTokens) }) }}
            </span>
          </button>

          <div v-if="isSectionOpen('pieces')" class="section-body mt-2">
            <div
              v-for="(piece, idx) in parsed.pieces"
              :key="`piece-${idx}`"
              class="piece-card mb-2"
              :class="`role-${piece.role}`"
            >
              <div class="piece-header">
                <button
                  v-if="isCollapsiblePiece(piece)"
                  type="button"
                  class="piece-collapse-btn mr-1"
                  @click="togglePiece(`piece-${idx}`, piece)"
                >
                  <v-icon size="x-small">
                    {{ isPieceExpanded(`piece-${idx}`, piece) ? 'mdi-chevron-down' : 'mdi-chevron-right' }}
                  </v-icon>
                </button>
                <v-icon size="x-small" class="mr-1">{{ roleIcon(piece.role) }}</v-icon>
                <span class="piece-role">{{ roleLabel(piece.role) }}</span>
                <code v-if="piece.name" class="piece-name ml-2">{{ piece.name }}</code>
                <span v-if="piece.turn != null" class="piece-turn ml-2">#{{ piece.turn }}</span>
                <span v-if="piece.tokens > 0" class="piece-meta ml-auto">
                  {{ t('debugModal.parsedSections.estimatedTokens', { tokens: formatCompactCount(piece.tokens) }) }}
                </span>
                <v-btn
                  v-if="piece.text"
                  icon
                  variant="text"
                  size="x-small"
                  class="ml-1"
                  :title="t('common.copy')"
                  @click.stop="copyPiece(`piece-${idx}`, piece.text)"
                >
                  <v-icon size="x-small">
                    {{ copiedKey === `piece-${idx}` ? 'mdi-check' : 'mdi-content-copy' }}
                  </v-icon>
                </v-btn>
              </div>

              <div v-if="isPieceExpanded(`piece-${idx}`, piece)" class="piece-body">
                <div v-if="piece.role === 'image' && piece.imageSrc" class="image-preview-wrap">
                  <img
                    :src="piece.imageSrc"
                    :alt="piece.name || 'Image'"
                    class="inline-image"
                    :class="{ zoomed: expandedImages.has(`piece-${idx}`) }"
                    @click="toggleImageZoom(`piece-${idx}`)"
                  />
                  <div v-if="piece.size" class="text-caption text-medium-emphasis mt-1">
                    {{ formatByteSize(piece.size) }}
                  </div>
                </div>

                <div v-else-if="piece.role === 'sealed'">
                  <div class="text-caption text-medium-emphasis">
                    {{ t('debugModal.parsedSections.sealedNote', { bytes: formatByteSize(piece.size || 0) }) }}
                  </div>
                  <template v-if="piece.text">
                    <div class="message-text mt-1">{{ visibleText(`piece-${idx}`, piece.text) }}</div>
                    <v-btn
                      v-if="remainingChars(`piece-${idx}`, piece.text) > 0"
                      variant="text"
                      size="x-small"
                      color="primary"
                      class="mt-1 px-1"
                      @click="showMoreText(`piece-${idx}`)"
                    >
                      {{
                        t('debugModal.parsedSections.showMore', {
                          count: remainingChars(`piece-${idx}`, piece.text).toLocaleString()
                        })
                      }}
                    </v-btn>
                  </template>
                </div>

                <template v-else>
                  <div v-if="piece.size && piece.role === 'thinking'" class="text-caption text-medium-emphasis mb-1">
                    {{ t('debugModal.parsedSections.sealedNote', { bytes: formatByteSize(piece.size) }) }}
                  </div>
                  <pre v-if="piece.role === 'call' || piece.role === 'other'" class="code-text">{{
                    visibleText(`piece-${idx}`, piece.text) || t('debugModal.parsedSections.emptyValue')
                  }}</pre>
                  <div v-else-if="piece.text" class="message-text">{{ visibleText(`piece-${idx}`, piece.text) }}</div>
                  <div v-else class="text-caption text-medium-emphasis">
                    {{ piece.size ? formatByteSize(piece.size) : t('debugModal.parsedSections.emptyValue') }}
                  </div>
                  <v-btn
                    v-if="remainingChars(`piece-${idx}`, piece.text) > 0"
                    variant="text"
                    size="x-small"
                    color="primary"
                    class="mt-1 px-1"
                    @click="showMoreText(`piece-${idx}`)"
                  >
                    {{
                      t('debugModal.parsedSections.showMore', {
                        count: remainingChars(`piece-${idx}`, piece.text).toLocaleString()
                      })
                    }}
                  </v-btn>
                </template>
              </div>
            </div>
          </div>
        </div>

        <!-- Tools Section (clickable chips reveal tool definition schema) -->
        <div v-if="parsed.tools.length" class="parsed-section mb-3">
          <button type="button" class="section-toggle" @click="toggleSection('tools')">
            <v-icon size="small" class="mr-1">
              {{ isSectionOpen('tools') ? 'mdi-chevron-down' : 'mdi-chevron-right' }}
            </v-icon>
            <span class="section-label">{{ t('debugModal.parsedSections.tools') }}</span>
            <v-chip size="x-small" variant="tonal" class="ml-2">{{ parsed.tools.length }}</v-chip>
            <span v-if="toolsTokens > 0" class="section-meta ml-auto">
              {{ t('debugModal.parsedSections.estimatedTokens', { tokens: formatCompactCount(toolsTokens) }) }}
            </span>
          </button>

          <div v-if="isSectionOpen('tools')" class="section-body mt-2">
            <div class="d-flex flex-wrap ga-1 mb-2">
              <v-chip
                v-for="(tool, idx) in parsed.tools"
                :key="`tool-${idx}-${tool.name}`"
                size="small"
                :variant="selectedToolIndex === idx ? 'flat' : 'outlined'"
                :color="selectedToolIndex === idx ? 'primary' : undefined"
                class="tool-chip"
                @click="selectedToolIndex = selectedToolIndex === idx ? null : idx"
              >
                <span>{{ tool.name }}</span>
                <span v-if="tool.count && tool.count > 1" class="ml-1 text-caption opacity-70">×{{ tool.count }}</span>
                <span v-if="tool.tag" class="ml-1 text-caption opacity-60">[{{ tool.tag }}]</span>
              </v-chip>
            </div>

            <div v-if="selectedTool" class="piece-card role-other">
              <div class="piece-header">
                <v-icon size="x-small" class="mr-1">mdi-wrench-outline</v-icon>
                <span class="piece-role">{{ selectedTool.name }}</span>
                <span v-if="selectedTool.tokens > 0" class="piece-meta ml-auto">
                  {{
                    t('debugModal.parsedSections.estimatedTokens', { tokens: formatCompactCount(selectedTool.tokens) })
                  }}
                </span>
                <v-btn
                  icon
                  variant="text"
                  size="x-small"
                  class="ml-1"
                  :title="t('common.copy')"
                  @click.stop="copyPiece(`tool-${selectedToolIndex}`, selectedTool.schema)"
                >
                  <v-icon size="x-small">
                    {{ copiedKey === `tool-${selectedToolIndex}` ? 'mdi-check' : 'mdi-content-copy' }}
                  </v-icon>
                </v-btn>
              </div>
              <div class="piece-body">
                <div v-if="selectedTool.description" class="message-text mb-2">{{ selectedTool.description }}</div>
                <pre class="code-text">{{ visibleText(`tool-${selectedToolIndex}`, selectedTool.schema) }}</pre>
                <v-btn
                  v-if="remainingChars(`tool-${selectedToolIndex}`, selectedTool.schema) > 0"
                  variant="text"
                  size="x-small"
                  color="primary"
                  class="mt-1 px-1"
                  @click="showMoreText(`tool-${selectedToolIndex}`)"
                >
                  {{
                    t('debugModal.parsedSections.showMore', {
                      count: remainingChars(`tool-${selectedToolIndex}`, selectedTool.schema).toLocaleString()
                    })
                  }}
                </v-btn>
              </div>
            </div>
          </div>
        </div>

        <!-- Stream Events Summary (SSE / JSONL) -->
        <div v-if="parsed.streamSummary && parsed.streamSummary.totalEvents > 0" class="parsed-section mb-3">
          <button type="button" class="section-toggle" @click="toggleSection('stream')">
            <v-icon size="small" class="mr-1">
              {{ isSectionOpen('stream') ? 'mdi-chevron-down' : 'mdi-chevron-right' }}
            </v-icon>
            <span class="section-label">{{ t('debugModal.parsedSections.streamEvents') }}</span>
            <v-chip size="x-small" variant="tonal" class="ml-2">{{ parsed.streamSummary.totalEvents }}</v-chip>
          </button>

          <div v-if="isSectionOpen('stream')" class="section-body mt-2 d-flex flex-wrap ga-1">
            <v-chip
              v-for="(ev, idx) in parsed.streamSummary.counts"
              :key="`ev-${idx}-${ev.type}`"
              size="x-small"
              variant="outlined"
            >
              <code class="mr-1">{{ ev.type }}</code>
              <span class="text-medium-emphasis">×{{ ev.count }}</span>
            </v-chip>
          </div>
        </div>

        <!-- Other Fields (zero-data-loss fallback for unconsumed fields) -->
        <div v-if="parsed.extraFields.length" class="parsed-section">
          <button type="button" class="section-toggle" @click="toggleSection('extra')">
            <v-icon size="small" class="mr-1">
              {{ isSectionOpen('extra') ? 'mdi-chevron-down' : 'mdi-chevron-right' }}
            </v-icon>
            <span class="section-label">{{ t('debugModal.parsedSections.otherFields') }}</span>
            <v-chip size="x-small" variant="tonal" class="ml-2">{{ parsed.extraFields.length }}</v-chip>
          </button>

          <div v-if="isSectionOpen('extra')" class="section-body mt-2">
            <div
              v-for="(field, idx) in parsed.extraFields"
              :key="`extra-${idx}-${field.key}`"
              class="piece-card role-other mb-2"
            >
              <div class="piece-header">
                <code class="piece-name">{{ field.key }}</code>
                <span v-if="field.tokens > 0" class="piece-meta ml-auto">
                  {{ t('debugModal.parsedSections.estimatedTokens', { tokens: formatCompactCount(field.tokens) }) }}
                </span>
                <v-btn
                  icon
                  variant="text"
                  size="x-small"
                  class="ml-1"
                  :title="t('common.copy')"
                  @click.stop="copyPiece(`extra-${idx}`, field.value)"
                >
                  <v-icon size="x-small">
                    {{ copiedKey === `extra-${idx}` ? 'mdi-check' : 'mdi-content-copy' }}
                  </v-icon>
                </v-btn>
              </div>
              <div class="piece-body">
                <pre class="code-text">{{ visibleText(`extra-${idx}`, field.value) }}</pre>
                <v-btn
                  v-if="remainingChars(`extra-${idx}`, field.value) > 0"
                  variant="text"
                  size="x-small"
                  color="primary"
                  class="mt-1 px-1"
                  @click="showMoreText(`extra-${idx}`)"
                >
                  {{
                    t('debugModal.parsedSections.showMore', {
                      count: remainingChars(`extra-${idx}`, field.value).toLocaleString()
                    })
                  }}
                </v-btn>
              </div>
            </div>
          </div>
        </div>
      </template>
    </template>
  </div>
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount, reactive, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import {
  emptyParsedResult,
  parseDebugBody,
  type DebugProtocol,
  type ParsedPiece,
  type ParsedResult,
  type PieceRole
} from '../utils/debugBodyParser'

const { t } = useI18n()

const props = defineProps<{
  body: string
  type: 'request' | 'response'
}>()

const TEXT_CHUNK_SIZE = 4000
const COLLAPSE_THRESHOLD_CHARS = 800

const parseState = computed<{ parsed: ParsedResult; error: string | null }>(() => {
  if (!props.body) {
    return { parsed: emptyParsedResult(), error: 'No body data' }
  }
  try {
    return { parsed: parseDebugBody(props.body, props.type), error: null }
  } catch (err) {
    const message = err instanceof Error && err.message ? err.message : 'Unable to parse body'
    return { parsed: emptyParsedResult(), error: message }
  }
})

const parseError = computed(() => parseState.value.error)
const parsed = computed(() => parseState.value.parsed)

const hasPrimaryContent = computed(
  () => parsed.value.systemPieces.length > 0 || parsed.value.pieces.length > 0 || parsed.value.tools.length > 0
)

const isEmptyParsed = computed(() => {
  const p = parsed.value
  return (
    p.params.length === 0 &&
    p.systemPieces.length === 0 &&
    p.pieces.length === 0 &&
    p.tools.length === 0 &&
    p.extraFields.length === 0 &&
    (!p.streamSummary || p.streamSummary.totalEvents === 0)
  )
})

const systemTokens = computed(() => parsed.value.systemPieces.reduce((sum, p) => sum + p.tokens, 0))
const piecesTokens = computed(() => parsed.value.pieces.reduce((sum, p) => sum + p.tokens, 0))
const toolsTokens = computed(() => parsed.value.tools.reduce((sum, item) => sum + item.tokens, 0))

const protocolLabels: Record<DebugProtocol, string> = {
  claude: 'Claude',
  'openai-chat': 'OpenAI Chat',
  responses: 'Responses',
  gemini: 'Gemini',
  antigravity: 'Antigravity',
  codeium: 'Codeium',
  error: 'Error',
  json: 'JSON'
}

const protocolLabel = computed(() => protocolLabels[parsed.value.protocol] || parsed.value.protocol)

// UI interactive state (reset when body/type changes)
const sectionOverrides = reactive<Record<string, boolean>>({})
const pieceExpandedOverrides = reactive<Record<string, boolean>>({})
const textLimits = reactive<Record<string, number>>({})
const expandedImages = reactive(new Set<string>())
const selectedToolIndex = ref<number | null>(null)
const copiedKey = ref<string | null>(null)
let copyTimer: ReturnType<typeof setTimeout> | null = null

onBeforeUnmount(() => {
  if (copyTimer) {
    clearTimeout(copyTimer)
    copyTimer = null
  }
})

watch(
  () => [props.body, props.type],
  () => {
    for (const k of Object.keys(sectionOverrides)) delete sectionOverrides[k]
    for (const k of Object.keys(pieceExpandedOverrides)) delete pieceExpandedOverrides[k]
    for (const k of Object.keys(textLimits)) delete textLimits[k]
    expandedImages.clear()
    selectedToolIndex.value = null
    copiedKey.value = null
  }
)

const selectedTool = computed(() => {
  if (selectedToolIndex.value == null) return null
  return parsed.value.tools[selectedToolIndex.value] ?? null
})

function isSectionOpen(section: 'system' | 'pieces' | 'tools' | 'stream' | 'extra'): boolean {
  if (section in sectionOverrides) return sectionOverrides[section]
  switch (section) {
    case 'system':
      return systemTokens.value <= 4000
    case 'pieces':
      return true
    case 'tools':
      return parsed.value.tools.length <= 12
    case 'stream':
      return parsed.value.pieces.length === 0
    case 'extra':
      return !hasPrimaryContent.value
  }
}

function toggleSection(section: 'system' | 'pieces' | 'tools' | 'stream' | 'extra'): void {
  sectionOverrides[section] = !isSectionOpen(section)
}

function isCollapsiblePiece(piece: ParsedPiece): boolean {
  if (
    piece.role === 'thinking' ||
    piece.role === 'sealed' ||
    piece.role === 'result' ||
    piece.role === 'call' ||
    piece.role === 'other'
  ) {
    return piece.text.length > COLLAPSE_THRESHOLD_CHARS
  }
  return false
}

function isPieceExpanded(key: string, piece: ParsedPiece): boolean {
  if (key in pieceExpandedOverrides) return pieceExpandedOverrides[key]
  if (props.type === 'request' && (piece.role === 'result' || piece.role === 'thinking')) {
    return piece.text.length <= COLLAPSE_THRESHOLD_CHARS
  }
  return true
}

function togglePiece(key: string, piece: ParsedPiece): void {
  pieceExpandedOverrides[key] = !isPieceExpanded(key, piece)
}

function visibleText(key: string, text: string): string {
  if (!text) return ''
  const limit = textLimits[key] ?? TEXT_CHUNK_SIZE
  return text.length <= limit ? text : text.slice(0, limit)
}

function remainingChars(key: string, text: string): number {
  if (!text) return 0
  const limit = textLimits[key] ?? TEXT_CHUNK_SIZE
  return Math.max(0, text.length - limit)
}

function showMoreText(key: string): void {
  textLimits[key] = (textLimits[key] ?? TEXT_CHUNK_SIZE) + TEXT_CHUNK_SIZE * 2
}

function toggleImageZoom(key: string): void {
  if (expandedImages.has(key)) expandedImages.delete(key)
  else expandedImages.add(key)
}

async function copyPiece(key: string, text: string): Promise<void> {
  try {
    await navigator.clipboard.writeText(text)
    copiedKey.value = key
    if (copyTimer) clearTimeout(copyTimer)
    copyTimer = setTimeout(() => {
      if (copiedKey.value === key) copiedKey.value = null
    }, 1500)
  } catch (err) {
    console.error('Failed to copy:', err)
  }
}

function roleLabel(role: PieceRole): string {
  switch (role) {
    case 'system':
      return 'System'
    case 'developer':
      return 'Developer'
    case 'user':
      return 'User'
    case 'assistant':
      return 'Assistant'
    case 'thinking':
      return 'Thinking'
    case 'sealed':
      return 'Sealed'
    case 'call':
      return 'Tool Call'
    case 'result':
      return 'Tool Result'
    case 'image':
      return 'Image'
    case 'document':
      return 'Document'
    case 'error':
      return 'Error'
    default:
      return 'Other'
  }
}

function roleIcon(role: PieceRole): string {
  switch (role) {
    case 'system':
    case 'developer':
      return 'mdi-cog-outline'
    case 'user':
      return 'mdi-account-outline'
    case 'assistant':
      return 'mdi-robot-outline'
    case 'thinking':
      return 'mdi-head-lightbulb-outline'
    case 'sealed':
      return 'mdi-lock-outline'
    case 'call':
      return 'mdi-wrench-outline'
    case 'result':
      return 'mdi-code-brackets'
    case 'image':
      return 'mdi-image-outline'
    case 'document':
      return 'mdi-file-document-outline'
    case 'error':
      return 'mdi-alert-circle-outline'
    default:
      return 'mdi-code-json'
  }
}

function formatCompactCount(n: number): string {
  if (n >= 1_000_000) return `${(n / 1_000_000).toFixed(n >= 10_000_000 ? 1 : 2).replace(/\.0+$/, '')}M`
  if (n >= 1_000) return `${(n / 1_000).toFixed(n >= 100_000 ? 0 : 1).replace(/\.0+$/, '')}K`
  return String(n)
}

function formatByteSize(bytes: number): string {
  if (bytes < 1024) return `${bytes} B`
  if (bytes < 1024 * 1024) return `${(bytes / 1024).toFixed(1)} KB`
  return `${(bytes / (1024 * 1024)).toFixed(1)} MB`
}
</script>

<style scoped>
.section-toggle {
  width: 100%;
  display: flex;
  align-items: center;
  padding: 6px 8px;
  border: 1px solid rgba(var(--v-theme-on-surface), 0.12);
  border-radius: 4px;
  background: rgba(var(--v-theme-on-surface), 0.03);
  color: inherit;
  cursor: pointer;
  text-align: left;
  font-size: 0.8rem;
  font-weight: 600;
}

.section-toggle:hover {
  background: rgba(var(--v-theme-on-surface), 0.06);
}

.section-meta {
  font-size: 0.72rem;
  font-weight: 400;
  opacity: 0.7;
}

.piece-card {
  border: 1px solid rgba(var(--v-theme-on-surface), 0.12);
  border-left-width: 3px;
  border-radius: 4px;
  padding: 8px 10px;
  background: rgba(var(--v-theme-on-surface), 0.02);
}

.piece-card.role-system,
.piece-card.role-developer {
  border-left-color: rgb(var(--v-theme-secondary));
}

.piece-card.role-user {
  border-left-color: rgb(var(--v-theme-info));
  background: rgba(var(--v-theme-info), 0.05);
}

.piece-card.role-assistant {
  border-left-color: rgb(var(--v-theme-success));
  background: rgba(var(--v-theme-success), 0.05);
}

.piece-card.role-thinking,
.piece-card.role-sealed {
  border-left-color: #9c27b0;
  background: rgba(156, 39, 176, 0.05);
}

.piece-card.role-call {
  border-left-color: rgb(var(--v-theme-warning));
  background: rgba(var(--v-theme-warning), 0.06);
}

.piece-card.role-result {
  border-left-color: #00897b;
  background: rgba(0, 137, 123, 0.05);
}

.piece-card.role-error {
  border-left-color: rgb(var(--v-theme-error));
  background: rgba(var(--v-theme-error), 0.07);
}

.piece-header {
  display: flex;
  align-items: center;
  margin-bottom: 4px;
  font-size: 0.75rem;
}

.piece-collapse-btn {
  display: inline-flex;
  align-items: center;
  border: none;
  background: transparent;
  color: inherit;
  cursor: pointer;
  padding: 0;
}

.piece-role {
  font-weight: 700;
  letter-spacing: 0.01em;
}

.piece-name {
  font-family: 'Courier New', Consolas, monospace;
  font-size: 0.72rem;
  padding: 1px 5px;
  border-radius: 3px;
  background: rgba(var(--v-theme-on-surface), 0.08);
}

.piece-turn,
.piece-meta {
  font-size: 0.7rem;
  opacity: 0.65;
}

.message-text {
  white-space: pre-wrap;
  word-break: break-word;
  font-size: 0.8rem;
  line-height: 1.5;
}

.code-text {
  margin: 0;
  font-size: 0.75rem;
  font-family: 'Courier New', Consolas, monospace;
  white-space: pre-wrap;
  word-break: break-word;
  max-height: 280px;
  overflow: auto;
}

.tool-chip {
  cursor: pointer;
}

.inline-image {
  max-width: 240px;
  max-height: 180px;
  border-radius: 4px;
  border: 1px solid rgba(var(--v-theme-on-surface), 0.15);
  cursor: zoom-in;
  display: block;
}

.inline-image.zoomed {
  max-width: 100%;
  max-height: none;
  cursor: zoom-out;
}
</style>
