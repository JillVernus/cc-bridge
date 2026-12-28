import type { ChannelPool } from '../services/api'

interface Section {
  id: string // also the page address: #logs
  icon: string
  pool?: ChannelPool
}

export const sectionGroups = [
  {
    id: 'monitor',
    sections: [
      { id: 'logs', icon: 'mdi-format-list-bulleted' },
      { id: 'report', icon: 'mdi-chart-box-outline' }
    ]
  },
  {
    id: 'channels',
    sections: [
      { id: 'codex', icon: 'custom:codex', pool: 'responses' },
      { id: 'claude', icon: 'custom:claude', pool: 'messages' },
      { id: 'gemini', icon: 'custom:gemini', pool: 'gemini' },
      { id: 'chat', icon: 'mdi-forum-outline', pool: 'chat' }
    ]
  },
  {
    id: 'access',
    sections: [
      { id: 'users', icon: 'mdi-key-variant' },
      { id: 'credits', icon: 'mdi-wallet-outline' },
      { id: 'models', icon: 'mdi-tag-text-outline' }
    ]
  },
  {
    id: 'system',
    sections: [
      { id: 'discovery', icon: 'mdi-radar' },
      { id: 'settings', icon: 'mdi-cog-outline' }
    ]
  }
] as const satisfies { id: string; sections: Section[] }[]

export type SectionId = (typeof sectionGroups)[number]['sections'][number]['id']

const sections: (Section & { id: SectionId })[] = sectionGroups.flatMap(group => [...group.sections])

// A page can have addresses of its own below it: #settings/failover
export const sectionAt = (hash: string) => sections.find(({ id }) => `#${id}` === hash.split('/')[0]) ?? sections[0]
