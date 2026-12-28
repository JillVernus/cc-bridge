import type { RequestLog } from '../services/api'
import type { LogCreatedPayload, LogUpdatedPayload } from '../composables/useLogStream'

export const createdLogRow = (payload: LogCreatedPayload): RequestLog => ({
  ...payload,
  createdAt: payload.initialTime
})

// The server leaves out empty fields. For the fields named here that means they are empty now, for all others that
// the event does not know them and the row keeps its value.
export const updatedLogRow = (row: RequestLog, payload: LogUpdatedPayload): RequestLog => ({
  ...row,
  ...payload,
  responseModel: payload.responseModel,
  error: payload.error,
  upstreamError: payload.upstreamError,
  failoverInfo: payload.failoverInfo,
  degradeCheck: payload.degradeCheck,
  upstreamAccount: payload.upstreamAccount,
  upstreamSession: payload.upstreamSession
})
