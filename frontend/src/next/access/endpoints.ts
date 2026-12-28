// The API pools a key or a user can be limited to. No endpoint means all of them.
export const POOLS = ['responses', 'messages', 'gemini', 'chat'] as const
export type Pool = (typeof POOLS)[number]
export const CURRENT_CHANNEL = 'messages_current_channel'
