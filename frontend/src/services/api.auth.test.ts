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

    await expect(api.getChannels('messages')).rejects.toMatchObject({ status: 401 })
    expect(reasons).toEqual(['unauthorized'])
    unsubscribe()
  })

  test('notifies listeners for CSRF-shaped 403 responses only', async () => {
    const reasons: string[] = []
    const unsubscribe = api.onAuthInvalidated(reason => reasons.push(reason))

    globalThis.fetch = mock(async () =>
      jsonResponse({ error: 'Forbidden', message: 'Invalid or missing CSRF token' }, { status: 403 })
    ) as typeof fetch
    await expect(api.getChannels('messages')).rejects.toMatchObject({ status: 403 })

    globalThis.fetch = mock(async () =>
      jsonResponse({ error: 'Forbidden', message: 'Admin privileges required' }, { status: 403 })
    ) as typeof fetch
    await expect(api.getChannels('messages')).rejects.toMatchObject({ status: 403 })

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

  test('log and report scope query params are sent only for admin users', async () => {
    const calls: string[] = []
    globalThis.fetch = mock(async (input: RequestInfo | URL) => {
      const url = String(input)
      calls.push(url)
      if (url.endsWith('/auth/login')) {
        const username = calls.filter(call => call.endsWith('/auth/login')).length === 1 ? 'admin' : 'user'
        return jsonResponse({
          user: {
            id: `${username}-1`,
            username,
            role: username === 'admin' ? 'admin' : 'user',
            status: 'active'
          },
          csrfToken: `csrf-${username}`
        })
      }
      return jsonResponse({})
    }) as typeof fetch

    await api.login('admin', 'secret')
    await api.getRequestLogs({ scope: 'all' })
    await api.getRequestLogStats({ scope: 'admin' })
    await api.getReportStats('2026-07-01T00:00:00Z', '2026-07-02T00:00:00Z', undefined, 'all')
    await api.getReportDailyStats('2026-07-01T00:00:00Z', '2026-07-02T00:00:00Z', undefined, 'admin')
    await api.getStatsHistory('1h', undefined, undefined, undefined, 'all')
    await api.getProviderStatsHistory('1h', undefined, undefined, undefined, 'admin')
    await api.getActiveSessions(undefined, 'all')

    await api.login('user', 'secret')
    await api.getRequestLogs({ scope: 'all' })
    await api.getReportStats('2026-07-01T00:00:00Z', '2026-07-02T00:00:00Z', undefined, 'all')
    await api.getActiveSessions(undefined, 'all')

    expect(calls).toContain('/api/logs?scope=all')
    expect(calls).toContain('/api/logs/stats?scope=admin')
    expect(calls).toContain('/api/logs/stats?from=2026-07-01T00%3A00%3A00Z&to=2026-07-02T00%3A00%3A00Z&scope=all')
    expect(calls).toContain(
      '/api/logs/stats/daily?from=2026-07-01T00%3A00%3A00Z&to=2026-07-02T00%3A00%3A00Z&scope=admin'
    )
    expect(calls).toContain('/api/logs/stats/history?duration=1h&scope=all')
    expect(calls).toContain('/api/logs/providers/stats/history?duration=1h&scope=admin')
    expect(calls).toContain('/api/logs/sessions/active?scope=all')
    expect(calls.slice(-3)).toEqual([
      '/api/logs',
      '/api/logs/stats?from=2026-07-01T00%3A00%3A00Z&to=2026-07-02T00%3A00%3A00Z',
      '/api/logs/sessions/active'
    ])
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
      if (String(input).endsWith('/users/user-1/permissions')) {
        return jsonResponse({
          user: {
            id: 'user-1',
            username: 'user',
            role: 'user',
            status: 'active',
            allowedEndpoints: ['messages'],
            allowedModels: ['gpt-*']
          }
        })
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
    await api.setUserPermissions('user-1', { allowedEndpoints: ['messages'], allowedModels: ['gpt-*'] })
    await api.disableUser('user-1')
    await api.enableUser('user-1')
    await api.resetUserPassword('user-1', 'new-secret')
    await api.revokeUserSessions('user-1')

    expect(calls.map(call => call.url)).toEqual([
      '/api/auth/login',
      '/api/users',
      '/api/users',
      '/api/users/user-1/role',
      '/api/users/user-1/permissions',
      '/api/users/user-1/disable',
      '/api/users/user-1/enable',
      '/api/users/user-1/reset-password',
      '/api/users/user-1/revoke-sessions'
    ])
    expect(calls[2].init?.method).toBe('POST')
    expect(calls[3].init?.method).toBe('PUT')
    expect(JSON.parse(String(calls[3].init?.body))).toEqual({ role: 'admin' })
    expect(calls[4].init?.method).toBe('PUT')
    expect(JSON.parse(String(calls[4].init?.body))).toEqual({
      allowedEndpoints: ['messages'],
      allowedModels: ['gpt-*']
    })
    expect(JSON.parse(String(calls[7].init?.body))).toEqual({ password: 'new-secret' })
    expect((calls[8].init?.headers as Record<string, string>)['X-CSRF-Token']).toBe('csrf-users')
  })

  test('credit API methods call the expected routes with query params and CSRF body', async () => {
    const calls: Array<{ url: string; init?: RequestInit }> = []
    globalThis.fetch = mock(async (input: RequestInfo | URL, init?: RequestInit) => {
      calls.push({ url: String(input), init })
      if (String(input).endsWith('/auth/login')) {
        return jsonResponse({
          user: { id: 'admin-1', username: 'admin', role: 'admin', status: 'active' },
          csrfToken: 'csrf-credit'
        })
      }
      if (String(input).includes('/credits/me')) {
        return jsonResponse({
          account: { userId: 'admin-1', balance: 12.5, unlimited: false },
          transactions: []
        })
      }
      if (String(input).includes('/credits/transactions')) {
        return jsonResponse({
          account: { userId: 'user-1' },
          transactions: [],
          total: 0,
          hasMore: false
        })
      }
      return jsonResponse({
        transaction: {
          id: 'txn-1',
          userId: 'user-1',
          type: 'grant',
          amount: 25,
          balanceBefore: 0,
          balanceAfter: 25,
          createdAt: '2026-07-05T00:00:00Z'
        }
      })
    }) as typeof fetch

    await api.login('admin', 'secret')
    await api.getCreditSummary()
    await api.listCreditTransactions({ userId: 'user-1', type: 'grant', limit: 25, offset: 50 })
    await api.listCreditTransactions()
    await api.grantUserCredit('user/id', { amount: 25, remark: 'monthly grant' })

    expect(calls.map(call => call.url)).toEqual([
      '/api/auth/login',
      '/api/credits/me',
      '/api/credits/transactions?userId=user-1&type=grant&limit=25&offset=50',
      '/api/credits/transactions',
      '/api/users/user%2Fid/credits'
    ])
    expect(calls[4].init?.method).toBe('POST')
    expect(JSON.parse(String(calls[4].init?.body))).toEqual({ amount: 25, remark: 'monthly grant' })
    expect((calls[4].init?.headers as Record<string, string>)['X-CSRF-Token']).toBe('csrf-credit')
  })

  test('credit DTOs and CurrentUser credit fields are declared', async () => {
    const files = ['./types/account.ts', './types/billing.ts']
    const source = (await Promise.all(files.map(file => Bun.file(new URL(file, import.meta.url)).text()))).join('\n')

    expect(source).toContain('export interface CreditTransaction')
    expect(source).toContain("type: 'grant' | 'debit'")
    expect(source).toContain('export interface CreditSummary')
    expect(source).toContain('export interface GrantCreditRequest')
    expect(source).toContain('allowedEndpoints?: string[]')
    expect(source).toContain('allowedModels?: string[]')
    expect(source).toContain('creditBalance?: number')
    expect(source).toContain('creditUnlimited?: boolean')
  })

  test('invoice settings and user billing methods use CSRF and FormData without JSON content-type', async () => {
    const calls: Array<{ url: string; init?: RequestInit }> = []
    globalThis.fetch = mock(async (input: RequestInfo | URL, init?: RequestInit) => {
      calls.push({ url: String(input), init })
      const url = String(input)
      if (url.endsWith('/auth/login')) {
        return jsonResponse({
          user: { id: 'admin-1', username: 'admin', role: 'admin', status: 'active' },
          csrfToken: 'csrf-invoice'
        })
      }
      if (url.endsWith('/users/user-1/billing')) {
        return jsonResponse({
          user: {
            id: 'user-1',
            username: 'user',
            role: 'user',
            status: 'active',
            billingCompanyName: 'Client Co',
            billingAddress: 'Line 1',
            billingAttn: 'Alice'
          }
        })
      }
      return jsonResponse({
        companyName: 'Provider Co',
        currency: 'USD',
        currencyPerCredit: '0.13',
        allowUserSelfIssue: true,
        paymentMethod: 'online',
        bankName: 'Test Bank',
        bankCode: '016',
        branchCode: '478',
        accountNumber: '123',
        accountHolder: 'Provider Co',
        onlinePaymentUrl: 'https://pay.example.com',
        onlinePaymentMessage: 'Accept Alipay & WeChat Pay',
        hasLogo: true,
        hasStamp: false,
        hasQr: true
      })
    }) as typeof fetch

    await api.login('admin', 'secret')
    await api.setUserBillingProfile('user-1', { companyName: 'Client Co', address: 'Line 1', attn: 'Alice' })
    await api.getInvoiceSettings()
    await api.updateInvoiceSettings({
      companyName: 'Provider Co',
      currency: 'USD',
      currencyPerCredit: '0.13',
      allowUserSelfIssue: true,
      paymentMethod: 'online',
      bankName: 'Test Bank',
      bankCode: '016',
      branchCode: '478',
      accountNumber: '123',
      accountHolder: 'Provider Co',
      onlinePaymentUrl: 'https://pay.example.com',
      onlinePaymentMessage: 'Accept Alipay & WeChat Pay'
    })
    const file = new File([new Uint8Array([137, 80, 78, 71])], 'logo.png', { type: 'image/png' })
    await api.uploadInvoiceAsset('logo', file)
    await api.deleteInvoiceAsset('logo')
    await api.uploadInvoiceAsset('qr', file)
    await api.issueInvoice('500')
    await api.issueInvoice('1000', 'user-1')

    expect(calls.map(call => call.url)).toEqual([
      '/api/auth/login',
      '/api/users/user-1/billing',
      '/api/invoice/settings',
      '/api/invoice/settings',
      '/api/invoice/settings/assets/logo',
      '/api/invoice/settings/assets/logo',
      '/api/invoice/settings/assets/qr',
      '/api/invoices',
      '/api/invoices'
    ])
    expect(JSON.parse(String(calls[7].init?.body))).toEqual({ creditAmount: '500' })
    expect(JSON.parse(String(calls[8].init?.body))).toEqual({ creditAmount: '1000', userId: 'user-1' })
    expect(calls[1].init?.method).toBe('PUT')
    expect((calls[1].init?.headers as Record<string, string>)['X-CSRF-Token']).toBe('csrf-invoice')

    // FormData upload omits Content-Type so browser supplies multipart boundary, while keeping CSRF + credentials.
    const uploadHeaders = calls[4].init?.headers as Record<string, string>
    expect(calls[4].init?.method).toBe('POST')
    expect(calls[4].init?.body instanceof FormData).toBe(true)
    expect(uploadHeaders['Content-Type']).toBeUndefined()
    expect(uploadHeaders['X-CSRF-Token']).toBe('csrf-invoice')
    expect(calls[4].init?.credentials).toBe('include')

    expect(calls[5].init?.method).toBe('DELETE')
    expect((calls[5].init?.headers as Record<string, string>)['X-CSRF-Token']).toBe('csrf-invoice')
    expect(api.invoiceAssetURL('logo', 3)).toBe('/api/invoice/settings/assets/logo?v=3')
  })
})
