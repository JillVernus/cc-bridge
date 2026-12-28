// Preferences of this browser. Without storage, or with an unreadable value, the page works with its defaults.
export const loadStored = <T>(key: string): T | null => {
  try {
    const saved = localStorage.getItem(key)
    return saved ? (JSON.parse(saved) as T) : null
  } catch (e) {
    console.error(`Failed to load ${key}:`, e)
    return null
  }
}

export const saveStored = (key: string, value: unknown) => {
  try {
    localStorage.setItem(key, JSON.stringify(value))
  } catch (e) {
    console.error(`Failed to save ${key}:`, e)
  }
}
