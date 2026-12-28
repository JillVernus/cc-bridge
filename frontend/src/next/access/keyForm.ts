import type { APIKey, CreateAPIKeyRequest, ModelAssignment, UpdateAPIKeyRequest } from '../../services/api'
import { CURRENT_CHANNEL, POOLS, type Pool } from './endpoints'

const CHANNEL_FIELDS = {
  messages: 'allowedChannelsMsg',
  responses: 'allowedChannelsResp',
  gemini: 'allowedChannelsGemini',
  chat: 'allowedChannelsChat'
} as const

export interface KeyDraft {
  name: string
  description: string
  ownerUserId: string
  isAdmin: boolean
  rateLimitRpm: number | ''
  endpoints: string[]
  channels: Record<Pool, string[]>
  models: string[]
  assignments: ModelAssignment[]
}

export const toKeyDraft = (key?: APIKey, ownerUserId = ''): KeyDraft => ({
  name: key?.name ?? '',
  description: key?.description ?? '',
  ownerUserId: key ? (key.ownerUserId ?? '') : ownerUserId,
  isAdmin: key?.isAdmin ?? false,
  rateLimitRpm: key?.rateLimitRpm ?? 0,
  endpoints: [...(key?.allowedEndpoints ?? [])],
  channels: Object.fromEntries(
    POOLS.map(pool => [pool, [...(key?.[CHANNEL_FIELDS[pool]] ?? [])]])
  ) as KeyDraft['channels'],
  models: [...(key?.allowedModels ?? [])],
  assignments: (key?.modelAssignments ?? []).map(assignment => ({ ...assignment }))
})

const isEmpty = ({ model, channelId }: ModelAssignment) => !model.trim() && !channelId

const toRequest = (draft: KeyDraft): UpdateAPIKeyRequest => ({
  name: draft.name.trim(),
  description: draft.description.trim(),
  rateLimitRpm: Number(draft.rateLimitRpm) || 0,
  allowedEndpoints: draft.endpoints,
  ...Object.fromEntries(POOLS.map(pool => [CHANNEL_FIELDS[pool], draft.channels[pool]])),
  allowedModels: draft.models,
  modelAssignments: draft.assignments.filter(assignment => !isEmpty(assignment))
})

// Only what was changed: the key can have been changed elsewhere since the list was loaded.
export const toKeyUpdate = (draft: KeyDraft, key: APIKey): UpdateAPIKeyRequest => {
  const before = Object.entries(toRequest(toKeyDraft(key)))
  const same = new Map(before.map(([field, value]) => [field, JSON.stringify(value)]))
  return Object.fromEntries(
    Object.entries(toRequest(draft)).filter(([field, value]) => JSON.stringify(value) !== same.get(field))
  )
}

export const toKeyCreate = (draft: KeyDraft) =>
  ({
    ...toRequest(draft),
    isAdmin: draft.isAdmin,
    ownerUserId: draft.ownerUserId || undefined
  }) as CreateAPIKeyRequest

export type KeyProblem = 'noName' | 'wrongLimit' | 'incomplete' | 'notExact' | 'twice'
export const keyProblem = ({ name, rateLimitRpm, assignments }: KeyDraft): KeyProblem | null => {
  if (!name.trim()) return 'noName'
  if (!Number.isInteger(Number(rateLimitRpm)) || Number(rateLimitRpm) < 0) return 'wrongLimit'
  const used = assignments.filter(assignment => !isEmpty(assignment))
  if (used.some(({ model, channelId }) => !model.trim() || !channelId)) return 'incomplete'
  if (used.some(({ model }) => /[*?[\]]/.test(model))) return 'notExact'
  return new Set(used.map(({ pool, model }) => `${pool} ${model}`)).size < used.length ? 'twice' : null
}

// Which pools a key can use, for its lists of channels.
export const usablePools = (endpoints: string[]) =>
  endpoints.length ? POOLS.filter(pool => endpoints.includes(pool)) : [...POOLS]

export const accessOf = (key: Partial<Omit<APIKey, 'id'>>) => ({
  pools: (key.allowedEndpoints ?? []).filter(endpoint => endpoint !== CURRENT_CHANNEL) as Pool[],
  isLimited: !!key.allowedEndpoints?.length,
  seesCurrentChannel: !!key.allowedEndpoints?.includes(CURRENT_CHANNEL),
  models: key.allowedModels?.length ?? 0,
  channels: POOLS.reduce((sum, pool) => sum + (key[CHANNEL_FIELDS[pool]]?.length ?? 0), 0),
  assignments: key.modelAssignments?.length ?? 0
})
