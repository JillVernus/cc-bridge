import { afterEach, beforeEach, expect, test } from 'bun:test'
import { fakeApi, settle } from '../../../test/api'
import { installBrowser } from '../../../test/browser'
import { showPage, type PageNode } from '../../../test/page'
import AccessPage from '../AccessPage.vue'

let browser: ReturnType<typeof installBrowser>
let page: Awaited<ReturnType<typeof showPage>>
let server: ReturnType<typeof fakeApi>
let calls: unknown[][]
let users: { id: string }[]
let answers: Record<string, unknown> // tests can replace them

const user = (id: string, extra = {}) => ({
  id,
  username: id,
  role: 'user',
  status: 'active',
  creditBalance: 12.5,
  ...extra
})
const key = (id: number, name: string, extra = {}) => ({
  id,
  name,
  keyPrefix: `sk-${id}`,
  description: '',
  status: 'active',
  isAdmin: false,
  rateLimitRpm: 0,
  createdAt: `2026-12-0${id}T00:00:00Z`,
  updatedAt: '',
  ...extra
})

beforeEach(async () => {
  browser = installBrowser()
  const reads = {
    listUsers: [
      user('zoe', { status: 'disabled' }),
      user('admin', { role: 'admin', creditUnlimited: true }),
      user('bob', { billingCompanyName: 'Bob Ltd', allowedEndpoints: ['responses'] })
    ],
    getAPIKeys: {
      keys: [
        key(1, 'Laptop', { ownerUserId: 'bob', lastUsedAt: '2026-12-20T00:00:00Z' }),
        key(2, 'Server', { ownerUserId: 'gone', isAdmin: true }),
        key(3, 'Old', { ownerUserId: 'bob', status: 'revoked' }),
        key(4, 'Paused', { status: 'disabled', allowedModels: ['a', 'b'] })
      ]
    },
    getModelCatalog: { models: [{ id: 'gpt-6' }] },
    getChannels: { channels: [] }
  }
  const writes = {
    createAPIKey: { key: 'sk-secret' },
    rotateAPIKey: { key: 'sk-rotated' },
    disableAPIKey: {},
    deleteAPIKey: {},
    createUser: {},
    grantUserCredit: {},
    resetUserPassword: {},
    disableUser: {},
    updateAPIKey: {},
    setUserPermissions: {},
    setUserBillingProfile: {}
  }
  users = reads.listUsers
  answers = { ...reads, ...writes, listUsers: () => users }
  const ask =
    (name: string) =>
    (...args: never[]) => {
      const answer = answers[name]
      return typeof answer === 'function' ? answer(...args) : structuredClone(answer)
    }
  server = fakeApi(Object.fromEntries(Object.keys(answers).map(name => [name, ask(name)])), Object.keys(writes))
  calls = server.calls
  page = await showPage(AccessPage, { currentUserId: 'admin' })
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
const table = (index: number) => page.all('tbody')[index]
const names = (index: number) =>
  table(index)
    .all('.name')
    .map(node => node.text)
const choose = (index: number, name: string, item: string) =>
  click(
    table(index)
      .all('tr')
      .find(row => row.all('.name')[0]?.text === name)!
      .all('v-list-item')
      .find(node => node.props.title === item)!
  )
const dialog = () => page.all('v-dialog').at(-1)!
const typeIn = async (label: string, value: unknown) => {
  await dialog().find('label', label).find('input').emit('update:modelValue', value)
}

test('active users come first, with their credit, access and keys', () => {
  expect(names(0)).toEqual(['admin', 'bob', 'zoe'])
  const [admin, bob] = table(0).all('tr')
  expect(admin.text).toContain('Unlimited')
  expect(bob.text).toContain('Bob Ltd User 12.5 Codex 1')
})

test('keys show their owner by name, and revoked ones have a list of their own', async () => {
  expect(names(1)).toEqual(['Paused', 'Server', 'Laptop'])
  const rows = table(1).all('tr')
  expect(rows[0].text).toContain('2 model rules')
  expect(rows[1].text).toContain('Deleted user')
  expect(rows[2].text).toContain('bob')
  await click(page.find('button', 'Revoked'))
  expect(names(1)).toEqual(['Old'])
})

test('the number of keys of a user leads to them', async () => {
  await click(table(0).find('.link-button', '1'))
  expect(names(1)).toEqual(['Laptop'])
})

test('a new key is shown once', async () => {
  await click(page.find('button', 'Add key'))
  const [name] = page.find('v-dialog').all('input')
  await name.emit('update:modelValue', 'Phone')
  await click(page.find('v-dialog').find('button.primary'))
  expect(calls[0]).toMatchObject(['createAPIKey', { name: 'Phone', ownerUserId: 'admin', isAdmin: false }])
  expect(page.all('v-dialog')).toHaveLength(1) // the form is closed
  expect(page.find('v-dialog').find('input').props.value).toBe('sk-secret')
  await click(page.find('button', 'Done'))
  expect(page.has('v-dialog')).toBe(false)
})

test('replacing and deleting a key and disabling a user ask first', async () => {
  await choose(1, 'Laptop', 'Replace key')
  expect(calls).toEqual([])
  await click(dialog().find('button.primary'))
  expect(calls).toEqual([['rotateAPIKey', 1]])
  await click(page.find('button', 'Done'))

  await choose(1, 'Laptop', 'Delete')
  await click(dialog().find('button', 'Cancel'))
  expect(calls).toHaveLength(1)

  await choose(0, 'bob', 'Disable')
  await click(dialog().find('button.primary'))
  expect(calls[1]).toEqual(['disableUser', 'bob'])
})

test('credit needs an amount and a remark', async () => {
  await choose(0, 'bob', 'Add credit')
  await typeIn('Credits', 5)
  expect(dialog().find('button.primary').props.disabled).toBe(true)
  await typeIn('Remark', ' January ')
  await click(dialog().find('button.primary'))
  expect(calls).toEqual([['grantUserCredit', 'bob', { amount: 5, remark: 'January' }]])
})

test('a short password is not sent', async () => {
  await choose(0, 'bob', 'Reset password')
  await typeIn('New password', 'short')
  expect(dialog().find('button.primary').props.disabled).toBe(true)
  await typeIn('New password', 'long enough 1')
  await click(dialog().find('button.primary'))
  expect(calls).toEqual([['resetUserPassword', 'bob', 'long enough 1']])
})

test('only the changed part of a user is saved', async () => {
  await click(table(0).find('.name', 'bob'))
  const company = page.all('input').find(node => node.props['aria-label'] === 'Company name')!
  await company.emit('update:modelValue', 'Bob and Co')
  await click(page.find('button', 'Save changes'))
  expect(calls).toEqual([['setUserBillingProfile', 'bob', { companyName: 'Bob and Co', address: '', attn: '' }]])
})

test('a renamed key keeps its access', async () => {
  await click(table(1).find('.name', 'Server')) // the panel must not keep what it showed before
  await click(page.find('button', 'Cancel'))
  await click(table(1).find('.name', 'Paused'))
  await page
    .all('input')
    .find(node => node.props['aria-label'] === 'Name')!
    .emit('update:modelValue', 'Resting')
  await click(page.find('button', 'Save changes'))
  expect(calls).toEqual([['updateAPIKey', 4, { name: 'Resting' }]])
})

test('credit is not added twice while the lists load again', async () => {
  let arrive = () => {}
  answers.listUsers = () => new Promise(resolve => (arrive = () => resolve(users)))
  await choose(0, 'bob', 'Add credit')
  await typeIn('Credits', 5)
  await typeIn('Remark', 'January')
  await click(dialog().find('button.primary'))
  expect(page.has('v-dialog')).toBe(false)
  arrive()
  await settle()
  expect(calls).toHaveLength(1)
})

test('a part that was saved before an error can be changed back', async () => {
  answers.setUserPermissions = (_id: string, access: object) => {
    users = users.map(item => (item.id === 'bob' ? { ...item, ...access } : item))
  }
  answers.setUserBillingProfile = () => {
    throw new Error('Too long')
  }
  await click(table(0).find('.name', 'bob'))
  const chosen = () => page.all('input').find(node => node.props.value === 'responses')!
  const company = page.all('input').find(node => node.props['aria-label'] === 'Company name')!
  await chosen().emit('update:modelValue', [])
  await company.emit('update:modelValue', 'Bob and Co')
  await click(page.find('button', 'Save changes'))
  await chosen().emit('update:modelValue', ['responses'])
  await click(page.find('button', 'Save changes'))
  expect(calls.filter(([name]) => name === 'setUserPermissions').map(call => call[2])).toEqual([
    { allowedEndpoints: [], allowedModels: [] },
    { allowedEndpoints: ['responses'], allowedModels: [] }
  ])
})
