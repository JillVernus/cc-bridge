import { ref } from 'vue'

export type ToastType = 'success' | 'error' | 'warning' | 'info'
export interface Toast {
  id: number
  message: string
  type: ToastType
  show: boolean
}

const VISIBLE_MS = 3000

// Shared by the whole page, so that a message survives the switch between the classic and the new UI.
const toasts = ref<Toast[]>([])
let lastId = 0

export const showToast = (message: string, type: ToastType = 'info') => {
  const id = ++lastId
  toasts.value.push({ id, message, type, show: true })
  setTimeout(() => {
    toasts.value = toasts.value.filter(toast => toast.id !== id)
  }, VISIBLE_MS)
}

export const useToasts = () => ({ toasts, showToast })
