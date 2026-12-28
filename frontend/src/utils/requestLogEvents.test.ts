import { expect, test } from 'bun:test'
import type { RequestLog } from '../services/api'
import type { LogCreatedPayload, LogUpdatedPayload } from '../composables/useLogStream'
import { createdLogRow, updatedLogRow } from './requestLogEvents'

test('a new row takes everything the event knows, including the subscription', () => {
  const payload = { id: '1', initialTime: 'T', subscriptionAccountKey: 'codex:1' } as LogCreatedPayload
  expect(createdLogRow(payload)).toEqual({ ...payload, createdAt: 'T' } as RequestLog)
})

test('an update keeps what the event does not know', () => {
  const row = {
    id: '1',
    status: 'pending',
    model: 'm',
    clientId: 'c',
    transport: 'sse',
    channelUid: 'u',
    subscriptionAccountKey: 'claude:1',
    domain: 'd',
    reasoningEffort: 'high',
    serviceTier: 'priority',
    originalXInitiator: 'user'
  } as RequestLog
  const update = { id: '1', status: 'completed', price: 1, serviceTier: '' } as LogUpdatedPayload
  expect(updatedLogRow(row, update)).toMatchObject({ ...row, status: 'completed', price: 1, serviceTier: '' })
})

test('an update clears errors and results that are gone, and sets new ones', () => {
  const fields = ['error', 'upstreamError', 'failoverInfo', 'responseModel', 'degradeCheck', 'upstreamAccount'] as const
  const old = { id: '1', ...Object.fromEntries(fields.map(field => [field, 'old'])) } as unknown as RequestLog
  const cleared = updatedLogRow(old, { id: '1' } as LogUpdatedPayload)
  for (const field of fields) expect(cleared[field]).toBeUndefined()
  const set = { id: '1', degradeCheck: 'pass', upstreamAccount: 'a', upstreamSession: 's' } as LogUpdatedPayload
  expect(updatedLogRow(old, set)).toMatchObject({ degradeCheck: 'pass', upstreamAccount: 'a', upstreamSession: 's' })
})
