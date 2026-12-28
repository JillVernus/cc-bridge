import type { Channel, ChannelPool } from '../../services/api'

type ServiceType = Channel['serviceType']

// The path that clients of a pool use. The log keeps it with every request.
export const ENDPOINTS: Record<ChannelPool, string> = {
  messages: '/v1/messages',
  responses: '/v1/responses',
  gemini: '/v1/gemini',
  chat: '/v1/chat/completions'
}

export const serviceIcon = (type: ServiceType) => {
  if (type === 'claude' || type === 'gemini') return `custom:${type}`
  if (type === 'composite') return 'mdi-layers-triple-outline'
  if (type === 'responses' || type === 'openai-oauth') return 'custom:codex'
  return 'custom:openai'
}

// Only these two pools route a composite. A channel that has another type keeps it.
export const serviceTypesOf = (pool: ChannelPool, current?: ServiceType | ''): ServiceType[] => {
  const types: ServiceType[] =
    pool === 'responses'
      ? ['responses', 'openai-oauth', 'openai', 'openaiold', 'claude', 'gemini', 'composite']
      : ['claude', 'openai_chat', 'openai', 'openaiold', 'responses', 'gemini']
  if (pool === 'messages') types.push('composite')
  return current && !types.includes(current) ? [...types, current] : types
}
