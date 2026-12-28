import { expect, test } from 'bun:test'
import i18n from '../plugins/i18n'
import { sectionAt, sectionGroups } from './sections'
import { settingsGroups, settingsPartAt } from './settings/settingsGroups'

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

test('every part of the settings has an address and texts', () => {
  for (const { id: group, parts } of settingsGroups) {
    expect(i18n.global.te(`nextSettings.groups.${group}`)).toBe(true)
    for (const part of parts) {
      expect(sectionAt(`#settings/${part}`).id).toBe('settings')
      expect(settingsPartAt(`#settings/${part}`)).toBe(part)
      for (const text of ['name', 'about']) expect(i18n.global.te(`nextSettings.parts.${part}.${text}`)).toBe(true)
    }
  }
  expect(settingsPartAt('#settings')).toBe('failover')
})
