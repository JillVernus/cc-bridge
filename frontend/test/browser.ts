// The parts of a browser that the composables use, for tests.
import { spyOn } from 'bun:test'
import { createRenderer, h, type App } from 'vue'

const setGlobals = (values: Record<string, unknown>) => {
  const names = Object.keys(values)
  const before = Object.fromEntries(names.map(name => [name, Reflect.get(globalThis, name)]))
  Object.assign(globalThis, values)
  return () => Object.assign(globalThis, before)
}

export class FakeEventSource extends EventTarget {
  static opened: FakeEventSource[] = []
  static get current() {
    return FakeEventSource.opened[FakeEventSource.opened.length - 1]
  }
  onopen: (() => void) | null = null
  onerror: ((error: unknown) => void) | null = null
  closed = false
  constructor(readonly url: string) {
    super()
    FakeEventSource.opened.push(this)
  }
  close() {
    this.closed = true
  }
  emit(type: string, data: unknown) {
    this.dispatchEvent(new MessageEvent(type, { data: JSON.stringify({ type, data }) }))
  }
}

export const installBrowser = () => {
  const storage = new Map<string, string>()
  const page = Object.assign(new EventTarget(), {
    visibilityState: 'visible',
    body: { style: {} as Record<string, string> }
  })
  FakeEventSource.opened = []
  const restoreGlobals = setGlobals({
    document: page,
    window: { location: { protocol: 'http:', host: 'bridge.example' } },
    localStorage: {
      getItem: (key: string) => storage.get(key) ?? null,
      setItem: (key: string, value: string) => storage.set(key, value),
      removeItem: (key: string) => storage.delete(key)
    },
    EventSource: FakeEventSource,
    Document: class {}, // `v-model` asks for them
    ShadowRoot: class {}
  })
  const silenced = (['log', 'warn', 'error'] as const).map(level => spyOn(console, level).mockImplementation(() => {}))
  return {
    page,
    storage,
    stored: (key: string) => JSON.parse(storage.get(key) ?? 'null'),
    setVisible: (visible: boolean) => {
      page.visibilityState = visible ? 'visible' : 'hidden'
      page.dispatchEvent(new Event('visibilitychange'))
    },
    restore: () => {
      silenced.forEach(spy => spy.mockRestore())
      restoreGlobals()
    }
  }
}

const renderer = createRenderer<object, object>({
  patchProp() {},
  insert() {},
  remove() {},
  setText() {},
  setElementText() {},
  createElement: () => ({}),
  createText: () => ({}),
  createComment: () => ({}),
  parentNode: () => null,
  nextSibling: () => null
})

// Runs a composable inside a mounted component, so that its lifecycle hooks work.
export const mountComposable = <T>(use: () => T): [T, App] => {
  let result!: T
  const app = renderer.createApp({
    setup() {
      result = use()
      return () => h('div')
    }
  })
  app.mount({})
  return [result, app]
}
