import { afterEach, beforeEach, expect, spyOn, test } from 'bun:test'
import { h, nextTick, reactive } from 'vue'
import { installBrowser } from '../../../test/browser'
import { showPage, type PageNode } from '../../../test/page'
import { ApiError, api } from '../../services/api'
import SettingsPage from '../SettingsPage.vue'
import { settingsGroups, type SettingsPart } from './settingsGroups'

let browser: ReturnType<typeof installBrowser>
let page: Awaited<ReturnType<typeof showPage>> | null
let spies: { mockRestore: () => void }[]
let calls: [string, ...unknown[]][]
let answers: Record<string, (...args: never[]) => unknown>
const shown = reactive<{ part: SettingsPart }>({ part: 'failover' })

const debugConfig = {
  enabled: true,
  retentionHours: 24,
  fullRetentionHours: 24,
  headerRetentionHours: 720,
  headerRetentionForever: false,
  maxBodySize: 1048576,
  revision: 7,
  showResponseModelToUsers: false,
  archiveUserIds: [],
  archiveApiKeyIds: []
}
const proxyConfig = {
  available: true,
  enabled: true,
  forwardingEnabled: true,
  discoveryEnabled: false,
  interceptDomains: ['chatgpt.com', 'api.anthropic.com'],
  domainAliases: { 'chatgpt.com': 'Codex' },
  codexAccountAliases: { 'account-1': 'Work' },
  xInitiatorOverride: { enabled: false, mode: 'fixed_window', durationSeconds: 300, overrideTimes: 1, totalCost: 1 },
  running: true,
  port: 3001
}
const invoice = {
  companyName: 'Example',
  currency: 'HKD',
  currencyPerCredit: '1',
  allowUserSelfIssue: false,
  paymentMethod: 'bank',
  bankName: '',
  bankCode: '',
  branchCode: '',
  accountNumber: '',
  accountHolder: '',
  onlinePaymentUrl: 'https://pay.example',
  onlinePaymentMessage: '',
  hasLogo: true,
  hasStamp: false,
  hasQr: false
}

beforeEach(() => {
  browser = installBrowser()
  page = null
  calls = []
  shown.part = 'failover'
  answers = {
    getFailoverConfig: () => ({
      enabled: false,
      modelMismatchCooldownSeconds: 0,
      rules: [{ errorCodes: '429', actionChain: [{ action: 'failover' }] }]
    }),
    updateFailoverConfig: (config: never) => config,
    getRateLimitConfig: () => ({
      api: { enabled: true, requestsPerMinute: 1000 },
      portal: { enabled: true, requestsPerMinute: 60 },
      authFailure: { enabled: true, thresholds: [{ failures: 5, blockMinutes: 1 }] }
    }),
    updateRateLimitConfig: (config: never) => ({ config }),
    getUserAgentConfig: () => ({ messages: { latest: 'claude-cli/2.1' }, responses: { latest: 'codex_cli_rs/0.7' } }),
    getOutboundHeaderPolicyConfig: () => ({ enabled: true, stripRules: ['Cf-*'] }),
    getPricing: () => ({ currency: 'USD', models: { opus: { inputPrice: 4, outputPrice: 20, description: 'Large' } } }),
    setModelPricing: () => ({}),
    setPricingModelPolicy: () => ({}),
    getModelAliases: () => ({ messagesModels: [{ value: 'opus' }], responsesModels: [], geminiModels: [] }),
    updateModelAliases: (config: never) => ({ config }),
    getDebugLogConfig: () => debugConfig,
    updateDebugLogConfig: (config: object) => ({ ...debugConfig, ...config }),
    getDebugLogStats: () => ({ count: 1234 }),
    purgeDebugLogs: () => ({ deleted: 1234 }),
    listUsers: () => [],
    getAPIKeys: () => ({ keys: [] }),
    getForwardProxyConfig: () => proxyConfig,
    getForwardProxyCodexUsage: () => ({ accounts: [], aliases: { 'codex:account-1': 'Work' } }),
    updateForwardProxyConfig: (config: object) => ({ ...proxyConfig, ...config }),
    setForwardProxySubscriptionAlias: (_: never, __: never, alias: string) => ({
      aliases: { 'codex:account-1': alias }
    }),
    getInvoiceSettings: () => invoice,
    updateInvoiceSettings: (settings: object) => ({ ...invoice, ...settings }),
    uploadInvoiceAsset: () => ({ ...invoice, companyName: 'From the server', hasStamp: true }),
    listBackups: () => ({ backups: [{ filename: 'a.json', createdAt: '2026-12-20T06:00:00Z', size: 2048 }] }),
    deleteBackup: () => ({}),
    restoreBackup: () => ({}),
    updateUserAgentConfig: (config: never) => config
  }
  spies = Object.keys(answers).map(name =>
    spyOn(api, name as keyof typeof api).mockImplementation((async (...args: never[]) => {
      if (!/^(get|list)/.test(name)) calls.push([name, ...args])
      return structuredClone(await answers[name](...args))
    }) as never)
  )
})
afterEach(() => {
  page?.close()
  spies.forEach(spy => spy.mockRestore())
  browser.restore()
})

