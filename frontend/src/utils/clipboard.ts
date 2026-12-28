// Throws when the browser does not allow it.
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
      if (!document.execCommand('copy')) throw new Error('The browser did not copy the text')
    } finally {
      input.remove()
    }
  }
}
