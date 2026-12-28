import { expect, test } from 'bun:test'
import i18n from '../plugins/i18n'
import { sectionAt, sectionGroups } from './sections'

test('every section has an address, and an unknown address leads to the logs', () => {
  for (const { id } of sectionGroups.flatMap(group => [...group.sections])) expect(sectionAt(`#${id}`).id).toBe(id)
  expect(sectionAt('').id).toBe('logs')
  expect(sectionAt('#nowhere').id).toBe('logs')
})

test('the channel pages show the pool of their API', () => {
  const pools = ['codex', 'claude', 'gemini', 'chat', 'logs'].map(id => sectionAt(`#${id}`).pool)
  expect(pools).toEqual(['responses', 'messages', 'gemini', 'chat', undefined])
})

test('groups and sections have a name', () => {
  for (const group of sectionGroups) {
    for (const { id } of [group, ...group.sections]) expect(i18n.global.te(`next.${id}`)).toBe(true)
  }
})
