// An empty link is fine: the invoice then shows none.
export const isValidPaymentUrl = (value: string): boolean => {
  const cleaned = value.trim()
  if (cleaned === '') return true
  if (cleaned.length > 1000 || /[\s\p{Cc}]/u.test(cleaned)) return false
  try {
    const { protocol, hostname, username, password } = new URL(cleaned)
    return /^https?:$/.test(protocol) && hostname !== '' && username === '' && password === ''
  } catch {
    return false
  }
}
