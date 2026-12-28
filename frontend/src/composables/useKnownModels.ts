import { computed, ref, type Ref } from 'vue'
import { api, type AliasesConfig, type ChannelPool } from '../services/api'

// While the settings are not loaded, or have no models
const DEFAULT_MODELS = {
  messagesModels: ['opus', 'sonnet', 'haiku'],
  responsesModels: ['codex', 'gpt-5.1-codex-max', 'gpt-5.1-codex', 'gpt-5.1-codex-mini', 'gpt-5.1'],
  geminiModels: ['gemini-3-flash-preview', 'gemini-3-flash', 'gemini-3-pro-preview', 'gemini-3-pro']
}

// The models a client of the pool can ask for, from the model settings.
export const useKnownModels = (pool: Ref<ChannelPool>) => {
  const config = ref<AliasesConfig | null>(null)
  const load = async () => {
    try {
      config.value = await api.getModelAliases()
    } catch (error) {
      console.warn('Failed to load model aliases config:', error)
    }
  }
  const options = computed(() => {
    const list =
      pool.value === 'responses' ? 'responsesModels' : pool.value === 'gemini' ? 'geminiModels' : 'messagesModels'
    const models = config.value?.[list]
    if (!models?.length) return DEFAULT_MODELS[list].map(value => ({ title: value, value }))
    return models.map(({ value, description }) => ({ title: description ? `${value} (${description})` : value, value }))
  })
  return { options, load }
}
