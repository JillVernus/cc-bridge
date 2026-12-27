import { describe, expect, test } from 'bun:test'

const addChannelModalSourcePath = new URL('./AddChannelModal.vue', import.meta.url)

const readAddChannelModalSource = async () => Bun.file(addChannelModalSourcePath).text()

// The rule editor writes backups and accepted models into the form, but the save path rebuilds
// every mapping field by field. A field missing from either rebuild is dropped silently: the
// editor keeps showing it until the channel is reloaded from the server, which is when the admin
// finds out it was never stored.
describe('AddChannelModal composite rule persistence', () => {
  test('normalizing a mapping carries the accepted-model list', async () => {
    const source = await readAddChannelModalSource()
    const normalize = source.match(/const normalizeCompositeMappings = [\s\S]*?\n\}/)?.[0] ?? ''

    expect(normalize).toContain('mapping.acceptedResponseModels')
    expect(normalize).toContain('acceptedResponseModels: acceptedResponseModels.length ? acceptedResponseModels')
    // Both directions run through this function — it also hydrates the form from a saved channel.
    expect(source).toContain('form.compositeMappings = normalizeCompositeMappings(channel.compositeMappings || [])')
  })

  test('the save payload keeps the chain and accepted models on explicit Responses rules', async () => {
    const source = await readAddChannelModalSource()
    const payload = source.match(/channelData\.compositeMappings = normalized\.map\([\s\S]*?\n {4}\}\)\)/)?.[0] ?? ''

    expect(payload).toContain('acceptedResponseModels')
    expect(payload).toContain('failoverTargets')
    expect(payload).toContain('failoverChain')
    // An explicit rule used to return early with a target-only object, stripping both.
    expect(payload).not.toContain('if (m.matchType) return')
  })
})

describe('AddChannelModal model degrade detection', () => {
  test('loads, resets and saves the rules on API-key Responses channels only', async () => {
    const source = await readAddChannelModalSource()

    expect(source).toMatch(
      /const showDegradeCheck = computed\(\(\) => \{\s*return props\.channelType === 'responses' && form\.serviceType === 'responses'/
    )
    expect(source).toContain('form.degradeCheck = { enabled: false, rules: [] }')
    expect(source).toContain('enabled: !!channel.degradeCheck?.enabled')
    expect(source).toContain('switchSession: !!channel.degradeCheck?.switchSession')
    expect(source).toContain('searchLimit: channel.degradeCheck?.searchLimit ??')
    expect(source).toContain('{ ...form.degradeCheck, rules: form.degradeCheck.rules.filter(rule => rule.model) }')
  })

  test('blocks saving an enabled check without a model and hides the transports it turns off', async () => {
    const source = await readAddChannelModalSource()
    const valid = source.match(/const isFormValid = computed[\s\S]*?\n\}\)/)?.[0] ?? ''
    const webSocket = source.match(/const showResponsesWebSocketToggle = computed[\s\S]*?\n\}\)/)?.[0] ?? ''
    const continueThinking = source.match(/const showContinueThinkingToggle = computed[\s\S]*?\n\}\)/)?.[0] ?? ''

    expect(valid).toContain('degradeCheckActive.value && !form.degradeCheck.rules.some(rule => rule.model)')
    expect(webSocket).toContain('!degradeCheckActive.value')
    expect(continueThinking).toContain('if (degradeCheckActive.value) return false')
  })
})
