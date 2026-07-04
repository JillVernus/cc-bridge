import { afterEach, beforeEach, describe, expect, mock, test } from 'bun:test'
import { api, buildLogStreamURL } from './api'

const originalFetch = globalThis.fetch

const jsonResponse = (body: unknown, init?: ResponseInit) =>
  new Response(JSON.stringify(body), {
    headers: { 'Content-Type': 'application/json' },
    ...init
  })

describe('portal auth API service', () => {
  beforeEach(() => {
    api.clearAuth()
  })

  afterEach(() => {
    globalThis.fetch = originalFetch
    api.clearAuth()
  })

  test('builds a dev backend log stream URL without duplicating the origin or adding key auth', () => {
    const url = buildLogStreamURL({
      apiBase: 'http://localhost:3001/api',
      locationProtocol: 'http:',
      locationHost: 'localhost:5173',
      scope: 'admin'
    })

    expect(url).toBe('http://localhost:3001/api/logs/stream?scope=admin')
    expect(url).not.toContain('?key=')
  })

  test('builds same-origin log stream URLs for relative API bases', () => {
    expect(
      buildLogStreamURL({
        apiBase: '/api',
        locationProtocol: 'http:',
        locationHost: 'localhost:5173'
      })
    ).toBe('http://localhost:5173/api/logs/stream')

    expect(
      buildLogStreamURL({
        apiBase: '/api',
        locationProtocol: 'https:',
        locationHost: 'bridge.example.com',
        scope: 'all'
      })
    ).toBe('https://bridge.example.com/api/logs/stream?scope=all')
  })

  test('login posts credentials with cookie auth enabled and keeps CSRF in memory for mutations', async () => {
    const calls: Array<{ url: string; init?: RequestInit }> = []
    globalThis.fetch = mock(async (input: RequestInfo | URL, init?: RequestInit) => {
      calls.push({ url: String(input), init })
      if (String(input).endsWith('/auth/login')) {
        return jsonResponse({
          user: { id: 'user-1', username: 'alice', role: 'admin', status: 'active' },
          csrfToken: 'csrf-1'
        })
      }
      return jsonResponse({ ok: true })
    }) as typeof fetch

    const user = await api.login('alice', 'secret')
    await api.logout()

    expect(user).toEqual({ id: 'user-1', username: 'alice', role: 'admin', status: 'active' })
    expect(calls[0]).toMatchObject({ url: '/api/auth/login' })
    expect(calls[0].init?.credentials).toBe('include')
    expect(JSON.parse(String(calls[0].init?.body))).toEqual({ username: 'alice', password: 'secret' })
    expect(calls[1]).toMatchObject({ url: '/api/auth/logout' })
    expect((calls[1].init?.headers as Record<string, string>)['X-CSRF-Token']).toBe('csrf-1')
  })

  test('failed getMe clears the current user and surfaces an API error', async () => {
    globalThis.fetch = mock(async () => jsonResponse({ error: 'Unauthorized' }, { status: 401 })) as typeof fetch

    await expect(api.getMe()).rejects.toMatchObject({ status: 401 })
    expect(api.getCurrentUser()).toBeNull()
  })

  test('notifies listeners when a request receives 401', async () => {
    const reasons: string[] = []
    const unsubscribe = api.onAuthInvalidated(reason => reasons.push(reason))
    globalThis.fetch = mock(async () => jsonResponse({ error: 'Unauthorized' }, { status: 401 })) as typeof fetch

    await expect(api.getChannels()).rejects.toMatchObject({ status: 401 })
    expect(reasons).toEqual(['unauthorized'])
    unsubscribe()
  })

  test('notifies listeners for CSRF-shaped 403 responses only', async () => {
    const reasons: string[] = []
    const unsubscribe = api.onAuthInvalidated(reason => reasons.push(reason))

    globalThis.fetch = mock(async () =>
      jsonResponse({ error: 'Forbidden', message: 'Invalid or missing CSRF token' }, { status: 403 })
    ) as typeof fetch
    await expect(api.getChannels()).rejects.toMatchObject({ status: 403 })

    globalThis.fetch = mock(async () =>
      jsonResponse({ error: 'Forbidden', message: 'Admin privileges required' }, { status: 403 })
    ) as typeof fetch
    await expect(api.getChannels()).rejects.toMatchObject({ status: 403 })

    expect(reasons).toEqual(['csrf'])
    unsubscribe()
  })

  test('notifies listeners when CA certificate download receives an auth failure', async () => {
    const reasons: string[] = []
    const unsubscribe = api.onAuthInvalidated(reason => reasons.push(reason))
    globalThis.fetch = mock(async () =>
      jsonResponse({ error: 'Forbidden', message: 'Invalid or missing CSRF token' }, { status: 403 })
    ) as typeof fetch

    await expect(api.downloadForwardProxyCACert()).rejects.toThrow('Invalid or missing CSRF token')
    expect(reasons).toEqual(['csrf'])
    unsubscribe()
  })

  test('admin user management methods call the expected CSRF-protected routes', async () => {
    const calls: Array<{ url: string; init?: RequestInit }> = []
    globalThis.fetch = mock(async (input: RequestInfo | URL, init?: RequestInit) => {
      calls.push({ url: String(input), init })
      if (String(input).endsWith('/auth/login')) {
        return jsonResponse({
          user: { id: 'admin-1', username: 'admin', role: 'admin', status: 'active' },
          csrfToken: 'csrf-users'
        })
      }
      if (String(input).endsWith('/users')) {
        return jsonResponse({ users: [] })
      }
      if (String(input).endsWith('/users/user-1/enable') || String(input).endsWith('/users/user-1/disable')) {
        return jsonResponse({ user: { id: 'user-1', username: 'user', role: 'user', status: 'active' } })
      }
      if (String(input).endsWith('/users/user-1/role')) {
        return jsonResponse({ user: { id: 'user-1', username: 'user', role: 'admin', status: 'active' } })
      }
      if (String(input).endsWith('/users/user-1/reset-password')) {
        return jsonResponse({ user: { id: 'user-1', username: 'user', role: 'user', status: 'active' } })
      }
      if (String(input).endsWith('/users/user-1/revoke-sessions')) {
        return jsonResponse({ ok: true })
      }
      return jsonResponse({ user: { id: 'user-2', username: 'new-user', role: 'user', status: 'active' } })
    }) as typeof fetch

    await api.login('admin', 'secret')
    await api.listUsers()
    await api.createUser({ username: 'new-user', password: 'secret123', role: 'user' })
    await api.setUserRole('user-1', 'admin')
    await api.disableUser('user-1')
    await api.enableUser('user-1')
    await api.resetUserPassword('user-1', 'new-secret')
    await api.revokeUserSessions('user-1')

    expect(calls.map(call => call.url)).toEqual([
      '/api/auth/login',
      '/api/users',
      '/api/users',
      '/api/users/user-1/role',
      '/api/users/user-1/disable',
      '/api/users/user-1/enable',
      '/api/users/user-1/reset-password',
      '/api/users/user-1/revoke-sessions'
    ])
    expect(calls[2].init?.method).toBe('POST')
    expect(calls[3].init?.method).toBe('PUT')
    expect(JSON.parse(String(calls[3].init?.body))).toEqual({ role: 'admin' })
    expect(JSON.parse(String(calls[6].init?.body))).toEqual({ password: 'new-secret' })
    expect((calls[7].init?.headers as Record<string, string>)['X-CSRF-Token']).toBe('csrf-users')
  })
})
