import { formatNumber } from './format'

export type CreditHistoryTransactionType = 'grant' | 'debit'
export type TransactionTypeFilter = 'all' | CreditHistoryTransactionType

export interface CreditHistoryFilterState {
  isAdminUser: boolean
  selectedType: TransactionTypeFilter
  selectedUserId: string
}

export interface CreditHistoryTimestampSource {
  requestTime?: string
  createdAt?: string
}

export interface CreditHistorySpendFields {
  inputTokens?: number
  outputTokens?: number
  cacheCreationInputTokens?: number
  cacheReadInputTokens?: number
  inputCost?: number
  outputCost?: number
  cacheCreationCost?: number
  cacheReadCost?: number
}

export interface CreditHistoryTransactionListRequest {
  filter: ReturnType<typeof buildCreditTransactionFilter>
}

export const CREDIT_TRANSACTION_LIMIT = 100

export const buildCreditTransactionFilter = ({
  isAdminUser,
  selectedType,
  selectedUserId
}: CreditHistoryFilterState) => {
  const filter: { userId?: string; type?: CreditHistoryTransactionType; limit: number } = {
    limit: CREDIT_TRANSACTION_LIMIT
  }
  if (selectedType !== 'all') {
    filter.type = selectedType
  }
  if (isAdminUser && selectedUserId !== 'all') {
    filter.userId = selectedUserId
  }
  return filter
}

export const buildCreditTransactionListRequest = (state: CreditHistoryFilterState) => ({
  filter: buildCreditTransactionFilter(state)
})

export const usableCreditTimestamp = (value?: string) => {
  if (!value) return undefined
  const date = new Date(value)
  if (Number.isNaN(date.getTime()) || date.getUTCFullYear() <= 1) return undefined
  return value
}

export const resolveCreditTransactionTimestamp = ({ requestTime, createdAt }: CreditHistoryTimestampSource) =>
  usableCreditTimestamp(requestTime) || usableCreditTimestamp(createdAt)

export const formatCreditHistoryTokens = (item: CreditHistorySpendFields) => {
  const parts: string[] = []
  if (item.inputTokens) parts.push(`${formatNumber(item.inputTokens, 2)} ↑`)
  if (item.outputTokens) parts.push(`${formatNumber(item.outputTokens, 2)} ↓`)
  if (item.cacheCreationInputTokens) parts.push(`${formatNumber(item.cacheCreationInputTokens, 2)} +`)
  if (item.cacheReadInputTokens) parts.push(`${formatNumber(item.cacheReadInputTokens, 2)} ⚡`)
  return parts.length ? parts.join(' / ') : '-'
}

export const hasCreditCostBreakdown = (item: CreditHistorySpendFields) =>
  !!(item.inputCost || item.outputCost || item.cacheCreationCost || item.cacheReadCost)
