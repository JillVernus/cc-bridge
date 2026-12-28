import { computed, reactive, ref, type Ref } from 'vue'
import i18n from '../plugins/i18n'
import { api, type Channel, type ChannelPool } from '../services/api'
import { isKnownSuffix, normalizeSuffix, splitModelSuffix, withSuffix } from '../utils/modelSuffix'

interface UseModelMappingInputOptions {
  pool: Ref<ChannelPool>
  channel: Ref<Channel | null | undefined> // the edited channel
  modelMapping: Ref<Record<string, string>>
}

// The model mappings in the channel form, and the inputs for a new one.
export const useModelMappingInput = ({ pool, channel, modelMapping }: UseModelMappingInputOptions) => {
  const { t } = i18n.global

  const typed = reactive({ source: '', target: '' })
  // A cleared combobox holds null.
  const source = computed(() => String(typed.source || '').trim())
  const target = computed(() => String(typed.target || '').trim())
  const isComplete = computed(() => source.value !== '' && target.value !== '')

  const add = () => {
    if (!isComplete.value || modelMapping.value[source.value]) return
    modelMapping.value[source.value] = target.value
    Object.assign(typed, { source: '', target: '' })
  }
  const remove = (mapped: string) => {
    delete modelMapping.value[mapped]
  }

  const typedSuffix = computed(() => splitModelSuffix(target.value).suffix)
  const suffix = computed(() => (isKnownSuffix(typedSuffix.value) ? normalizeSuffix(typedSuffix.value) : ''))
  const suffixColor = computed(() => {
    if (!typedSuffix.value.trim()) return 'grey'
    return suffix.value ? 'primary' : 'warning'
  })
  const suffixTooltip = computed(() => {
    if (!typedSuffix.value.trim()) return t('addChannel.thinkingSuffixTooltipNone')
    if (suffix.value) return t('addChannel.thinkingSuffixTooltip', { suffix: suffix.value })
    return t('addChannel.thinkingSuffixTooltipUnknown', { suffix: typedSuffix.value })
  })
  const setSuffix = (level: string) => {
    if (target.value) typed.target = withSuffix(target.value, level)
  }

  const upstreamModels = ref<{ title: string; value: string }[]>([])
  const isFetching = ref(false)
  const fetchError = ref('')
  // The server asks the upstream with the saved channel.
  const fetchUpstreamModels = async () => {
    if (!channel.value) {
      fetchError.value = t('addChannel.saveChannelFirst')
      return
    }
    isFetching.value = true
    fetchError.value = ''
    try {
      const { id, index } = channel.value
      const { success, models, error } = await api.fetchUpstreamModels(pool.value, { id, index })
      if (success && models) {
        upstreamModels.value = models.map(model => ({
          title: model.owned_by ? `${model.id} (${model.owned_by})` : model.id,
          value: model.id
        }))
      } else {
        fetchError.value = error || t('addChannel.fetchModelsFailed')
      }
    } catch (error) {
      fetchError.value = error instanceof Error ? error.message : t('addChannel.fetchModelsFailed')
    } finally {
      isFetching.value = false
    }
  }

  const reset = () => {
    Object.assign(typed, { source: '', target: '' })
    upstreamModels.value = []
    isFetching.value = false
    fetchError.value = ''
  }

  return {
    typed,
    isComplete,
    add,
    remove,
    suffix,
    suffixColor,
    suffixTooltip,
    setSuffix,
    upstreamModels,
    isFetching,
    fetchError,
    fetchUpstreamModels,
    reset
  }
}
