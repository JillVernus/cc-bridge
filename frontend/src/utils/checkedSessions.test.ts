import { describe, expect, test } from 'bun:test'

import type { CheckedSession } from '../services/api'
import {
  advanceSessions,
  alignSessions,
  formatClock,
  nextSessionCheck,
  sessionCheckKind,
  sessionUsers
} from './checkedSessions'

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

describe('alignSessions', () => {
  // What the list shows at each second when a response comes every 3 seconds, some time after a tick.
  const shown = (delay: number, answer: (at: number) => Partial<CheckedSession>) => {
    let sessions: CheckedSession[] = []
    return Array.from({ length: 13 }, (_, second) => {
      const seen = advanceSessions(sessions, second)[0]
      if (second % 3 === 0) sessions = alignSessions([session(answer(second + delay))], second + delay, sessions)
      return seen
    }).slice(1)
  }

  test('the times move by one each second', () => {
    for (const delay of [0.05, 0.4, 0.95]) {
      const seen = shown(delay, at => ({
        checkedAgo: Math.floor(60.4 + at),
        nextCheckIn: Math.floor(239.6 - at),
        expiresIn: Math.floor(3539.6 - at)
      }))
      for (const key of ['checkedAgo', 'nextCheckIn', 'expiresIn'] as const) {
        const steps = seen.slice(1).map((item, i) => Math.abs(item[key] - seen[i][key]))
        expect(steps).toEqual(steps.map(() => 1))
      }
    }
  })

  test('follows a new check at once, and one that is due stays due', () => {
    const first = alignSessions([session({ checkedAgo: 290, nextCheckIn: 10 })], 0.2, [])
    const second = alignSessions([session({ checkedAgo: 1, nextCheckIn: 299 })], 3.2, first)
    expect(advanceSessions(second, 4)[0]).toMatchObject({ checkedAgo: 1, nextCheckIn: 298 })
    expect(shown(0.95, () => ({ nextCheckIn: 0 })).map(item => item.nextCheckIn)).toEqual(Array(12).fill(0))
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
