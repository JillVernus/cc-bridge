<template>
  <div class="parsed-body">
    <!-- Parse error fallback -->
    <div v-if="parseError" class="text-medium-emphasis text-caption">
      {{ parseError }}
    </div>

    <template v-else>
      <div v-if="parsed.truncated" class="mb-2">
        <v-chip size="x-small" color="warning" variant="tonal">
          <v-icon start size="x-small">mdi-content-cut</v-icon>
          {{ t('debugModal.truncatedParsed') }}
        </v-chip>
      </div>

      <div v-if="isEmptyParsed" class="text-medium-emphasis text-caption">
        {{ t('debugModal.emptyParsedBody') }}
      </div>

      <!-- Request view -->
      <template v-else-if="type === 'request'">
        <!-- Params row -->
        <div v-if="parsed.params.length" class="params-row mb-3">
          <v-chip
            v-for="(p, i) in parsed.params"
            :key="`${i}-${p.label}`"
            size="small"
            variant="tonal"
            class="mr-1 mb-1"
          >
            <span class="text-medium-emphasis mr-1">{{ p.label }}:</span>
            <span class="font-weight-medium">{{ p.value }}</span>
          </v-chip>
        </div>

        <!-- System prompt -->
        <div v-if="parsed.system" class="mb-3">
          <div class="text-caption text-medium-emphasis mb-1">System</div>
          <v-card variant="tonal" color="grey" class="pa-2">
            <div class="message-text">{{ parsed.system }}</div>
          </v-card>
        </div>

        <!-- Messages -->
        <div v-if="parsed.messages.length">
          <div class="text-caption text-medium-emphasis mb-1">Messages</div>
          <div v-for="(msg, i) in parsed.messages" :key="i" class="mb-2">
            <v-card
              variant="tonal"
              :color="msg.role === 'user' ? 'blue' : msg.role === 'assistant' ? 'green' : 'grey'"
              class="pa-2"
            >
              <div class="d-flex align-center mb-1">
                <v-icon size="x-small" class="mr-1">
                  {{ msg.role === 'user' ? 'mdi-account' : msg.role === 'assistant' ? 'mdi-robot' : 'mdi-cog' }}
                </v-icon>
                <span class="text-caption font-weight-bold">{{ msg.role }}</span>
              </div>
              <div class="message-text">{{ msg.content }}</div>
            </v-card>
          </div>
        </div>

        <!-- Tools -->
        <div v-if="parsed.tools.length" class="mt-2">
          <div class="text-caption text-medium-emphasis mb-1">Tools ({{ parsed.tools.length }})</div>
          <v-chip
            v-for="(tool, i) in parsed.tools"
            :key="`${i}-${tool}`"
            size="small"
            variant="outlined"
            class="mr-1 mb-1"
          >
            {{ tool }}
          </v-chip>
        </div>
      </template>

      <!-- Response view -->
      <template v-else>
        <!-- Params row -->
        <div v-if="parsed.params.length" class="params-row mb-3">
          <v-chip
            v-for="(p, i) in parsed.params"
            :key="`${i}-${p.label}`"
            size="small"
            variant="tonal"
            class="mr-1 mb-1"
          >
            <span class="text-medium-emphasis mr-1">{{ p.label }}:</span>
            <span class="font-weight-medium">{{ p.value }}</span>
          </v-chip>
        </div>

        <!-- Content -->
        <div v-if="parsed.content" class="mb-2">
          <div class="text-caption text-medium-emphasis mb-1">Content</div>
          <v-card variant="tonal" color="green" class="pa-2">
            <div class="message-text">{{ parsed.content }}</div>
          </v-card>
        </div>

        <!-- Tool use blocks -->
        <div v-if="parsed.toolUse.length" class="mt-2">
          <div class="text-caption text-medium-emphasis mb-1">Tool Use</div>
          <v-card v-for="(tu, i) in parsed.toolUse" :key="i" variant="tonal" color="orange" class="pa-2 mb-2">
            <div class="text-caption font-weight-bold mb-1">{{ tu.name }}</div>
            <pre class="tool-input">{{ tu.input }}</pre>
          </v-card>
        </div>
      </template>
    </template>
  </div>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import { emptyParsedResult, parseDebugBody, type ParsedResult } from '../utils/debugBodyParser'

const { t } = useI18n()

const props = defineProps<{
  body: string
  type: 'request' | 'response'
}>()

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

const isEmptyParsed = computed(() => {
  const p = parsed.value
  return (
    p.params.length === 0 &&
    !p.system &&
    p.messages.length === 0 &&
    p.tools.length === 0 &&
    !p.content &&
    p.toolUse.length === 0
  )
})
</script>

<style scoped>
.message-text {
  white-space: pre-wrap;
  word-break: break-word;
  font-size: 0.8rem;
  line-height: 1.5;
}

.tool-input {
  margin: 0;
  font-size: 0.75rem;
  font-family: 'Courier New', Consolas, monospace;
  white-space: pre-wrap;
  word-break: break-all;
  max-height: 200px;
  overflow: auto;
}
</style>
