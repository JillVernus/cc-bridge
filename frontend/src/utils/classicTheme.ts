export type ClassicTheme = 'retro-light' | 'retro-dark' | 'retro-deep-dark' | 'minimal-dark'

export const classicThemes: ClassicTheme[] = ['retro-light', 'retro-dark', 'retro-deep-dark', 'minimal-dark']

const KEY = 'themeOption'

export const storeClassicTheme = (theme: ClassicTheme) => localStorage.setItem(KEY, theme)

export const storedClassicTheme = (): ClassicTheme => {
  const saved = localStorage.getItem(KEY)
  return classicThemes.find(theme => theme === saved) ?? 'retro-dark'
}
