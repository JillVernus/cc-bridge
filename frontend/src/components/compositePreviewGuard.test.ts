import { describe, expect, test } from 'bun:test'
import { isCompositePreviewCurrent } from './compositePreviewGuard'

const request = { token: 1, channelIndex: 2, model: 'gpt-5.1' }
const clean = { latestToken: 1, channelIndex: 2, model: 'gpt-5.1', dirty: false }

describe('composite routing preview guard', () => {
  test('applies a result that is still current', () => {
    expect(isCompositePreviewCurrent(request, clean)).toBe(true)
  })

  test('discards a result when the draft changed while the request was in flight', () => {
    expect(isCompositePreviewCurrent(request, { ...clean, dirty: true })).toBe(false)
  })

  test('discards a result when the previewed model changed', () => {
    expect(isCompositePreviewCurrent(request, { ...clean, model: 'gpt-5.1-codex' })).toBe(false)
  })

  test('discards a result when the channel changed', () => {
    expect(isCompositePreviewCurrent(request, { ...clean, channelIndex: 3 })).toBe(false)
    expect(isCompositePreviewCurrent(request, { ...clean, channelIndex: null })).toBe(false)
  })

  test('discards a superseded response so the newest request wins', () => {
    expect(isCompositePreviewCurrent(request, { ...clean, latestToken: 2 })).toBe(false)
  })
})
