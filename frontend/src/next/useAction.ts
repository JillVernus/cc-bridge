import { ref } from 'vue'
import { showToast } from '../composables/useToasts'
import { ApiError } from '../services/api'
import { copyText } from '../utils/clipboard'

// The server often sends a general `error` ("Bad Request") and a `message` that says what is wrong.
export const errorText = (error: unknown) => {
  const message = error instanceof ApiError && (error.payload as { message?: unknown } | null)?.message
  if (typeof message === 'string' && message.trim()) return message
  return error instanceof Error ? error.message : String(error)
}

export const copyWithMessage = async (text: string, done: string) => {
  try {
    await copyText(text)
    showToast(done, 'success')
  } catch (error) {
    showToast(errorText(error), 'error')
  }
}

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