const settle = async () => {
  for (let i = 0; i < 25; i++) await nextTick()
}
const open = async (part: SettingsPart) => {
  shown.part = part
  page ??= await showPage({ setup: () => () => h(SettingsPage, { part: shown.part }) })
  await settle()
  return page
}
const button = (text: string) => page!.find('button', text)
const click = async (node: PageNode) => {
  await node.click()
  await settle()
}
const type = async (label: string, value: unknown) => {
  const input = page!.all('input').find(node => String(node.props['aria-label'] ?? '').startsWith(label))
  if (!input) throw new Error(`No input ${label}`)
  await input.emit('update:modelValue', value)
}

test('every part opens without unsaved changes', async () => {
  for (const { parts } of settingsGroups) {
    for (const part of parts) {
      await open(part)
      expect(page!.has('.save-bar')).toBe(false)
      expect(page!.find('.part').has('.box')).toBe(true)
    }
  }
  expect(calls).toEqual([])
})

test('unsaved changes stay while another part is open', async () => {
  await open('limits')
  await type('API requests per minute', 500)
  expect(page!.find('.save-bar').text).toContain('Rate limits')
  await open('agents')
  expect(page!.has('.save-bar')).toBe(false)
  expect(page!.find('nav').all('i')).toHaveLength(1)
  await open('limits')
  await click(button('Save changes'))
  expect(calls).toHaveLength(1)
  expect(calls[0]).toMatchObject(['updateRateLimitConfig', { api: { requestsPerMinute: 500 } }])
  expect(page!.has('.save-bar')).toBe(false)
})

test('a wrong value says why it cannot be saved, and discarding brings the stored one back', async () => {
  await open('limits')
  await click(button('Add a level'))
  await type('Failures', 20)
  expect(page!.find('.save-bar').text).toContain('more failures')
  expect(button('Save changes').props.disabled).toBe(true)
  await click(button('Discard'))
  expect(page!.has('.save-bar')).toBe(false)
  expect(page!.all('.level')).toHaveLength(1)
})

test('a failed save keeps the changes', async () => {
  answers.updateRateLimitConfig = () => {
    throw new Error('No')
  }
  await open('limits')
  await type('API requests per minute', 500)
  await click(button('Save changes'))
  expect(page!.has('.save-bar')).toBe(true)
})

test('a part that cannot be loaded offers another try', async () => {
  const works = answers.getUserAgentConfig
  answers.getUserAgentConfig = () => {
    throw new Error('Server is down')
  }
  await open('agents')
  expect(page!.text).toContain('Server is down')
  answers.getUserAgentConfig = works
  await click(button('Try again'))
  expect(page!.text).not.toContain('Server is down')
  expect(page!.all('input')).toHaveLength(2)
})

test('the switch of the circuit breaker is the opposite of what is stored', async () => {
  await open('failover')
  await page!.find('input').emit('update:modelValue', false)
  await click(button('Save changes'))
  expect(calls).toEqual([
    [
      'updateFailoverConfig',
      {
        enabled: true,
        modelMismatchCooldownSeconds: 0,
        rules: [{ errorCodes: '429', actionChain: [{ action: 'failover' }] }]
      }
    ]
  ])
})

