import { expect, test } from 'bun:test'
import type { APIKey } from '../../services/api'
import { accessOf, keyProblem, toKeyCreate, toKeyDraft, toKeyUpdate, usablePools } from './keyForm'

const key: APIKey = {
  id: 1,
  name: 'Laptop',
  keyPrefix: 'sk-1',
  description: 'Mine',
  status: 'active',
  isAdmin: true,
  rateLimitRpm: 30,
  ownerUserId: 'bob',
  createdAt: '',
  updatedAt: '',
  allowedEndpoints: ['responses', 'messages_current_channel'],
  allowedChannelsMsg: ['m1'],
  allowedChannelsResp: ['r1', 'r2'],
  allowedModels: ['gpt-*'],
  modelAssignments: [{ pool: 'responses', model: 'gpt-6', channelId: 'r1' }]
}

test('a key that was only looked at keeps its access', () => {
  expect(toKeyUpdate(toKeyDraft(key))).toEqual({
    name: 'Laptop',
    description: 'Mine',
    rateLimitRpm: 30,
    allowedEndpoints: ['responses', 'messages_current_channel'],
    allowedChannelsMsg: ['m1'],
    allowedChannelsResp: ['r1', 'r2'],
    allowedChannelsGemini: [],
    allowedChannelsChat: [],
    allowedModels: ['gpt-*'],
    modelAssignments: [{ pool: 'responses', model: 'gpt-6', channelId: 'r1' }]
  })
})

test('the owner and the admin right are only sent for a new key', () => {
  expect(toKeyCreate({ ...toKeyDraft(undefined, 'bob'), name: ' New ' })).toMatchObject({
    name: 'New',
    ownerUserId: 'bob',
    isAdmin: false
  })
  expect(toKeyUpdate(toKeyDraft(key))).not.toHaveProperty('isAdmin')
  expect(toKeyUpdate(toKeyDraft(key))).not.toHaveProperty('ownerUserId')
})

test('names what is wrong', () => {
  const draft = toKeyDraft(key)
  const route = draft.assignments[0]
  expect(keyProblem(draft)).toBeNull()
  expect(keyProblem({ ...draft, name: ' ' })).toBe('noName')
  expect(keyProblem({ ...draft, rateLimitRpm: 1.5 })).toBe('wrongLimit')
  expect(keyProblem({ ...draft, assignments: [{ ...route, channelId: '' }] })).toBe('incomplete')
  expect(keyProblem({ ...draft, assignments: [{ ...route, model: 'gpt-*' }] })).toBe('notExact')
  expect(keyProblem({ ...draft, assignments: [route, { ...route, channelId: 'r2' }] })).toBe('twice')
  // A new row that was left empty does not count.
  const withEmpty = { ...draft, assignments: [route, { ...route, model: '', channelId: '' }] }
  expect(keyProblem(withEmpty)).toBeNull()
  expect(toKeyUpdate(withEmpty).modelAssignments).toEqual([route])
})

test('no endpoint means all of them', () => {
  expect(usablePools([])).toHaveLength(4)
  expect(usablePools(['chat'])).toEqual(['chat'])
  expect(accessOf({})).toEqual({ pools: [], isLimited: false, models: 0, channels: 0, assignments: 0 })
  expect(accessOf(key)).toEqual({ pools: ['responses'], isLimited: true, models: 1, channels: 3, assignments: 1 })
})
