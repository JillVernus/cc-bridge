import { describe, expect, test } from 'bun:test'

const forwardProxySettingsSourcePath = new URL('./ForwardProxySettings.vue', import.meta.url)

const readForwardProxySettingsSource = async () => Bun.file(forwardProxySettingsSourcePath).text()

describe('ForwardProxySettings Codex account aliases', () => {
  test('stages alias edits and writes them with the dialog save button', async () => {
    const source = await readForwardProxySettingsSource()
    const setter = source.match(/const setCodexAccountAlias = [\s\S]*?\n\}/)?.[0] ?? ''

    expect(setter).toContain('codexAccountAliasDrafts.value')
    // Typing a label must not fire a config write per keystroke.
    expect(setter).not.toContain('api.')
    expect(setter).not.toContain('saveConfig')

    const save = source.match(/const saveConfig = async \(\) => \{[\s\S]*?\n\}/)?.[0] ?? ''
    expect(save).toContain('const cleanedAccountAliases = cleanedCodexAccountAliases()')
    expect(save).toContain('codexAccountAliases: cleanedAccountAliases')
  })

  test('drops blank aliases so clearing the field deletes the label', async () => {
    const source = await readForwardProxySettingsSource()
    const cleaner = source.match(/const cleanedCodexAccountAliases = \(\) => \{[\s\S]*?\n\}/)?.[0] ?? ''

    expect(cleaner).toContain('alias.trim()')
    expect(cleaner).toContain('if (accountId.trim() && trimmed)')
  })

  test('seeds a draft for every observed account, not just the saved ones', async () => {
    const source = await readForwardProxySettingsSource()
    const sync = source.match(/const syncCodexAccountAliasDrafts = \(\) => \{[\s\S]*?\n\}/)?.[0] ?? ''

    expect(sync).toContain('config.value?.codexAccountAliases')
    expect(sync).toContain('for (const account of codexUsageAccounts.value)')
    // An account seen for the first time gets an empty field to type into.
    expect(sync).toContain('drafts[account.accountId] = account.alias ?? ')

    // Only missing keys are filled, so hitting Refresh mid-edit cannot discard typing; a real
    // reset happens when the dialog opens.
    expect(sync).toContain('{ ...codexAccountAliasDrafts.value }')
    expect(sync).toContain('if (drafts[account.accountId] === undefined)')
    expect(source).toContain('codexAccountAliasDrafts.value = {}')
    expect(source).toContain('syncCodexAccountAliasDrafts()')
  })

  test('labels each account card with the shared display-name rule', async () => {
    const source = await readForwardProxySettingsSource()

    expect(source).toContain('{{ codexAccountDisplayName(account) }}')
    expect(source).toContain("from '../utils/codexQuotaDisplay'")
    // The masked ID stays visible next to the editable label, since the alias is only a label.
    expect(source).toContain(
      "t('forwardProxy.codexUsageAccount', { id: account.maskedAccountId || account.accountId })"
    )
  })
})
