import { createVuetify } from 'vuetify'
import { aliases, mdi } from 'vuetify/iconsets/mdi'
import * as components from 'vuetify/components'
import * as directives from 'vuetify/directives'
import { h } from 'vue'
import type { IconSet, IconProps } from 'vuetify'

import 'vuetify/styles'
import '@mdi/font/css/materialdesignicons.css'

import claudeSvg from '@/assets/claude.svg?raw'
import codexSvg from '@/assets/codex.svg?raw'
import geminiSvg from '@/assets/gemini.svg?raw'
import openaiSvg from '@/assets/openai.svg?raw'

const customSvgIcons: Record<string, string> = {
  claude: claudeSvg,
  codex: codexSvg,
  gemini: geminiSvg,
  openai: openaiSvg
}

const custom: IconSet = {
  component: (props: IconProps) => {
    const iconName = props.icon as string
    const svgContent = customSvgIcons[iconName]
    if (!svgContent) {
      return h('span', iconName)
    }
    return h('span', {
      class: 'custom-icon',
      innerHTML: svgContent,
      style: {
        display: 'inline-flex',
        alignItems: 'center',
        justifyContent: 'center'
      }
    })
  }
}

const lightTheme = {
  dark: false,
  colors: {
    primary: '#6366F1',
    secondary: '#8B5CF6',
    accent: '#EC4899',

    info: '#3B82F6', // Blue
    success: '#10B981', // Emerald
    warning: '#F59E0B', // Amber
    error: '#EF4444', // Red

    background: '#F8FAFC', // Slate-50
    surface: '#FFFFFF', // Pure white cards
    'surface-variant': '#F1F5F9', // Slate-100 for secondary surfaces
    'on-surface': '#1E293B', // Slate-800
    'on-background': '#334155' // Slate-700
  }
}

const darkTheme = {
  dark: true,
  colors: {
    primary: '#818CF8', // Indigo-400
    secondary: '#A78BFA', // Violet-400
    accent: '#F472B6', // Pink-400

    info: '#60A5FA', // Blue-400
    success: '#34D399', // Emerald-400
    warning: '#FBBF24', // Amber-400
    error: '#F87171', // Red-400

    background: '#0F172A', // Slate-900
    surface: '#1E293B', // Slate-800
    'surface-variant': '#334155', // Slate-700
    'on-surface': '#F1F5F9', // Slate-100
    'on-background': '#E2E8F0' // Slate-200
  }
}

const retroDeepDarkTheme = {
  dark: true,
  colors: {
    primary: '#3B82F6', // Blue-500
    secondary: '#6366F1', // Indigo-500
    accent: '#8B5CF6', // Violet-500

    info: '#60A5FA', // Blue-400
    success: '#4ADE80', // Green-400
    warning: '#FACC15', // Yellow-400
    error: '#F87171', // Red-400

    background: '#18181B', // Zinc-900
    surface: '#27272A', // Zinc-800
    'surface-variant': '#3F3F46', // Zinc-700
    'on-surface': '#FAFAFA', // Zinc-50
    'on-background': '#E4E4E7' // Zinc-200
  }
}

const minimalDarkTheme = {
  dark: true,
  colors: {
    primary: '#3B82F6', // Blue-500
    secondary: '#6366F1', // Indigo-500
    accent: '#8B5CF6', // Violet-500

    info: '#60A5FA', // Blue-400
    success: '#4ADE80', // Green-400
    warning: '#FACC15', // Yellow-400
    error: '#F87171', // Red-400

    background: '#18181B', // Zinc-900
    surface: '#27272A', // Zinc-800
    'surface-variant': '#3F3F46', // Zinc-700
    'on-surface': '#FAFAFA', // Zinc-50
    'on-background': '#E4E4E7' // Zinc-200
  }
}

// The new UI. Its other colours are in next/next.css.
const newLightTheme = {
  dark: false,
  colors: {
    primary: '#4B50D8',
    'on-primary': '#FFFFFF',
    secondary: '#4A5777',
    accent: '#4B50D8',

    info: '#4B50D8',
    success: '#0B8457',
    warning: '#8A5200',
    error: '#C42F3B',

    background: '#EEF1F8',
    surface: '#FFFFFF',
    'surface-variant': '#E4E9F5',
    'on-surface-variant': '#17203A',
    'on-surface': '#17203A',
    'on-background': '#17203A'
  }
}

const newDarkTheme = {
  dark: true,
  colors: {
    primary: '#8F96FF',
    'on-primary': '#0F1629',
    secondary: '#A3AECB',
    accent: '#8F96FF',

    info: '#8F96FF',
    success: '#3ECF96',
    warning: '#F3B83F',
    error: '#FF7D7D',

    background: '#0F1629',
    surface: '#161F36',
    'surface-variant': '#1E2945',
    'on-surface-variant': '#E8ECF7',
    'on-surface': '#E8ECF7',
    'on-background': '#E8ECF7'
  }
}

export default createVuetify({
  components,
  directives,
  icons: {
    defaultSet: 'mdi',
    aliases,
    sets: {
      mdi,
      custom
    }
  },
  theme: {
    defaultTheme: 'light',
    themes: {
      light: lightTheme,
      dark: darkTheme,
      retroDeepDark: retroDeepDarkTheme,
      minimalDark: minimalDarkTheme,
      newLight: newLightTheme,
      newDark: newDarkTheme
    }
  }
})
