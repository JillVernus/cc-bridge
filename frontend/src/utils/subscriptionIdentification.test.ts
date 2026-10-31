import { expect, test } from 'bun:test'
import { SubscriptionIdentification } from './subscriptionIdentification'

const created = (id: string, key?: string) => ({
  id,
  channelUid: 'subscription:forward-proxy',
  subscriptionAccountKey: key,
  initialTime: '2026-10-31T12:00:00Z',
  model: 'test-model'
})

test('identifies new Codex requests and deduplicates completion and replay events', () => {
  const session = new SubscriptionIdentification()
  session.observe('created', created('one', 'codex:a'))
  session.observe('created', created('one', 'codex:a'))
  session.observe('updated', created('one', 'codex:a'))
  expect([...session.accounts.values()]).toEqual([
    { key: 'codex:a', model: 'test-model', initialTime: '2026-10-31T12:00:00Z', requests: 1 }
  ])
  session.observe('created', created('two', 'codex:a'))
  expect(session.accounts.get('codex:a')?.requests).toBe(2)
})

test('waits for Claude response identity, ignoring old requests and ordinary channels', () => {
  const session = new SubscriptionIdentification()
  session.observe('updated', created('old', 'codex:old'))
  session.observe('created', { ...created('ordinary', 'codex:wrong'), channelUid: 'regular:channel' })
  session.observe('updated', created('ordinary', 'codex:wrong'))
  session.observe('created', created('claude'))
  expect(session.accounts.size).toBe(0)
  session.observe('updated', { id: 'claude', subscriptionAccountKey: 'claude:org' })
  expect(session.accounts.get('claude:org')?.model).toBe('test-model')
  expect(session.accounts.size).toBe(1)
})

test('retains multiple candidates without choosing an account and restart excludes old completions', () => {
  const session = new SubscriptionIdentification()
  session.observe('created', created('one', 'codex:a'))
  session.observe('created', created('two', 'codex:b'))
  expect([...session.accounts.keys()]).toEqual(['codex:a', 'codex:b'])
  const restarted = new SubscriptionIdentification()
  restarted.observe('updated', created('one', 'codex:a'))
  expect(restarted.accounts.size).toBe(0)
})
