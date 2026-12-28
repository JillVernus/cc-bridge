import { afterEach, beforeEach, expect, test } from 'bun:test'
import { installBrowser, mountComposable } from '../../test/browser'
import { useToasts } from './useToasts'
import { useUiVersion } from './useUiVersion'

const newUi = { name: 'NewUi' }
const originalSessionStorage = globalThis.sessionStorage
let browser: ReturnType<typeof installBrowser>
let loads: number
let reloads: number
let isMissing: boolean
beforeEach(() => {
  browser = installBrowser()
  // Survives a reload, like the localStorage of the test browser.
  const session = new Map<string, string>()
  globalThis.sessionStorage = {
    getItem: (key: string) => session.get(key) ?? null,
    setItem: (key: string, value: string) => session.set(key, value),
    removeItem: (key: string) => session.delete(key)
  } as unknown as Storage
  loads = reloads = 0
  isMissing = false
})
afterEach(() => {
  globalThis.sessionStorage = originalSessionStorage
  browser.restore()
})

const visit = async () => {
  const [ui] = mountComposable(() =>
    useUiVersion({
      load: async () => {
        loads++
        if (isMissing) throw new TypeError('Failed to fetch dynamically imported module')
        return newUi
      },
      reload: () => reloads++
    })
  )
  await Bun.sleep(1)
  return ui
}

test('starts with the classic UI, without loading the new one', async () => {
  const ui = await visit()
  expect([ui.shown.value, loads]).toEqual(['classic', 0])
})

test('the choice and its theme are kept, and going back leaves the classic theme alone', async () => {
  browser.storage.set('themeOption', 'retro-light')
  await (await visit()).chooseNew('light')

  const next = await visit()
  expect([next.shown.value, next.newUi.value, next.newUiTheme.value]).toEqual(['new', newUi, 'light'])
  next.setNewUiTheme('dark')
  next.chooseClassic()
  expect(next.shown.value).toBe('classic')

  const last = await visit()
  expect([last.shown.value, last.newUiTheme.value]).toEqual(['classic', 'dark'])
  expect(browser.storage.get('themeOption')).toBe('retro-light')
})

test('a portal user gets the classic UI, but the choice of the admin stays', async () => {
  browser.storage.set('uiVersion', 'new')
  const ui = await visit()
  ui.showClassic()
  expect(ui.shown.value).toBe('classic')
  expect((await visit()).shown.value).toBe('new')
})

test('files that are gone after a deploy are found by one reload', async () => {
  isMissing = true
  const oldTab = await visit()
  await oldTab.chooseNew('dark')
  expect([oldTab.shown.value, reloads]).toEqual(['classic', 1])

  isMissing = false
  expect((await visit()).shown.value).toBe('new')

  // The next deploy gets its own reload.
  isMissing = true
  await visit()
  expect(reloads).toBe(2)
})

test('if the reload does not help, the classic UI is shown with a message instead of reloading forever', async () => {
  isMissing = true
  browser.storage.set('uiVersion', 'new')
  expect((await visit()).shown.value).toBe(null)
  expect((await visit()).shown.value).toBe('classic')
  expect(reloads).toBe(1)
  expect(useToasts().toasts.value.at(-1)?.message).toBe('The new UI could not be loaded. Please try again.')
})

test('without session storage it does not reload, because it could not tell when to stop', async () => {
  isMissing = true
  browser.storage.set('uiVersion', 'new')
  globalThis.sessionStorage = {
    getItem: () => {
      throw new Error('denied')
    }
  } as unknown as Storage
  expect((await visit()).shown.value).toBe('classic')
  expect(reloads).toBe(0)
})
