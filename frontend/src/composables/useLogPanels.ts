import { computed, ref, type Ref } from 'vue'
import { loadStored, saveStored } from '../utils/storage'
import { usePointerResize } from './usePointerResize'

// Percentages. The summary uses the first two: `reserved` was a panel of its own, and saved widths still have it.
interface PanelWidths {
  summary: number
  reserved: number
  dateFilter: number
}

const WIDTHS_KEY = 'requestlog-panel-widths'
const EXPANDED_WIDTHS_KEY = 'requestlog-panel-widths-expanded'
const COLLAPSED_KEY = 'requestlog-datefilter-collapsed'
const DEFAULT_WIDTHS: PanelWidths = { summary: 42, reserved: 42, dateFilter: 16 }
const MIN_WIDTH = 10
const COLLAPSED_WIDTH = 1

const collapse = ({ summary, reserved, dateFilter }: PanelWidths): PanelWidths => {
  const scale = 1 + (dateFilter - COLLAPSED_WIDTH) / (summary + reserved)
  return { summary: summary * scale, reserved: reserved * scale, dateFilter: COLLAPSED_WIDTH }
}

const loadExpandedWidths = (): PanelWidths | null => {
  const saved = loadStored<PanelWidths>(EXPANDED_WIDTHS_KEY)
  return saved && saved.summary > 0 && saved.reserved > 0 && saved.dateFilter > 0 ? saved : null
}

// Summary and date filter side by side. The date filter can be resized and collapsed.
export const useLogPanels = (container: Ref<HTMLElement | null>) => {
  const { startPointerResize } = usePointerResize()
  const widths = ref<PanelWidths>({ ...DEFAULT_WIDTHS, ...loadStored<PanelWidths>(WIDTHS_KEY) })
  const collapsed = ref(loadStored<boolean>(COLLAPSED_KEY) === true)
  let expandedWidths = loadExpandedWidths()
  if (collapsed.value) {
    expandedWidths ??= widths.value
    widths.value = collapse(expandedWidths)
  }

  const saveExpandedWidths = () => {
    expandedWidths = widths.value
    saveStored(EXPANDED_WIDTHS_KEY, expandedWidths)
  }

  const toggleCollapsed = () => {
    if (collapsed.value) {
      if (expandedWidths) widths.value = expandedWidths
    } else {
      saveExpandedWidths()
      widths.value = collapse(widths.value)
    }
    collapsed.value = !collapsed.value
    saveStored(COLLAPSED_KEY, collapsed.value)
  }

  const startResize = (e: PointerEvent) => {
    const { summary, reserved, dateFilter } = widths.value
    const available = reserved + dateFilter
    startPointerResize(e, {
      onMove: distance => {
        if (!container.value) return
        const wanted = dateFilter - (distance / container.value.offsetWidth) * 100
        const resized = Math.min(available - MIN_WIDTH, Math.max(MIN_WIDTH, wanted))
        widths.value = { summary, reserved: available - resized, dateFilter: resized }
      },
      onStop: () => {
        saveExpandedWidths()
        saveStored(WIDTHS_KEY, widths.value)
      }
    })
  }

  return {
    summaryWidth: computed(() => widths.value.summary + widths.value.reserved),
    dateFilterWidth: computed(() => widths.value.dateFilter),
    collapsed,
    toggleCollapsed,
    startResize
  }
}
