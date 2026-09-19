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
