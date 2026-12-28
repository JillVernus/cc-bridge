import { onUnmounted } from 'vue'

interface PointerResizeHandlers {
  onMove: (distance: number) => void // horizontal, since the start of the drag
  onStop: () => void
}

// Drag to resize, one drag at a time. It continues outside the handle until the pointer is released.
export const usePointerResize = () => {
  let stopResize: (() => void) | null = null

  const startPointerResize = (e: PointerEvent, { onMove, onStop }: PointerResizeHandlers) => {
    e.preventDefault()
    stopResize?.()

    const { pageX: startX, pointerId } = e
    const handle = e.currentTarget as Element | null
    const move = (event: PointerEvent) => onMove(event.pageX - startX)
    const stop = () => {
      stopResize = null
      document.removeEventListener('pointermove', move)
      document.removeEventListener('pointerup', stop)
      document.removeEventListener('pointercancel', stop)
      try {
        handle?.releasePointerCapture(pointerId)
      } catch {
        // The browser may have released it already.
      }
      document.body.style.cursor = ''
      document.body.style.userSelect = ''
      onStop()
    }
    stopResize = stop

    try {
      handle?.setPointerCapture(pointerId)
    } catch {
      // Not needed for the resize itself, the document gets the events as well.
    }
    document.addEventListener('pointermove', move)
    document.addEventListener('pointerup', stop)
    document.addEventListener('pointercancel', stop)
    document.body.style.cursor = 'col-resize'
    document.body.style.userSelect = 'none'
  }

  onUnmounted(() => stopResize?.())

  return { startPointerResize }
}
