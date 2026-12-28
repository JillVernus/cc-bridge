import { afterEach, beforeEach, expect, test } from 'bun:test'
import { fakeApi, settle } from '../../../test/api'
import { installBrowser } from '../../../test/browser'
import { showPage } from '../../../test/page'
import { ApiError } from '../../services/api'
import RequestPanel from './RequestPanel.vue'

const item = { id: 'r1', initialTime: '2026-12-28T02:00:00Z', model: 'gpt-6', status: 'completed', hasDebugData: true }
const entry = {
  requestId: 'r1',
  requestHeaders: { 'X-Api-Key': 'sk-***', 'X-Old': '1', Accept: '*/*' },
  requestHeadersRaw: { 'X-Api-Key': 'sk-secret', 'X-Old': '1', Accept: '*/*' },
  requestRemovedHeaders: { 'X-Old': 'x-old*' },
  requestModifiedHeaders: { Accept: 'application/json' },
  requestBody: '{"a":1}',
  responseHeaders: { Server: 'upstream' },
  responseBody: ''
}

let browser: ReturnType<typeof installBrowser>
let server: ReturnType<typeof fakeApi>
let failures: Error[]
beforeEach(() => {
  browser = installBrowser()
  failures = []
  server = fakeApi({
    getDebugLog: () => {
      const failure = failures.shift()
      if (failure) throw failure
      return entry
    }
  })
})
afterEach(() => {
  server.restore()
  browser.restore()
})
const show = async () => {
  const page = await showPage(RequestPanel, { modelValue: true, item })
  await settle()
  return page
}

test('shows the headers with what happened to them, and the body', async () => {
  const page = await show()
  expect(page.text).toContain('X-Api-Key sk-***')
  expect(page.text).toContain('Removed before sending, by the rule x-old*')
  expect(page.text).toContain('Sent as application/json')
  expect(page.find('pre').text).toBe('{ "a": 1 }')
  await page.find('button', 'Show keys and cookies').click()
  expect(page.text).toContain('sk-secret')
  await page.find('button', 'Response').click()
  expect(page.text).toContain('Server upstream')
  expect(page.text).toContain('No body')
  page.close()
})

test('a request that is not stored yet is asked for again', async () => {
  failures = [new ApiError('Debug log not found', 404, null)]
  const page = await show()
  expect(page.text).toContain('Loading')
  await new Promise(resolve => setTimeout(resolve, 450))
  await settle()
  expect(page.has('pre')).toBe(true)
  page.close()
})

test('another error is shown', async () => {
  failures = [new ApiError('Database is locked', 500, null)]
  const page = await show()
  expect(page.text).toContain('Database is locked')
  page.close()
})