test('debug settings are saved after another change of the configuration, without the switch of the prices', async () => {
  await open('debug')
  await page!.find('input').emit('update:modelValue', false)
  answers.getDebugLogConfig = () => ({ ...debugConfig, revision: 9, showResponseModelToUsers: true })
  await click(button('Save changes'))
  expect(calls[0]).toMatchObject(['updateDebugLogConfig', { enabled: false, expectedRevision: 9 }])
  expect((calls[0][1] as typeof debugConfig).showResponseModelToUsers).not.toBe(false)
})

test('debug settings that were changed elsewhere are shown instead of replaced', async () => {
  await open('debug')
  await page!.find('input').emit('update:modelValue', false)
  answers.getDebugLogConfig = () => ({ ...debugConfig, maxBodySize: 65536 })
  await click(button('Save changes'))
  expect(calls).toEqual([])
  expect(page!.has('.save-bar')).toBe(false)

  await page!.find('input').emit('update:modelValue', false)
  answers.updateDebugLogConfig = () => {
    throw new ApiError('Configuration changed', 409, {})
  }
  await click(button('Save changes'))
  expect(page!.has('.save-bar')).toBe(false)
})

test('debug logs are deleted only after a question', async () => {
  await open('debug')
  expect(page!.text).toContain('1,234 are stored')
  await click(button('Delete debug logs'))
  expect(calls).toEqual([])
  await click(page!.find('v-dialog').find('button', 'Delete debug logs'))
  expect(calls).toEqual([['purgeDebugLogs']])
})

test('the forward proxy saves only what was changed', async () => {
  await open('proxy')
  await type('Name of Codex', 'Home')
  await click(button('Save changes'))
  expect(calls).toEqual([['setForwardProxySubscriptionAlias', 'codex', 'account-1', 'Home']])

  calls = []
  await click(button('Add a domain'))
  const inputs = page!.all('input').filter(node => node.props['aria-label'] === 'Domain')
  await inputs[2].emit('update:modelValue', ' API.openai.com ')
  await click(button('Save changes'))
  expect(calls).toHaveLength(1)
  expect(calls[0]).toMatchObject([
    'updateForwardProxyConfig',
    {
      interceptDomains: ['api.anthropic.com', 'api.openai.com', 'chatgpt.com'],
      domainAliases: { 'chatgpt.com': 'Codex' }
    }
  ])
  expect(calls[0][1]).not.toHaveProperty('codexAccountAliases')
})

test('an image is saved at once and leaves the typed text alone', async () => {
  await open('invoices')
  await type('Company name', 'Typed')
  const upload = page!.all('input').find(node => node.props['aria-label'] === 'Upload: Stamp')!
  await upload.emit('change', { target: { files: [new File(['x'], 'stamp.png')], value: 'stamp.png' } })
  await settle()
  expect(calls.map(([name]) => name)).toEqual(['uploadInvoiceAsset'])
  expect(page!.all('img')).toHaveLength(2)
  await click(button('Save changes'))
  expect(calls[1]).toMatchObject(['updateInvoiceSettings', { companyName: 'Typed' }])
})

test('a half-typed payment link does not block saving a bank transfer', async () => {
  await open('invoices')
  await click(button('Online payment'))
  await type('Payment link', 'https:')
  expect(page!.find('.save-bar').text).toContain('payment link')
  await click(button('Bank transfer'))
  await type('Bank name', 'Example Bank')
  await click(button('Save changes'))
  expect(calls[0]).toMatchObject(['updateInvoiceSettings', { onlinePaymentUrl: 'https://pay.example' }])
})

test('prices are saved at once, and a row keeps its other values', async () => {
  await open('prices')
  const row = page!.find('tbody').find('tr')
  expect(row.text).toContain('$5') // the cache price that follows the input price
  await row.find('input').emit('update:modelValue', false)
  await settle()
  expect(calls).toEqual([
    ['setModelPricing', 'opus', { inputPrice: 4, outputPrice: 20, description: 'Large', exportToModels: false }]
  ])
  expect(page!.has('.save-bar')).toBe(false)
})

test('model suggestions without a name are not saved', async () => {
  await open('aliases')
  await click(button('Add model'))
  await type('Description', 'Newest')
  expect(button('Save changes').props.disabled).toBe(true)
  await type('Model', ' gpt ')
  await click(button('Save changes'))
  expect(calls[0]).toEqual([
    'updateModelAliases',
    {
      messagesModels: [{ value: 'opus', description: undefined }],
      responsesModels: [{ value: 'gpt', description: 'Newest' }],
      geminiModels: []
    }
  ])
})

