import { describe, expect, test } from 'bun:test'
import type { GroupStats, RequestLog, RequestLogStats } from '../services/api'
import { addRequestToStats, cacheHitRate, changedGroups, sortGroups, totalOfGroups } from './requestLogSummary'

const group = (extra: Partial<GroupStats> = {}): GroupStats => ({
  count: 1,
  success: 0,
  failure: 0,
  inputTokens: 0,
  outputTokens: 0,
  cacheCreationInputTokens: 0,
  cacheReadInputTokens: 0,
  cost: 0,
  avgLatencyMs: 0,
  avgTps: 0,
  avgTpsSampleCount: 0,
  ...extra
})
const stats = (byModel: Record<string, GroupStats>) =>
  ({
    totalRequests: 1,
    totalCost: 1,
    totalTokens: {
      inputTokens: 1,
      outputTokens: 1,
      cacheCreationInputTokens: 1,
      cacheReadInputTokens: 1,
      totalTokens: 4
    },
    byModel,
    byProvider: {},
    byClient: {},
    bySession: {},
    byApiKey: {}
  }) as unknown as RequestLogStats

test('cache hit rate counts created cache as input', () => {
  expect(cacheHitRate(group())).toBe(0)
  expect(cacheHitRate(group({ inputTokens: 20, cacheCreationInputTokens: 30, cacheReadInputTokens: 50 }))).toBe(50)
})

test('sorts by every column in both directions', () => {
  const low = group({ count: 1, cost: 5, avgTps: 1, inputTokens: 90, outputTokens: 1, cacheReadInputTokens: 10 })
  const high = group({ count: 2, cost: 1, avgTps: 2, inputTokens: 95, outputTokens: 2, cacheReadInputTokens: 95 })
  low.cacheCreationInputTokens = 1
  high.cacheCreationInputTokens = 2
  const order = (column: Parameters<typeof sortGroups>[1], direction: 'asc' | 'desc') =>
    sortGroups({ a: low, b: high }, column, direction)
      .map(([name]) => name)
      .join('')
  for (const column of [
    'name',
    'requests',
    'input',
    'output',
    'avgTps',
    'cacheCreation',
    'cacheHit',
    'cacheHitRate'
  ] as const) {
    expect(order(column, 'asc')).toBe('ab')
    expect(order(column, 'desc')).toBe('ba')
  }
  expect(order('cost', 'desc')).toBe('ab')
})

test('the total weighs the average TPS by the number of measured requests', () => {
  const total = totalOfGroups({
    a: group({ count: 3, cost: 1, avgTps: 10, avgTpsSampleCount: 1 }),
    b: group({ count: 4, cost: 2, avgTps: 20, avgTpsSampleCount: 3 })
  })
  expect(total).toMatchObject({ count: 7, cost: 3, avgTps: 17.5, avgTpsSampleCount: 4 })
  expect(totalOfGroups({}).avgTps).toBe(0)
})

test('finds new groups and groups with other counts, costs or tokens', () => {
  const before = stats({ same: group(), count: group(), cost: group(), tokens: group(), gone: group() })
  const after = stats({
    same: group({ avgLatencyMs: 9 }),
    count: group({ count: 2 }),
    cost: group({ cost: 1 }),
    tokens: group({ cacheReadInputTokens: 1 }),
    added: group()
  })
  expect(changedGroups(before, after).model).toEqual(new Set(['count', 'cost', 'tokens', 'added']))
  expect(changedGroups(before, after).client.size).toBe(0)
  expect(changedGroups(null, after).model.size).toBe(5)
})

describe('addRequestToStats', () => {
  const request = {
    status: 'completed',
    model: 'm',
    providerName: 'Relay',
    channelName: 'Relay',
    channelId: 1,
    clientId: 'c',
    sessionId: 's',
    inputTokens: 1,
    outputTokens: 40,
    cacheCreationInputTokens: 2,
    cacheReadInputTokens: 3,
    totalTokens: 46,
    price: 2,
    durationMs: 2000
  } as RequestLog

  test('adds to every group and to the totals, without changing the given statistics', () => {
    const before = stats({ m: group({ count: 5, cost: 1, avgTps: 10, avgTpsSampleCount: 1 }) })
    const after = addRequestToStats(before, request)
    expect(after.byModel.m).toMatchObject({ count: 6, cost: 3, inputTokens: 1, avgTps: 15, avgTpsSampleCount: 2 })
    expect(after.byProvider.Relay).toMatchObject({ count: 1, cost: 2, avgTps: 20 })
    expect(Object.keys(after.byClient)).toEqual(['c'])
    expect(Object.keys(after.bySession)).toEqual(['s'])
    expect(after).toMatchObject({ totalRequests: 2, totalCost: 3, totalTokens: { outputTokens: 41, totalTokens: 50 } })
    expect(before.byModel.m.count).toBe(5)
  })

  test('uses the group names of the backend', () => {
    const groupsFor = (changes: Partial<RequestLog>) => {
      const { byClient, bySession, byApiKey } = addRequestToStats(stats({}), { ...request, ...changes })
      return [byClient, bySession, byApiKey].flatMap(groups => Object.keys(groups ?? {}))
    }
    expect(groupsFor({ apiKeyId: 7 })).toEqual(['c', 's', '7'])
    expect(groupsFor({ apiKeyId: 0 })).toEqual(['c', 's', 'master'])
    expect(groupsFor({ clientId: '', sessionId: undefined })).toEqual(['<unknown>', '<unknown>', '<unknown>'])
  })

  test('leaves the average TPS alone when the request has none', () => {
    const before = stats({ m: group({ avgTps: 10, avgTpsSampleCount: 1 }) })
    const after = addRequestToStats(before, { ...request, outputTokens: 0 })
    expect(after.byModel.m).toMatchObject({ count: 2, avgTps: 10, avgTpsSampleCount: 1 })
  })

  test('puts forward proxy requests under their subscription', () => {
    const proxied = { ...request, channelUid: 'subscription:forward-proxy', subscriptionAccountKey: 'codex:1' }
    expect(Object.keys(addRequestToStats(stats({}), proxied).byProvider)).toEqual(['codex:1'])
  })
})
