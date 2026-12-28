export interface CreditTransaction {
  id: string
  userId: string
  username?: string
  type: 'grant' | 'debit'
  amount: number
  balanceBefore: number
  balanceAfter: number
  actorUserId?: string
  actorUsername?: string
  sourceRequestLogId?: string
  remark?: string
  model?: string
  inputTokens: number
  outputTokens: number
  cacheCreationInputTokens: number
  cacheReadInputTokens: number
  inputCost: number
  outputCost: number
  cacheCreationCost: number
  cacheReadCost: number
  pricedByTargetModel?: boolean
  requestTime?: string
  createdAt: string
}

export interface CreditSummary {
  account: {
    userId: string
    balance?: number
    unlimited?: boolean
  }
  transactions: CreditTransaction[]
  total?: number
  hasMore?: boolean
}

export interface CreditTransactionListResponse {
  transactions: CreditTransaction[]
  total?: number
  hasMore?: boolean
}

export interface GrantCreditRequest {
  amount: number
  remark: string
}

export interface GrantCreditResponse {
  account: CreditSummary['account']
  transaction: CreditTransaction
}

export interface CreditTransactionFilter {
  userId?: string
  type?: 'grant' | 'debit'
  limit?: number
  offset?: number
}

export interface InvoiceRecord {
  invoiceNumber: string
  userId: string
  username?: string
  creditQuantity?: string
  creditAmount: string
  currency?: string
  currencyPerCredit?: string
  issuedAt: string
}

export interface InvoiceListResponse {
  invoices: InvoiceRecord[]
  currency?: string
  currencyPerCredit?: string
  allowUserSelfIssue?: boolean
}

export interface IssueInvoiceResponse {
  invoice: InvoiceRecord
}

export type InvoiceAssetKind = 'logo' | 'stamp' | 'qr'

export type InvoicePaymentMethod = 'bank' | 'online'

export interface InvoiceProviderSettings {
  companyName: string
  currency: string
  currencyPerCredit: string
  allowUserSelfIssue: boolean
  paymentMethod: InvoicePaymentMethod
  bankName: string
  bankCode: string
  branchCode: string
  accountNumber: string
  accountHolder: string
  onlinePaymentUrl: string
  onlinePaymentMessage: string
  hasLogo: boolean
  hasStamp: boolean
  hasQr: boolean
}

export type UpdateInvoiceProviderSettingsRequest = Omit<InvoiceProviderSettings, 'hasLogo' | 'hasStamp' | 'hasQr'>
