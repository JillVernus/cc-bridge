// OAuth tokens for OpenAI OAuth channels (Codex)
export interface OAuthTokens {
  access_token: string
  account_id: string
  id_token?: string
  refresh_token: string
  last_refresh?: string
}

// OAuth status for Codex channels (derived from tokens, no secrets exposed)
export interface CodexOAuthStatus {
  account_id?: string
  masked_account_id?: string
  email?: string
  plan_type?: string
  subscription_active_start?: string
  subscription_active_until?: string
  subscription_last_checked?: string
  token_expires_at?: string
  last_refresh?: string
}

// Named Codex limit family from response headers such as X-Codex-Bengalfox-*
export interface CodexQuotaLimitInfo {
  limit_id: string
  limit_name?: string
  primary_used_percent: number
  primary_window_minutes?: number
  primary_reset_at?: string
  primary_reset_after_seconds?: number
  secondary_used_percent: number
  secondary_window_minutes?: number
  secondary_reset_at?: string
  secondary_reset_after_seconds?: number
  primary_over_secondary_limit_percent?: number
}

export interface CodexRateLimitResetCredit {
  id?: string
  title?: string
  granted_at?: string
  created_at?: string
  expires_at?: string
}

export interface CodexRateLimitResetCreditsInfo {
  available_count: number
  total_earned_count?: number
  granted_at?: string
  created_at?: string
  expires_at?: string
  credits?: CodexRateLimitResetCredit[]
}

// Codex-specific quota information from response headers
export interface CodexQuotaInfo {
  plan_type?: string
  active_limit?: string
  // Primary window (short-term, e.g., 5 hours)
  primary_used_percent: number
  primary_window_minutes?: number
  primary_reset_at?: string
  // Secondary window (long-term, e.g., 7 days)
  secondary_used_percent: number
  secondary_window_minutes?: number
  secondary_reset_at?: string
  // Over limit indicator
  primary_over_secondary_limit_percent?: number
  // Credits info
  credits_has_credits?: boolean
  credits_unlimited?: boolean
  credits_balance?: string
  detailed_limits?: CodexQuotaLimitInfo[]
  rate_limit_reset_credits?: CodexRateLimitResetCreditsInfo
  updated_at?: string
}

// Rate limit information from OpenAI response headers
export interface RateLimitInfo {
  limit_requests?: number
  remaining_requests?: number
  reset_requests?: string
  limit_tokens?: number
  remaining_tokens?: number
  reset_tokens?: string
  updated_at?: string
}

// Quota status for a channel
export interface QuotaInfo {
  codex_quota?: CodexQuotaInfo
  rate_limit?: RateLimitInfo
  is_exceeded?: boolean
  exceeded_at?: string
  recover_at?: string
  exceeded_reason?: string
}

export interface OAuthStatusResponse {
  channelId: number
  channelName: string
  serviceType: string
  configured: boolean
  message?: string
  status?: CodexOAuthStatus
  tokenStatus?: 'valid' | 'expiring_soon' | 'expired'
  tokenExpiresIn?: number
  quota?: QuotaInfo
}

export interface OAuthResetCreditResponse extends OAuthStatusResponse {
  reset?: {
    outcome: 'reset' | 'already_redeemed' | 'nothing_to_reset' | 'no_credit' | string
    windows_reset?: number
    idempotency_key?: string
  }
}
