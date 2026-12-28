import { afterEach, beforeEach, expect, test } from 'bun:test'
import { fakeApi, settle } from '../../test/api'
import { installBrowser } from '../../test/browser'
import { showPage, type PageNode } from '../../test/page'
import { ApiError } from '../services/api'
import { useToasts } from '../composables/useToasts'
import CreditsPage from './CreditsPage.vue'

let browser: ReturnType<typeof installBrowser>
let server: ReturnType<typeof fakeApi>
let page: Awaited<ReturnType<typeof showPage>>

const spent = (id: string, extra = {}) => ({
  id,
  userId: 'u1',
  username: 'bob',
  type: 'debit',
  amount: 0.25,
  balanceBefore: 10.25,
  balanceAfter: 10,
  model: 'gpt-6',
  inputTokens: 1200,
  outputTokens: 40,
  cacheCreationInputTokens: 0,
  cacheReadInputTokens: 0,
  inputCost: 0.2,
  outputCost: 0.05,
  cacheCreationCost: 0,
  cacheReadCost: 0,
  sourceRequestLogId: 'req-1',
  createdAt: '2026-12-28T02:00:00Z',
  ...extra
})
const noTokens = { inputTokens: 0, outputTokens: 0, inputCost: 0, outputCost: 0 }
const added = spent('t2', {
  ...noTokens,
  type: 'grant',
  amount: 5,
  model: '',
  remark: 'January',
  actorUsername: 'admin',
  sourceRequestLogId: ''
})

let issue: () => unknown
let rate: () => string
beforeEach(async () => {
  browser = installBrowser()
  Object.assign(globalThis, { getSelection: () => null })
  rate = () => '1.35'
  issue = () => ({ invoice: { invoiceNumber: 'INV-13' } })
  server = fakeApi(
    {
      listUsers: [
        { id: 'a', username: 'admin', role: 'admin', status: 'active' },
        { id: 'u1', username: 'bob', role: 'user', status: 'active' },
        { id: 'u2', username: 'zoe', role: 'user', status: 'disabled' }
      ],
      listInvoices: async () => ({
        currency: 'SGD',
        currencyPerCredit: await rate(),
        invoices: Array.from({ length: 12 }, (_, i) => ({
          invoiceNumber: `INV-${12 - i}`,
          userId: 'u1',
          username: 'bob',
          creditQuantity: '10',
          creditAmount: '13.50',
          currency: 'SGD',
          issuedAt: '2026-12-01T00:00:00Z'
        }))
      }),
      listCreditTransactions: ({ offset }: { offset: number }) => ({
        transactions: offset ? [added, spent('t3')] : [spent('t1'), added],
        total: 3,
        hasMore: !offset
      }),
      issueInvoice: () => issue()
    },
    ['listCreditTransactions', 'issueInvoice']
  )
  page = await showPage(CreditsPage)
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
const invoiceForm = async () => {
  await click(page.find('button', 'Issue invoice'))
  return page.find('v-dialog')
}

test('shows what was spent and added, with the details of a row', async () => {
  const [first, second] = page.all('.entry')
  expect(first.text).toMatch(/bob gpt-6 .*−0\.250000 10\.00$/)
  expect(second.text).toContain('January')
  expect(second.text).toContain('+5.00')
  await click(first)
  expect(page.find('.detail').text).toBe('Input $0.200000 Output $0.050000 Balance before 10.25 Request ID req-1')
  await click(second)
  expect(page.all('.detail')).toHaveLength(1)
  expect(page.find('.detail').text).toContain('Added by admin')
})

test('more entries follow the shown ones, without repeating any', async () => {
  await click(page.find('button', 'Show more (2 of 3)'))
  expect(server.calls.at(-1)).toEqual(['listCreditTransactions', { limit: 100, offset: 2 }])
  expect(page.all('.entry')).toHaveLength(3)
  expect(page.all('button').some(({ text }) => text.startsWith('Show more'))).toBe(false)
})

test('the server filters by kind and user', async () => {
  await click(page.find('button', 'Spent'))
  await page.find('select').emit('update:modelValue', 'u1')
  await settle()
  expect(server.calls.at(-1)).toEqual([
    'listCreditTransactions',
    { limit: 100, type: 'debit', userId: 'u1', offset: 0 }
  ])
})

test('ten invoices are enough at first', async () => {
  const count = () => page.all('a').length
  expect(count()).toBe(10)
  await click(page.find('button', 'Show all 12'))
  expect(count()).toBe(12)
})

test('an invoice needs a user and whole credits', async () => {
  const form = await invoiceForm()
  const submit = () => form.find('button.primary')
  expect(
    form
      .find('select')
      .all('option')
      .map(({ text }) => text)
  ).toEqual(['Choose a user', 'bob', 'zoe – disabled'])
  await form.find('input').emit('update:modelValue', 1.5)
  expect(form.text).toContain('Enter a whole number of credits.')
  await form.find('input').emit('update:modelValue', 100)
  expect(form.text).toContain('Total: S$135.00')
  expect(submit().props.disabled).toBe(true)
  await form.find('select').emit('update:modelValue', 'u1')
  await click(submit())
  expect(server.calls.at(-1)).toEqual(['issueInvoice', '100', 'u1'])
  expect(page.has('v-dialog')).toBe(false)
})

test('a refused invoice stays open and says why', async () => {
  issue = () => {
    throw new ApiError('Bad Request', 400, { error: 'Bad Request', message: 'The user was deleted' })
  }
  const form = await invoiceForm()
  await form.find('input').emit('update:modelValue', 1)
  await form.find('select').emit('update:modelValue', 'u1')
  await click(form.find('button.primary'))
  expect(page.has('v-dialog')).toBe(true)
  expect(useToasts().toasts.value.map(({ message }) => message)).toContain('The user was deleted')
})

test('no invoice is issued at a rate that is not shown', async () => {
  rate = () => {
    throw new Error('Offline')
  }
  const form = await invoiceForm()
  await form.find('input').emit('update:modelValue', 1)
  await form.find('select').emit('update:modelValue', 'u1')
  expect(form.find('button.primary').props.disabled).toBe(true)
})

test('a slow answer with an old rate does not replace the current one', async () => {
  const slow = Promise.withResolvers<string>()
  rate = () => slow.promise as never
  await click(page.find('button', 'Refresh'))
  rate = () => '2'
  const form = await invoiceForm()
  await form.find('input').emit('update:modelValue', 100)
  slow.resolve('1.35')
  await settle()
  expect(form.text).toContain('Total: S$200.00')
})
