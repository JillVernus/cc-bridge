export const copyText = async (text: string) => {
  try {
    await navigator.clipboard.writeText(text)
  } catch (error) {
    // Without HTTPS a page has no clipboard.
    console.error('failed to copy text:', error)
    const input = document.createElement('textarea')
    input.value = text
    Object.assign(input.style, { position: 'fixed', left: '-999999px', top: '-999999px' })
    document.body.appendChild(input)
    input.focus()
    input.select()
    try {
      document.execCommand('copy')
    } finally {
      input.remove()
    }
  }
}
