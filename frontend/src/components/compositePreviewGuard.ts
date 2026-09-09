// Guard for the Responses composite routing preview.
//
// The preview resolves against the rules saved on the backend, so a response that arrives
// after the admin changed something would describe configuration that is no longer on
// screen. Every request carries a token plus the channel and model it was issued for; the
// result is applied only while all of those still match and the draft is still clean.

export interface CompositePreviewRequest {
  token: number
  channelIndex: number | null | undefined
  model: string
}

export interface CompositePreviewState {
  latestToken: number
  channelIndex: number | null | undefined
  model: string
  dirty: boolean
}

export const isCompositePreviewCurrent = (request: CompositePreviewRequest, state: CompositePreviewState): boolean =>
  request.token === state.latestToken &&
  !state.dirty &&
  request.channelIndex === state.channelIndex &&
  request.model === state.model
