import { ref } from 'vue'
import { showToast } from '../composables/useToasts'

export const errorText = (error: unknown) => (error instanceof Error ? error.message : String(error))

// Runs one action at a time. Its answer is shown as a message, and so is an error.
export const useAction = () => {
  const isBusy = ref(false)
  const run = async (action: () => Promise<string | void>) => {
    if (isBusy.value) return false
    isBusy.value = true
    try {
      const done = await action()
      if (done) showToast(done, 'success')
      return true
    } catch (error) {
      showToast(errorText(error), 'error')
      return false
    } finally {
      isBusy.value = false
    }
  }
  return { isBusy, run }
}
