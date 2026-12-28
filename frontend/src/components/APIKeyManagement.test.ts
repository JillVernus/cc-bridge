import { afterEach, beforeEach, expect, spyOn, test } from 'bun:test'
import { installBrowser } from '../../test/browser'
import { showPage } from '../../test/page'
import { api } from '../services/api'
import APIKeyManagement from './APIKeyManagement.vue'

const key = { status: 'active', isAdmin: false, keyPrefix: 'sk-1...', createdAt: '2026-12-28T03:00:00Z' }
const answers = {
  // As the server sends them: with the owner's ID only.
  getAPIKeys: {
    keys: [
      { ...key, id: 1, name: 'Laptop', ownerUserId: 'uuid-bob' },
      { ...key, id: 2, name: 'Old laptop', ownerUserId: 'uuid-deleted' },
      { ...key, id: 3, name: 'Script' }
    ]
  },
  listUsers: [{ id: 'uuid-bob', username: 'bob', role: 'user', status: 'disabled' }],
  getChannels: { channels: [] },
  getModelCatalog: { models: [] }
}

let browser: ReturnType<typeof installBrowser>
let spies: { mockRestore: () => void }[]
beforeEach(() => {
  browser = installBrowser()
  spies = Object.entries(answers).map(([name, answer]) =>
    spyOn(api, name as 'getAPIKeys').mockImplementation((async () => answer) as never)
  )
})
afterEach(() => {
  for (const spy of spies) spy.mockRestore()
  browser.restore()
})

test('admins see who owns a key by name, and by ID once the user is deleted', async () => {
  const page = await showPage(APIKeyManagement, { currentUserRole: 'admin' })
  await Bun.sleep(5)
  expect(page.all('td.ownerUsername').map(cell => cell.text)).toEqual(['bob', 'uuid-deleted', 'Unknown'])
  page.close()
})
