import { afterEach, beforeEach, expect, spyOn, test } from 'bun:test'
import { installBrowser, mountComposable } from '../../test/browser'
import { api, ApiError, type CurrentUser } from '../services/api'
import { usePortalSession } from './usePortalSession'
import { useToasts } from './useToasts'

const admin: CurrentUser = { id: 'a', username: 'admin', role: 'admin', status: 'active' }
const bob: CurrentUser = { id: 'b', username: 'bob', role: 'user', status: 'active' }
const unauthorized = () => new ApiError('Unauthorized', 401, {})

let browser: ReturnType<typeof installBrowser>
let spies: { mockRestore: () => void }[]
let me: () => Promise<CurrentUser>
let login: (username: string, password: string) => Promise<CurrentUser>
let invalidate: () => void
beforeEach(() => {
  browser = installBrowser()
  me = async () => admin
  login = async () => admin
  spies = [
    spyOn(api, 'getMe').mockImplementation(() => me()),
    spyOn(api, 'login').mockImplementation((username, password) => login(username, password)),
    spyOn(api, 'logout').mockImplementation(async () => {
      throw new Error('offline')
    }),
    spyOn(api, 'getVersion').mockImplementation((async () => ({ version: 'v1' })) as never),
    spyOn(api, 'onAuthInvalidated').mockImplementation(listener => {
      invalidate = listener
      return () => {}
    })
  ]
})
afterEach(() => {
  for (const spy of spies) spy.mockRestore()
  browser.restore()
})

const open = async () => {
  let ended = 0
  const [session, app] = mountComposable(() => usePortalSession({ onEnd: () => ended++ }))
  const before = session.isChecked.value
  await Bun.sleep(1)
  return { ...session, app, before, ended: () => ended }
}

test('continues an existing session, and only then knows whether a login is needed', async () => {
  const session = await open()
  expect([session.before, session.isChecked.value]).toEqual([false, true])
  expect([session.isSignedIn.value, session.isAdmin.value, session.version.value]).toEqual([true, true, 'v1'])
})

test('without a session a login is needed, which does not count as the end of one', async () => {
  me = async () => {
    throw unauthorized()
  }
  const session = await open()
  expect([session.isChecked.value, session.isSignedIn.value]).toEqual([true, false])
  expect(session.loginMessage.value).toBe('Please sign in to continue')
  expect(session.ended()).toBe(0)

  const tried: string[][] = []
  login = async (...credentials) => {
    tried.push(credentials)
    if (tried.length === 1) throw unauthorized()
    return bob
  }
  await session.login({ username: 'bob', password: 'wrong' })
  expect([session.isSignedIn.value, session.loginMessage.value]).toEqual([false, 'Invalid username or password'])
  await session.login({ username: 'bob', password: 'right' })
  expect(tried).toEqual([
    ['bob', 'wrong'],
    ['bob', 'right']
  ])
  expect([session.isSignedIn.value, session.isAdmin.value, session.loginMessage.value]).toEqual([true, false, ''])
  // Portal users are not told the version.
  expect(session.version.value).toBe('')
})

test('logging out ends the session even if the server cannot be reached', async () => {
  const session = await open()
  await session.logout()
  expect([session.isSignedIn.value, session.version.value, session.ended()]).toEqual([false, '', 1])
  expect(session.loginMessage.value).toBe('Please sign in to continue')
  expect(useToasts().toasts.value.at(-1)?.message).toBe('Logged out safely')
})

test('a session that expired ends, other errors are only shown', async () => {
  const session = await open()
  session.reportError(new Error('Disk full'))
  session.reportError(new ApiError('Forbidden', 403, { error: 'not your channel' }))
  expect(session.ended()).toBe(0)
  expect(useToasts().toasts.value.at(-2)?.message).toBe('Error: Disk full')

  session.reportError(new ApiError('Forbidden', 403, { message: 'Invalid or missing CSRF token' }))
  expect([session.isSignedIn.value, session.ended()]).toEqual([false, 1])
  expect(session.loginMessage.value).toBe('Your session expired. Please sign in again.')
  invalidate()
  expect(session.ended()).toBe(2)
})
