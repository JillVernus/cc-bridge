import { afterEach, beforeEach, expect, spyOn, test } from 'bun:test'
import { ref } from 'vue'
import { installBrowser, mountComposable } from '../../test/browser'
import { api } from '../services/api'
import { useUserAliases } from './useUserAliases'

let browser: ReturnType<typeof installBrowser>
let load: ReturnType<typeof spyOn<typeof api, 'getUserAliases'>>
let moveToBackend: ReturnType<typeof spyOn<typeof api, 'importUserAliases'>>
beforeEach(() => {
  browser = installBrowser()
  load = spyOn(api, 'getUserAliases').mockResolvedValue({ user_a: 'Laptop' })
  moveToBackend = spyOn(api, 'importUserAliases')
})
afterEach(() => {
  load.mockRestore()
  moveToBackend.mockRestore()
  browser.restore()
})

const open = async (isAdmin = true) => {
  const [aliases] = mountComposable(() => useUserAliases(ref(isAdmin)))
  await Bun.sleep(0)
  return aliases
}

test('loads the names for admins only', async () => {
  expect((await open()).names.value).toEqual({ user_a: 'Laptop' })
  expect(load).toHaveBeenCalledTimes(1)
  expect((await open(false)).names.value).toEqual({})
  expect(load).toHaveBeenCalledTimes(1)
})

test('moves the names of this browser to the backend once', async () => {
  browser.storage.set('requestlog-user-aliases', '{"user_b":"Desk"}')
  moveToBackend.mockResolvedValue({ imported: 1 } as never)
  await open()
  expect(moveToBackend).toHaveBeenCalledWith({ user_b: 'Desk' })
  expect(browser.storage.has('requestlog-user-aliases')).toBe(false)
})

test('keeps the names of this browser, and shows them, while the backend fails', async () => {
  browser.storage.set('requestlog-user-aliases', '{"user_b":"Desk"}')
  moveToBackend.mockRejectedValue(new Error('down'))
  load.mockRejectedValue(new Error('down'))
  expect((await open()).names.value).toEqual({ user_b: 'Desk' })
  expect(browser.storage.has('requestlog-user-aliases')).toBe(true)
})

test('a name is taken if another client has it', async () => {
  const { isTaken } = await open()
  expect(isTaken(' laptop ', 'user_b')).toBe(true)
  expect(isTaken('Laptop', 'user_a')).toBe(false)
  expect(isTaken('Desk', 'user_b')).toBe(false)
})
