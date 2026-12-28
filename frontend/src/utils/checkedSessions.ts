import type { CheckedSession, CheckedSessionsChannel, RequestLog } from '../services/api'

export type SessionCheckKind = 'check' | 'search' | 'keepAlive'

// Which request of cc-bridge itself a log row is, or null for a request of a client.
export const sessionCheckKind = (item: Pick<RequestLog, 'clientId' | 'failoverInfo'>): SessionCheckKind | null => {
  if (item.clientId !== 'cc-bridge') return null
  if (item.failoverInfo?.startsWith('session search')) return 'search'
  if (item.failoverInfo?.startsWith('session keep-alive')) return 'keepAlive'
  return 'check'
}

// Moves the times of a response back to when the clock of the list started, so that advanceSessions can
// count from there. A response has whole seconds and arrives between two ticks. Times that differ from
// the previous ones only by that keep their old value, or the countdown would stop and jump.
export const alignSessions = (
  sessions: CheckedSession[],
  sinceStart: number,
  previous: CheckedSession[]
): CheckedSession[] =>
  sessions.map(session => {
    const old = previous.find(({ session: id, model }) => id === session.session && model === session.model)
    const steady = (key: 'checkedAgo' | 'nextCheckIn' | 'expiresIn', value: number) =>
      old && Math.abs(old[key] - value) < 1.5 ? old[key] : value
    return {
      ...session,
      checkedAgo: steady('checkedAgo', session.checkedAgo - sinceStart),
      nextCheckIn: steady('nextCheckIn', session.nextCheckIn + sinceStart),
      expiresIn: steady('expiresIn', session.expiresIn + sinceStart)
    }
  })

// Moves times on by seconds, and drops expired sessions.
export const advanceSessions = (sessions: CheckedSession[], elapsed: number): CheckedSession[] =>
  sessions
    .map(session => ({
      ...session,
      checkedAgo: Math.max(0, Math.floor(session.checkedAgo + elapsed)),
      nextCheckIn: Math.max(0, Math.floor(session.nextCheckIn - elapsed)),
      expiresIn: Math.floor(session.expiresIn - elapsed)
    }))
    .filter(session => session.expiresIn > 0)

export type NextCheck = { state: 'checking' | 'searching' | 'none' | 'due' } | { state: 'countdown'; seconds: number }

// The earliest next check of a channel. Sessions in use decide; spares only when none is in use. One
// that is due waits for a request, perhaps for long, so it must not hide the countdown of the others.
export const nextSessionCheck = (channel: Pick<CheckedSessionsChannel, 'searching' | 'sessions'>): NextCheck => {
  const { sessions } = channel
  if (sessions.some(session => session.checking)) return { state: 'checking' }
  if (!sessions.length) return { state: channel.searching ? 'searching' : 'none' }
  const inUse = sessions.filter(session => session.conversations > 0)
  const waiting = (inUse.length ? inUse : sessions).filter(session => session.nextCheckIn > 0)
  if (!waiting.length) return { state: 'due' }
  return { state: 'countdown', seconds: Math.min(...waiting.map(session => session.nextCheckIn)) }
}

// Names the API keys that use a session, with a number when one has several conversations there.
export const sessionUsers = (usedBy: CheckedSession['usedBy'], names: Record<string, string>): string =>
  usedBy
    .map(({ apiKeyId, conversations }) => {
      const name = names[apiKeyId] ?? `ID: ${apiKeyId}`
      return conversations > 1 ? `${name} ×${conversations}` : name
    })
    .join(', ')

export const formatClock = (totalSeconds: number): string => {
  const seconds = Math.max(0, Math.floor(totalSeconds))
  return `${Math.floor(seconds / 60)}:${String(seconds % 60).padStart(2, '0')}`
}
