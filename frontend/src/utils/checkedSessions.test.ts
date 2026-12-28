import { describe, expect, test } from 'bun:test'

import type { CheckedSession } from '../services/api'
import { advanceSessions, formatClock, nextSessionCheck, sessionCheckKind, sessionUsers } from './checkedSessions'

const session = (fields: Partial<CheckedSession> = {}): CheckedSession => ({
  session: 'id/key',
  account: 'user-a',
  model: 'gpt-6.3-astra',
  conversations: 1,
  usedBy: [{ apiKeyId: 1, conversations: 1 }],
  checking: false,
  checkedAgo: 60,
  nextCheckIn: 240,
  expiresIn: 3540,
  ...fields
})

describe('sessionCheckKind', () => {
  test('names the requests of cc-bridge itself', () => {
    expect(sessionCheckKind({ clientId: 'cc-bridge', failoverInfo: 'session check' })).toBe('check')
    expect(sessionCheckKind({ clientId: 'cc-bridge', failoverInfo: 'session search' })).toBe('search')
    expect(sessionCheckKind({ clientId: 'cc-bridge', failoverInfo: 'session keep-alive' })).toBe('keepAlive')
    expect(sessionCheckKind({ clientId: 'client', failoverInfo: 'session check' })).toBeNull()
  })
})

describe('sessionUsers', () => {
  test('names the API keys, with a number for several conversations', () => {
    const usedBy = [
      { apiKeyId: 5, conversations: 2 },
      { apiKeyId: 0, conversations: 1 },
      { apiKeyId: 9, conversations: 1 }
    ]
    expect(sessionUsers(usedBy, { 0: 'master', 5: 'laptop' })).toBe('laptop ×2, master, ID: 9')
    expect(sessionUsers([], {})).toBe('')
  })
})

describe('nextSessionCheck', () => {
  test('counts down to the earliest check of a session in use', () => {
    const sessions = [
      session({ nextCheckIn: 200 }),
      session({ nextCheckIn: 90 }),
      session({ conversations: 0, nextCheckIn: 0 })
    ]
    expect(nextSessionCheck({ searching: true, sessions })).toEqual({ state: 'countdown', seconds: 90 })
  })

  test('a session that is due does not hide the countdown of the others', () => {
    const sessions = [session({ nextCheckIn: 0 }), session({ nextCheckIn: 90 })]
    expect(nextSessionCheck({ searching: false, sessions })).toEqual({ state: 'countdown', seconds: 90 })
  })

  test('is due when the time of every session in use is over', () => {
    const sessions = [...advanceSessions([session()], 240), session({ conversations: 0 })]
    expect(nextSessionCheck({ searching: false, sessions })).toEqual({ state: 'due' })
  })

  test('shows a running check or search', () => {
    expect(nextSessionCheck({ searching: false, sessions: [session({ checking: true })] })).toEqual({
      state: 'checking'
    })
    expect(nextSessionCheck({ searching: true, sessions: [] })).toEqual({ state: 'searching' })
    expect(nextSessionCheck({ searching: false, sessions: [] })).toEqual({ state: 'none' })
  })
})

test('advanceSessions moves the times on and drops expired sessions', () => {
  expect(advanceSessions([session(), session({ expiresIn: 10 })], 10)).toEqual([
    session({ checkedAgo: 70, nextCheckIn: 230, expiresIn: 3530 })
  ])
})

test('formatClock', () => {
  expect([0, 9, 65, 3540].map(formatClock)).toEqual(['0:00', '0:09', '1:05', '59:00'])
})
