import { computed, ref } from 'vue'
import { loadStored, saveStored } from '../../utils/storage'

const HIDDEN_KEY = 'newLogHiddenColumns'

// In table order. Narrow tables leave out some of them, see LogTable.vue.
const COLUMNS = [
  { id: 'time', always: true },
  { id: 'model', always: true },
  { id: 'channel' },
  { id: 'apiKey' },
  { id: 'client' },
  { id: 'session' },
  { id: 'firstToken', isNumber: true },
  { id: 'total', isNumber: true },
  { id: 'speed', isNumber: true },
  { id: 'tokens', isNumber: true },
  { id: 'cost', isNumber: true },
  { id: 'status', always: true, isNumber: true }
] as const satisfies { id: string; always?: boolean; isNumber?: boolean }[]
export type LogColumnId = (typeof COLUMNS)[number]['id']

// The columns of the log table that are shown. Remembered in this browser.
export const useShownColumns = () => {
  const hidden = ref<LogColumnId[]>(loadStored<LogColumnId[]>(HIDDEN_KEY) ?? [])
  const toggle = (id: LogColumnId) => {
    hidden.value = hidden.value.includes(id) ? hidden.value.filter(column => column !== id) : [...hidden.value, id]
    saveStored(HIDDEN_KEY, hidden.value)
  }
  return {
    columns: computed(() =>
      COLUMNS.filter(column => 'always' in column || !hidden.value.includes(column.id)).map(column => ({
        id: column.id as LogColumnId,
        isNumber: 'isNumber' in column
      }))
    ),
    choices: computed(() =>
      COLUMNS.filter(column => !('always' in column)).map(({ id }) => ({
        id: id as LogColumnId,
        shown: !hidden.value.includes(id)
      }))
    ),
    toggle
  }
}
export type LogColumn = { id: LogColumnId; isNumber: boolean }
