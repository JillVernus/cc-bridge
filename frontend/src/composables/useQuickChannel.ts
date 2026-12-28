import { computed, ref, type Ref } from 'vue'
import type { Channel, ChannelPool } from '../services/api'
import { channelNameOfUrl, parseQuickInput, randomSuffix } from '../utils/quickChannelInput'
import type { NewChannel } from './useChannels'

const SERVICE_TYPES: Record<ChannelPool, Channel['serviceType']> = {
  messages: 'claude',
  responses: 'responses',
  gemini: 'gemini',
  chat: 'openai'
}

// A new channel from a pasted address and keys.
export const useQuickChannel = (pool: Ref<ChannelPool>) => {
  const text = ref('')
  const found = computed(() => parseQuickInput(text.value))
  const baseUrl = computed(() => found.value.baseUrl)
  const apiKeys = computed(() => found.value.apiKeys)
  const suffix = ref(randomSuffix(6))
  const name = computed(() => `${baseUrl.value ? channelNameOfUrl(baseUrl.value) : 'channel'}-${suffix.value}`)
  const serviceType = computed(() => SERVICE_TYPES[pool.value])

  return {
    text,
    baseUrl,
    apiKeys,
    name,
    serviceType,
    isComplete: computed(() => baseUrl.value !== '' && apiKeys.value.length > 0),
    build: (): NewChannel => ({
      name: name.value,
      serviceType: serviceType.value,
      baseUrl: baseUrl.value,
      apiKeys: apiKeys.value,
      modelMapping: {}
    }),
    reset: () => {
      text.value = ''
      suffix.value = randomSuffix(6)
    }
  }
}
