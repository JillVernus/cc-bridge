import { afterEach, beforeEach, expect, spyOn, test } from 'bun:test'
import { reactive, ref } from 'vue'
import { useLogColumns } from './useLogColumns'

const originalStorage = globalThis.localStorage
let storage: Map<string, string>
let warn: ReturnType<typeof spyOn>

beforeEach(() => {
  storage = new Map()
  Object.assign(globalThis, {
    localStorage: {
      getItem: (key: string) => storage.get(key) ?? null,
      setItem: (key: string, value: string) => storage.set(key, value)
    }
  })
  warn = spyOn(console, 'warn').mockImplementation(() => {}) // onUnmounted outside a component
})
afterEach(() => {
  Object.assign(globalThis, { localStorage: originalStorage })
  warn.mockRestore()
})

const setup = ({ admin = true, width = 1440 } = {}) => {
  const showChannel = ref(admin)
  const viewportWidth = ref(width)
  const columns = reactive(useLogColumns({ showChannel, viewportWidth }))
  return { columns, showChannel, viewportWidth, keys: () => columns.headers.map(header => header.key) }
}
const saved = (key: string) => JSON.parse(storage.get(`requestlog-column-${key}`) ?? 'null')

test('shows every column to admins, and no channel to other users', () => {
  const { columns, keys, showChannel } = setup()
  expect(keys()).toEqual([
    'initialTime',
    'firstTokenDurationMs',
    'providerName',
    'model',
    'apiKeyId',
    'clientId',
    'sessionId',
    'tokens',
    'price',
    'status'
  ])
  expect(columns.headers[2]).toEqual({ title: 'Channel', key: 'providerName', sortable: false, width: '220px' })
  expect(columns.stackPairs.map(pair => pair.label)).toEqual(['Channel + Model', 'Client + Session'])

  columns.setStackMode('providerName', 'stacked')
  showChannel.value = false
  expect(keys()).toContain('model')
  expect(keys()).not.toContain('providerName')
  expect(columns.names).not.toHaveProperty('providerName')
  expect(columns.stackPairs.map(pair => pair.primary)).toEqual(['clientId'])
})

test('hides columns and remembers it, but keeps the last one', () => {
  const { columns, keys } = setup()
  for (const column of Object.keys(columns.names)) columns.toggleVisibility(column)
  expect(keys()).toEqual(['price'])
  expect(setup().keys()).toEqual(['price'])
  columns.showAll()
  expect(setup().keys()).toHaveLength(10)
})

test('shows a stacked column inside the other one', () => {
  const { columns, keys, viewportWidth } = setup()
  columns.setStackMode('providerName', 'stacked')
  columns.setStackMode('clientId', 'responsive')
  expect(saved('stacking')).toEqual({ providerName: 'stacked', clientId: 'responsive' })
  expect(columns.isStacked('providerName')).toBe(true)
  expect(keys()).not.toContain('model')
  expect(keys()).toContain('sessionId')
  viewportWidth.value = 960
  expect(keys()).not.toContain('sessionId')

  // Without its second column there is nothing to stack, without its first the second stands alone.
  columns.toggleVisibility('model')
  expect(columns.isStacked('providerName')).toBe(false)
  columns.toggleVisibility('model')
  columns.toggleVisibility('providerName')
  expect(keys()).toContain('model')

  expect(setup().columns.stackPairs).toEqual([{ primary: 'clientId', label: 'Client + Session', mode: 'responsive' }])
  columns.resetStackModes()
  expect(columns.isStacked('clientId')).toBe(false)
})

test('takes over settings saved by older versions', () => {
  storage.set('requestlog-column-visibility', '{"inputTokens":false,"outputTokens":false,"tps":true,"model":false}')
  storage.set('requestlog-column-widths', '{"inputTokens":60,"initialTime":140,"model":300}')
  storage.set('requestlog-column-stacking', '{"clientId":"stacked","initialTime":"stacked"}')
  const { columns, keys } = setup()
  expect(keys()).toEqual(['initialTime', 'firstTokenDurationMs', 'providerName', 'apiKeyId', 'clientId', 'price', 'status'])
  expect(columns.headers[0].width).toBe('90px')
  expect(saved('visibility')).toMatchObject({ tokens: false, firstTokenDurationMs: true, model: false })
  expect(saved('widths')).toMatchObject({ tokens: 160, model: 300, initialTime: 90 })
})
