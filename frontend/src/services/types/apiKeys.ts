export type APIKeyStatus = 'active' | 'disabled' | 'revoked'

export interface ModelAssignment {
  pool: 'messages' | 'responses' | 'gemini' | 'chat'
  model: string
  channelId: string
}

export interface APIKey {
  id: number
  name: string
  keyPrefix: string
  description: string
  status: APIKeyStatus
  isAdmin: boolean
  rateLimitRpm: number // Requests per minute (0 = use global)
  ownerUserId?: string
  ownerUsername?: string
  createdAt: string
  updatedAt: string
  lastUsedAt?: string
  // Permission fields (nil/empty = unrestricted)
  allowedEndpoints?: string[] // ["messages"], ["responses"], ["gemini"], ["messages_current_channel"], or any combination
  allowedChannelsMsg?: string[] // stable channel IDs for /v1/messages
  allowedChannelsResp?: string[] // stable channel IDs for /v1/responses
  allowedChannelsGemini?: string[] // stable channel IDs for /v1/gemini (GeminiUpstream)
  allowedChannelsChat?: string[] // stable channel IDs for /v1/chat/completions (ChatUpstream)
  allowedModels?: string[] // glob patterns: ["claude-sonnet-*"]
  modelAssignments?: ModelAssignment[]
}

export interface CreateAPIKeyRequest {
  name: string
  description?: string
  isAdmin: boolean
  rateLimitRpm?: number
  ownerUserId?: string
  // Permission fields (nil/empty = unrestricted)
  allowedEndpoints?: string[]
  allowedChannelsMsg?: string[]
  allowedChannelsResp?: string[]
  allowedChannelsGemini?: string[]
  allowedChannelsChat?: string[]
  allowedModels?: string[]

  modelAssignments?: ModelAssignment[]
}

export interface CreateAPIKeyResponse extends APIKey {
  key: string // Full key, only returned once on creation
}

export interface UpdateAPIKeyRequest {
  name?: string
  description?: string
  rateLimitRpm?: number
  // Permission fields (nil = no change, empty array = clear/unrestrict)
  allowedEndpoints?: string[]
  allowedChannelsMsg?: string[]
  allowedChannelsResp?: string[]
  allowedChannelsGemini?: string[]
  allowedChannelsChat?: string[]
  allowedModels?: string[]

  modelAssignments?: ModelAssignment[]
}

export interface APIKeyListResponse {
  keys: APIKey[]
  total: number
  hasMore: boolean
}
