<template>
  <SidePanel :open="open" :title="title" @close="open = false">
    <template #tabs>
      <TabList v-model="tab" :tabs="tabs" />
    </template>
    <p v-if="isLoading" class="message">{{ t('common.loading') }}</p>
    <p v-else-if="!recorded" class="message">{{ error || t('nextLogs.notRecorded') }}</p>
    <template v-else>
      <h3>{{ t('debugModal.headers') }}</h3>
      <HeaderList :key="tab" v-bind="headers" />
      <div class="body-title">
        <h3>{{ t('debugModal.body') }}</h3>
        <template v-if="body">
          <span class="size">{{ formatFileSize(body.length) }}</span>
          <SegmentedButtons
            v-model="view"
            :label="t('nextLogs.bodyView')"
            :options="[
              { value: 'text', label: t('nextLogs.bodyText') },
              { value: 'parsed', label: t('nextLogs.bodyParsed') }
            ]"
          />
          <button type="button" class="link-button" @click="copy">
            <v-icon size="16">mdi-content-copy</v-icon>{{ t('common.copy') }}
          </button>
        </template>
      </div>
      <p v-if="!body" class="message">{{ t('nextLogs.noBody') }}</p>
      <ParsedBody v-else-if="view === 'parsed'" :key="`parsed ${tab}`" :body="body" :type="tab" />
      <pre v-else>{{ bodyText }}</pre>
    </template>
  </SidePanel>
</template>

<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import ParsedBody from '../../components/ParsedBody.vue'
import { showToast } from '../../composables/useToasts'
import { api, type DebugLogEntry, type RequestLog } from '../../services/api'
import { copyText } from '../../utils/clipboard'
import { isRetryableDebugLogError } from '../../utils/debugLogRetry'
import { formatFileSize } from '../../utils/format'
import { displayModel, formatLogTime } from '../../utils/requestLogDisplay'
import HeaderList from '../HeaderList.vue'
import SegmentedButtons from '../SegmentedButtons.vue'
import SidePanel from '../SidePanel.vue'
import TabList from '../TabList.vue'
import { errorText } from '../useAction'

const MAX_RETRIES = 5
const RETRY_DELAY_MS = 400

const props = defineProps<{ item: RequestLog | null }>()
const open = defineModel<boolean>({ required: true })

const { t } = useI18n()

const title = computed(() =>
  props.item ? [formatLogTime(props.item.initialTime), displayModel(props.item)].filter(Boolean).join(' · ') : ''
)
const tab = ref<'request' | 'response'>('request')
const tabs = computed(() => (['request', 'response'] as const).map(id => ({ id, label: t(`debugModal.${id}`) })))
const view = ref<'text' | 'parsed'>('text')

const recorded = ref<DebugLogEntry | null>(null)
const isLoading = ref(false)
const error = ref('')
watch(
  [open, () => props.item?.id],
  ([isOpen, id], _before, onCleanup) => {
    recorded.value = null // it can be large
    if (!isOpen || !id) return
    let isStale = false
    let timer: ReturnType<typeof setTimeout> | undefined
    onCleanup(() => {
      isStale = true
      clearTimeout(timer)
    })
    // A request that just ended is stored a moment later.
    const load = async (retries: number) => {
      try {
        const entry = await api.getDebugLog(id)
        if (!isStale) recorded.value = entry
      } catch (e) {
        if (isStale) return
        const isMissing = isRetryableDebugLogError(e)
        if (isMissing && retries > 0) {
          timer = setTimeout(() => load(retries - 1), RETRY_DELAY_MS)
          return
        }
        if (!isMissing) error.value = errorText(e)
      }
      if (!isStale) isLoading.value = false
    }
    tab.value = 'request'
    error.value = ''
    isLoading.value = true
    void load(props.item?.hasDebugData ? MAX_RETRIES : 1)
  },
  { immediate: true }
)

const headers = computed(() => {
  const entry = recorded.value
  if (tab.value === 'response') return { headers: entry?.responseHeaders, raw: entry?.responseHeadersRaw }
  return {
    headers: entry?.requestHeaders,
    raw: entry?.requestHeadersRaw,
    removed: entry?.requestRemovedHeaders,
    modified: entry?.requestModifiedHeaders
  }
})
const body = computed(() => recorded.value?.[tab.value === 'request' ? 'requestBody' : 'responseBody'] ?? '')
const bodyText = computed(() => {
  try {
    return JSON.stringify(JSON.parse(body.value), null, 2)
  } catch {
    return body.value
  }
})
const copy = async () => {
  await copyText(body.value)
  showToast(t('common.copied'), 'success')
}
</script>

<style scoped>
h3 {
  margin: 16px 0 8px;
  font-size: 14px;
  font-weight: 650;
}

.body-title {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 8px 12px;
  margin: 20px 0 8px;
}

.body-title h3 {
  margin: 0;
}

.size {
  margin-right: auto;
  color: var(--soft);
  font: 13px var(--mono);
}

.message {
  margin: 16px 0;
  color: var(--soft);
}

pre {
  margin: 0;
  padding: 10px 12px;
  border: 1px solid var(--line);
  border-radius: 3px;
  background: var(--bg);
  font: 12.5px/1.5 var(--mono);
  white-space: pre-wrap;
  overflow-wrap: anywhere;
}
</style>
