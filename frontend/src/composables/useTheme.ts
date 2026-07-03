import { useTheme as useVuetifyTheme } from 'vuetify'

export const RETRO_THEME = {
  name: 'Retro Pixel',
  font: '"Courier New", Consolas, "Liberation Mono", monospace'
}

export function useAppTheme() {
  const vuetifyTheme = useVuetifyTheme()

  function applyRetroTheme() {
    document.documentElement.style.setProperty('--app-font', RETRO_THEME.font)
  }

  function init() {
    applyRetroTheme()
  }

  return {
    init
  }
}
