import { onMounted, ref } from 'vue'
import { api } from '../services/api'

// The names of the API keys by ID, for logs and reports.
export const useApiKeyNames = () => {
  const names = ref<Record<string, string>>({ 0: 'master' })
  onMounted(async () => {
    try {
      const { keys } = await api.getAPIKeys({ limit: 1000 }) // the server sends 100 otherwise
      for (const { id, name } of keys ?? []) names.value[id] = name
    } catch (e) {
      console.error('Failed to load API keys:', e)
    }
  })
  return names
}
