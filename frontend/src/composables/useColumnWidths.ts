import { ref } from 'vue'
import { loadStored, saveStored } from '../utils/storage'
import { usePointerResize } from './usePointerResize'

interface UseColumnWidthsOptions {
  storageKey: string
  defaults: Record<string, number>
  minWidth: number
  maxWidth: number
  migrate?: (saved: Record<string, number>) => Record<string, number> // widths saved by an older version
}

// Table column widths in pixels, changed by dragging and remembered in this browser.
export const useColumnWidths = ({ storageKey, defaults, minWidth, maxWidth, migrate }: UseColumnWidthsOptions) => {
  const { startPointerResize } = usePointerResize()
  const widths = ref<Record<string, number>>({ ...defaults })
  const save = () => saveStored(storageKey, widths.value)

  const saved = loadStored<Record<string, number>>(storageKey)
  if (saved) {
    const known = Object.entries(migrate ? migrate(saved) : saved).filter(([column]) => column in defaults)
    widths.value = { ...defaults, ...Object.fromEntries(known) }
    if (migrate) save()
  }

  const startResize = (e: PointerEvent, column: string) => {
    const startWidth = widths.value[column]
    startPointerResize(e, {
      onMove: distance => {
        widths.value[column] = Math.min(maxWidth, Math.max(minWidth, startWidth + distance))
      },
      onStop: save
    })
  }

  const reset = () => {
    widths.value = { ...defaults }
    save()
  }

  return { widths, startResize, reset }
}
