import { afterEach, beforeEach, describe, expect, spyOn, test } from 'bun:test'
import { effectScope, ref } from 'vue'
import { useColumnWidths } from './useColumnWidths'
import { useLogPanels } from './useLogPanels'
import { usePointerResize } from './usePointerResize'

const original = { document: globalThis.document, localStorage: globalThis.localStorage }
let page: EventTarget & { body: { style: Record<string, string> } }
let storage: Map<string, string>
let warn: ReturnType<typeof spyOn>

beforeEach(() => {
  page = Object.assign(new EventTarget(), { body: { style: {} } })
  storage = new Map()
  const localStorage = {
    getItem: (key: string) => storage.get(key) ?? null,
    setItem: (key: string, value: string) => storage.set(key, value)
  }
  Object.assign(globalThis, { document: page, localStorage })
  warn = spyOn(console, 'warn').mockImplementation(() => {}) // onUnmounted outside a component
})
afterEach(() => {
  Object.assign(globalThis, original)
  warn.mockRestore()
})

const pointer = (type: string, pageX = 0) => Object.assign(new Event(type), { pageX })
const press = (pageX: number, currentTarget: unknown = null) =>
  ({ pageX, pointerId: 7, currentTarget, preventDefault() {} }) as unknown as PointerEvent
const drag = (distance: number) => {
  page.dispatchEvent(pointer('pointermove', 100 + distance))
  page.dispatchEvent(pointer('pointerup'))
}
const saved = (key: string) => JSON.parse(storage.get(key) ?? 'null')

describe('usePointerResize', () => {
  for (const end of ['pointerup', 'pointercancel']) {
    test(`follows the captured pointer until ${end}`, () => {
      const calls: string[] = []
      const handle = {
        setPointerCapture: (id: number) => calls.push(`capture ${id}`),
        releasePointerCapture: (id: number) => calls.push(`release ${id}`)
      }
      const { startPointerResize } = usePointerResize()
      startPointerResize(press(100, handle), {
        onMove: distance => calls.push(`move ${distance}`),
        onStop: () => calls.push('stop')
      })
      expect(page.body.style).toEqual({ cursor: 'col-resize', userSelect: 'none' })
      page.dispatchEvent(pointer('pointermove', 130))
      page.dispatchEvent(pointer('pointermove', 80))
      page.dispatchEvent(pointer(end))
      page.dispatchEvent(pointer('pointermove', 500))
      expect(calls).toEqual(['capture 7', 'move 30', 'move -20', 'release 7', 'stop'])
      expect(page.body.style).toEqual({ cursor: '', userSelect: '' })
    })
  }

  test('works when the browser refuses to capture the pointer', () => {
    const refuse = () => {
      throw new Error('not capturable')
    }
    const moves: number[] = []
    const { startPointerResize } = usePointerResize()
    startPointerResize(press(100, { setPointerCapture: refuse, releasePointerCapture: refuse }), {
      onMove: distance => moves.push(distance),
      onStop: () => moves.push(-1)
    })
    drag(5)
    expect(moves).toEqual([5, -1])
  })
})

describe('useColumnWidths', () => {
  const options = { storageKey: 'widths', defaults: { a: 100, b: 80 }, minWidth: 50, maxWidth: 400 }

  test('resizes one column within its limits and saves it after the drag', () => {
    const { widths, startResize, reset } = useColumnWidths(options)
    startResize(press(100), 'a')
    page.dispatchEvent(pointer('pointermove', 140))
    expect(widths.value).toEqual({ a: 140, b: 80 })
    expect(saved('widths')).toBeNull()
    page.dispatchEvent(pointer('pointermove', -900))
    expect(widths.value.a).toBe(50)
    drag(900)
    expect(widths.value.a).toBe(400)
    expect(saved('widths')).toEqual({ a: 400, b: 80 })
    reset()
    expect(saved('widths')).toEqual({ a: 100, b: 80 })
  })

  test('starts with the saved widths, and saves them again once migrated', () => {
    storage.set('widths', '{"a":120,"former":30}')
    expect(useColumnWidths(options).widths.value).toEqual({ a: 120, b: 80 })
    useColumnWidths({ ...options, migrate: ({ a }) => ({ b: a }) })
    expect(saved('widths')).toEqual({ a: 100, b: 120 })
  })

  test('uses the defaults when the saved value cannot be read', () => {
    const error = spyOn(console, 'error').mockImplementation(() => {})
    storage.set('widths', '{broken')
    expect(useColumnWidths(options).widths.value).toEqual(options.defaults)
    error.mockRestore()
  })
})

describe('useLogPanels', () => {
  const setup = () => effectScope().run(() => useLogPanels(ref({ offsetWidth: 1000 } as HTMLElement)))!
  const shown = (panels: ReturnType<typeof setup>) => [panels.summaryWidth.value, panels.dateFilterWidth.value]

  test('moves width between the summary and the date filter, at least 10% for the filter', () => {
    const panels = setup()
    expect(shown(panels)).toEqual([84, 16])
    panels.startResize(press(100))
    drag(-40)
    expect(shown(panels)).toEqual([80, 20])
    const expected = { summary: 42, reserved: 38, dateFilter: 20 }
    expect(saved('requestlog-panel-widths')).toEqual(expected)
    expect(saved('requestlog-panel-widths-expanded')).toEqual(expected)
    panels.startResize(press(100))
    drag(900)
    expect(shown(panels)).toEqual([90, 10])
    panels.startResize(press(100))
    drag(-900)
    expect(shown(panels)).toEqual([52, 48])
  })

  test('gives the summary the width of the collapsed filter, also after a reload', () => {
    const panels = setup()
    panels.startResize(press(100))
    drag(-40)
    panels.toggleCollapsed()
    expect(panels.collapsed.value).toBe(true)
    expect(shown(panels)[0]).toBeCloseTo(99)
    expect(panels.dateFilterWidth.value).toBe(1)

    const reloaded = setup()
    expect(reloaded.collapsed.value).toBe(true)
    expect(shown(reloaded)[0]).toBeCloseTo(99)
    reloaded.toggleCollapsed()
    expect(shown(reloaded)).toEqual([80, 20])
    expect(setup().collapsed.value).toBe(false)
  })

  test('ignores unusable saved widths', () => {
    storage.set('requestlog-datefilter-collapsed', 'true')
    storage.set('requestlog-panel-widths-expanded', '{"summary":0,"reserved":0,"dateFilter":0}')
    const panels = setup()
    panels.toggleCollapsed()
    expect(shown(panels)).toEqual([84, 16])
  })
})
