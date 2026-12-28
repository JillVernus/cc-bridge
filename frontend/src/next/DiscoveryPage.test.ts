import { afterEach, beforeEach, expect, test } from 'bun:test'
import { fakeApi, settle } from '../../test/api'
import { installBrowser } from '../../test/browser'
import { showPage, type PageNode } from '../../test/page'
import DiscoveryPage from './DiscoveryPage.vue'

const entry = (host: string, extra = {}) => ({
  host,
  port: '443',
  transport: 'connect',
  seenCount: 3,
  firstSeenAt: '2026-12-01T00:00:00Z',
  lastSeenAt: '2026-12-02T00:00:00Z',
  ...extra
})

let config: Record<string, unknown>
let browser: ReturnType<typeof installBrowser>
let server: ReturnType<typeof fakeApi>
let page: Awaited<ReturnType<typeof showPage>>
beforeEach(async () => {
  browser = installBrowser()
  config = { running: true, enabled: true, discoveryEnabled: true, interceptDomains: ['API.known.com'] }
  server = fakeApi(
    {
      getForwardProxyConfig: () => ({ ...config }),
      getForwardProxyDiscovery: {
        discoveryEnabled: true,
        entries: [
          entry('api.known.com', { seenCount: 9 }),
          entry('new.com', {
            lastSeenAt: '2026-12-28T00:00:00Z',
            lastMethod: 'POST',
            lastPath: '/v1/x',
            lastRequestHeaders: { Authorization: 'Bea***', Accept: '*/*' },
            lastRequestHeadersRaw: { Authorization: 'Bearer secret', Accept: '*/*' }
          })
        ]
      },
      updateForwardProxyConfig: (change: object) => Object.assign(config, change),
      clearForwardProxyDiscovery: { entries: [] }
    },
    ['updateForwardProxyConfig', 'clearForwardProxyDiscovery']
  )
  page = await showPage(DiscoveryPage)
  await settle()
})
afterEach(() => {
  page.close()
  server.restore()
  browser.restore()
})

const click = async (node: PageNode) => {
  await node.click()
  await settle()
}
const hosts = () => page.all('b').map(({ text }) => text)

test('the host seen last comes first', async () => {
  expect(hosts()).toEqual(['new.com', 'api.known.com'])
  await page.find('select').emit('update:modelValue', 'seen')
  expect(hosts()).toEqual(['api.known.com', 'new.com'])
})

test('a host is added to the current list of the server', async () => {
  config.interceptDomains = ['added-elsewhere.com']
  await click(page.find('td.buttons').find('button', 'Intercept'))
  expect(server.calls).toEqual([
    ['updateForwardProxyConfig', { enabled: true, interceptDomains: ['added-elsewhere.com', 'new.com'] }]
  ])
  expect(page.find('td.buttons').text).toBe('Intercepted')
})

test('keys are masked until they are asked for', async () => {
  await click(page.find('button', '2 headers'))
  expect(page.find('.detail').text).toContain('Bea***')
  await click(page.find('button', 'Show keys and cookies'))
  expect(page.find('.detail').text).toContain('Bearer secret')
})

test('clearing the list asks first', async () => {
  await click(page.find('button', 'Clear list'))
  expect(server.calls).toEqual([])
  await click(page.find('v-dialog').find('button.primary'))
  expect(hosts()).toEqual([])
})

test('recording can be turned off', async () => {
  await page.find('input').emit('update:modelValue', false)
  await settle()
  expect(server.calls).toEqual([['updateForwardProxyConfig', { discoveryEnabled: false }]])
  expect(page.find('button', 'Clear list').props.disabled).toBe(true)
})