test('a backup is deleted only after a question', async () => {
  await open('backups')
  await click(page!.find('tbody').find('.icon-button'))
  expect(calls).toEqual([])
  await click(button('Delete backup'))
  expect(calls).toEqual([['deleteBackup', 'a.json']])
})

test('a restored backup is not overwritten by changes from before', async () => {
  await open('limits')
  await type('API requests per minute', 500)
  await open('backups')
  expect(page!.find('nav').all('i')).toHaveLength(1)
  await click(button('Restore'))
  expect(page!.text).toContain('Unsaved changes in the settings are lost')
  await click(button('Restore backup'))
  expect(calls).toEqual([['restoreBackup', 'a.json']])
  expect(page!.find('nav').all('i')).toHaveLength(0)
})

test('only the user agent that was changed is sent, and the one of the Codex TUI is fine', async () => {
  const agents = { messages: { latest: 'claude-cli/2.1' }, responses: { latest: 'codex-tui/0.180.0' } }
  answers.getUserAgentConfig = () => agents
  answers.updateUserAgentConfig = (config: object) => ({ ...agents, ...config })
  await open('agents')
  await page!.find('input').emit('update:modelValue', 'claude-cli/2.2')
  await click(button('Save changes'))
  expect(calls).toEqual([['updateUserAgentConfig', { messages: { latest: 'claude-cli/2.2' } }]])
  expect(page!.has('.save-bar')).toBe(false)
})

test('nothing can be typed during a save', async () => {
  const answer = Promise.withResolvers<void>()
  answers.updateRateLimitConfig = async (config: never) => {
    await answer.promise
    return { config }
  }
  await open('limits')
  await type('API requests per minute', 500)
  expect(page!.find('.part').props.inert).toBe(false)
  await click(button('Save changes'))
  expect(page!.find('.part').props.inert).toBe(true)
  answer.resolve()
  await settle()
  expect(page!.find('.part').props.inert).toBe(false)
})

test('a part cannot be edited after a restore until it is loaded again', async () => {
  await open('limits')
  await open('backups')
  await click(button('Restore'))
  await click(button('Restore backup'))
  const loaded = Promise.withResolvers<void>()
  const limits = answers.getRateLimitConfig
  answers.getRateLimitConfig = async () => {
    await loaded.promise
    return limits()
  }
  await open('limits')
  expect(page!.find('.part').all('input')).toHaveLength(0)
  loaded.resolve()
  await settle()
  expect(page!.find('.part').all('input').length).toBeGreaterThan(0)
})

test('a proxy change that was saved before a name failed can be taken back', async () => {
  let stored = { ...proxyConfig }
  answers.updateForwardProxyConfig = (config: object) => (stored = { ...stored, ...config })
  const works = answers.setForwardProxySubscriptionAlias
  answers.setForwardProxySubscriptionAlias = () => {
    throw new Error('No')
  }
  await open('proxy')
  const toggle = () => page!.find('.part').find('input')
  await toggle().emit('update:modelValue', false)
  await type('Name of Codex', 'Home')
  await click(button('Save changes'))
  answers.setForwardProxySubscriptionAlias = works
  await toggle().emit('update:modelValue', true)
  await click(button('Save changes'))
  expect(stored.enabled || stored.forwardingEnabled).toBe(true)
  const sent = calls.filter(([name]) => name === 'updateForwardProxyConfig').map(([, config]) => config)
  expect(sent).toHaveLength(2)
  expect(Object.values(sent[0] as object)).toEqual([false])
  expect(Object.values(sent[1] as object)).toEqual([true])
  expect(page!.has('.save-bar')).toBe(false)
})

test('the next change of a price waits until the current prices are loaded', async () => {
  await open('prices')
  const reload = Promise.withResolvers<void>()
  const prices = answers.getPricing
  answers.getPricing = async () => {
    await reload.promise
    return prices()
  }
  const listed = () => page!.find('tbody').find('tr').find('input')
  await listed().emit('update:modelValue', false)
  await settle()
  expect(listed().props.disabled).toBe(true)
  reload.resolve()
  await settle()
  expect(listed().props.disabled).toBe(false)
})
