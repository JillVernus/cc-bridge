import { computed, ref, type Ref, type UnwrapNestedRefs } from 'vue'
import i18n from '../plugins/i18n'
import { migrateLogColumnVisibility, migrateLogColumnWidths } from '../utils/requestLogColumns'
import { loadStored, saveStored } from '../utils/storage'
import { useColumnWidths } from './useColumnWidths'

export type StackMode = 'expanded' | 'stacked' | 'responsive'

const VISIBILITY_KEY = 'requestlog-column-visibility'
const STACKING_KEY = 'requestlog-column-stacking'
const RESPONSIVE_STACK_WIDTH = 960

// In table order.
const DEFAULT_WIDTHS: Record<string, number> = {
  initialTime: 90,
  firstTokenDurationMs: 156,
  providerName: 220,
  model: 200,
  apiKeyId: 120,
  clientId: 220,
  sessionId: 240,
  tokens: 160,
  price: 80,
  status: 70
}
const COLUMNS = Object.keys(DEFAULT_WIDTHS)
const ALL_VISIBLE = Object.fromEntries(COLUMNS.map(column => [column, true]))

// The first column of a pair can also show the second one.
const STACK_PAIRS = [
  { primary: 'providerName', secondary: 'model' },
  { primary: 'clientId', secondary: 'sessionId' }
]
const DEFAULT_STACK_MODES: Record<string, StackMode> = Object.fromEntries(
  STACK_PAIRS.map(({ primary }) => [primary, 'expanded'])
)

interface UseLogColumnsOptions {
  showChannel: Ref<boolean> // only admins see channels
  viewportWidth: Ref<number>
}

// Which columns the log table has, how wide they are and which of them share a cell. Remembered in this browser.
export const useLogColumns = ({ showChannel, viewportWidth }: UseLogColumnsOptions) => {
  const { t } = i18n.global
  const { widths, startResize, reset: resetWidths } = useColumnWidths({
    storageKey: 'requestlog-column-widths',
    defaults: DEFAULT_WIDTHS,
    minWidth: 50,
    maxWidth: 500,
    migrate: migrateLogColumnWidths
  })

  const visibility = ref<Record<string, boolean>>({ ...ALL_VISIBLE })
  const saveVisibility = () => saveStored(VISIBILITY_KEY, visibility.value)
  const savedVisibility = loadStored<Record<string, boolean>>(VISIBILITY_KEY)
  if (savedVisibility) {
    visibility.value = { ...ALL_VISIBLE, ...migrateLogColumnVisibility(savedVisibility) }
    saveVisibility()
  }

  const stackModes = ref<Record<string, StackMode>>({ ...DEFAULT_STACK_MODES })
  const savedModes = loadStored<Record<string, StackMode>>(STACKING_KEY) ?? {}
  for (const { primary } of STACK_PAIRS) {
    if (primary in savedModes) stackModes.value[primary] = savedModes[primary]
  }

  const names = computed<Record<string, string>>(() => {
    const all: Record<string, string> = {
      status: t('requestLog.status'),
      initialTime: t('requestLog.time'),
      firstTokenDurationMs: t('requestLog.timing'),
      providerName: t('requestLog.channel'),
      model: t('requestLog.model'),
      apiKeyId: t('requestLog.apiKey'),
      clientId: t('requestLog.client'),
      sessionId: t('requestLog.session'),
      tokens: t('requestLog.tokens'),
      price: t('requestLog.price')
    }
    if (!showChannel.value) delete all.providerName
    return all
  })

  const isAvailable = (column: string) => visibility.value[column] && column in names.value

  const isStacked = (primary: string): boolean => {
    const pair = STACK_PAIRS.find(({ primary: column }) => column === primary)
    if (!pair || !isAvailable(primary) || !visibility.value[pair.secondary]) return false
    const mode = stackModes.value[primary]
    return mode === 'stacked' || (mode === 'responsive' && viewportWidth.value <= RESPONSIVE_STACK_WIDTH)
  }
  const isShownInPrimary = (column: string) =>
    STACK_PAIRS.some(({ primary, secondary }) => secondary === column && isStacked(primary))

  const headers = computed(() =>
    COLUMNS.filter(column => isAvailable(column) && !isShownInPrimary(column)).map(column => ({
      title: names.value[column],
      key: column,
      sortable: false,
      width: `${widths.value[column]}px`
    }))
  )

  const stackPairs = computed(() =>
    STACK_PAIRS.filter(({ primary }) => isAvailable(primary)).map(({ primary, secondary }) => ({
      primary,
      label: `${names.value[primary]} + ${names.value[secondary]}`,
      mode: stackModes.value[primary]
    }))
  )

  const toggleVisibility = (column: string) => {
    const visible = Object.values(visibility.value).filter(Boolean).length
    if (visible <= 1 && visibility.value[column]) return // the table needs one column
    visibility.value[column] = !visibility.value[column]
    saveVisibility()
  }
  const showAll = () => {
    visibility.value = { ...ALL_VISIBLE }
    saveVisibility()
  }

  const saveStackModes = () => saveStored(STACKING_KEY, stackModes.value)
  const setStackMode = (primary: string, mode: StackMode) => {
    stackModes.value[primary] = mode
    saveStackModes()
  }
  const resetStackModes = () => {
    stackModes.value = { ...DEFAULT_STACK_MODES }
    saveStackModes()
  }

  return {
    headers,
    names,
    visibility,
    toggleVisibility,
    showAll,
    startResize,
    resetWidths,
    isStacked,
    stackPairs,
    setStackMode,
    resetStackModes
  }
}

export type LogColumns = UnwrapNestedRefs<ReturnType<typeof useLogColumns>>
