import { describe, expect, test } from 'bun:test'

const forwardProxySettingsSourcePath = new URL('./ForwardProxySettings.vue', import.meta.url)

const readForwardProxySettingsSource = async () => Bun.file(forwardProxySettingsSourcePath).text()

describe('ForwardProxySettings Codex account aliases', () => {
  test('stages alias edits and saves independently of proxy controls', async () => {
    const source = await readForwardProxySettingsSource()
    const setter = source.match(/const setCodexAccountAlias = [\s\S]*?\n\}/)?.[0] ?? ''

    expect(setter).toContain('codexAccountAliasDrafts.value')
    // Typing a label must not fire a config write per keystroke.
    expect(setter).not.toContain('api.')
    expect(setter).not.toContain('saveConfig')

    const save = source.match(/const saveConfig = async \(\) => \{[\s\S]*?\n\}/)?.[0] ?? ''
    expect(save).not.toContain('codexAccountAliases:')
    expect(source).toContain("api.setForwardProxySubscriptionAlias(provider, accountId, drafts[accountId] ?? '')")
  })

  test('allows clearing a label and saving Claude organizations', async () => {
    const source = await readForwardProxySettingsSource()
    expect(source).toContain("drafts[accountId] ?? ''")
    expect(source).toContain("saveAccountLabel('claude', organizationId)")
    expect(source).toContain("saveAccountLabel('codex', account.accountId)")
  })

  test('seeds both providers from current aliases while preserving refresh drafts', async () => {
    const source = await readForwardProxySettingsSource()
    const sync = source.match(/const syncAccountAliasDrafts = [\s\S]*?\n\}/)?.[0] ?? ''
    expect(sync).toContain('seedSubscriptionAliasDrafts(')
    expect(sync).toContain('subscriptionAliases.value')
    expect(sync).toContain('codexUsageAccounts.value.map(account => account.accountId)')
    expect(sync).toContain('claudeLabelAccounts.value')
    expect(sync).not.toContain('account.alias')
    expect(source).toContain('codexAccountAliasDrafts.value = {}')
    expect(source).toContain('claudeAccountAliasDrafts.value = {}')
  })

  test('labels each account card with the shared display-name rule', async () => {
    const source = await readForwardProxySettingsSource()

    expect(source).toContain('subscriptionAccountLabel(`codex:${account.accountId}`, subscriptionAliases)')
    expect(source).toContain("from '../utils/codexQuotaDisplay'")
    // The masked ID stays visible next to the editable label, since the alias is only a label.
    expect(source).toContain(
      "t('forwardProxy.codexUsageAccount', { id: account.maskedAccountId || account.accountId })"
    )
  })
})
