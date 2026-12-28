export type PortalDataScope = 'admin' | 'all'

export interface CurrentUser {
  id: string
  username: string
  role: 'admin' | 'user'
  status: 'active' | 'disabled'
  allowedEndpoints?: string[]
  allowedModels?: string[]
  billingCompanyName?: string
  billingAddress?: string
  billingAttn?: string
  creditBalance?: number
  creditUnlimited?: boolean
}

export type PortalUser = CurrentUser

export interface CreatePortalUserRequest {
  username: string
  password: string
  role: CurrentUser['role']
}

export interface UpdateUserPermissionsRequest {
  allowedEndpoints?: string[]
  allowedModels?: string[]
}

export interface UpdateUserBillingProfileRequest {
  companyName: string
  address: string
  attn: string
}

export interface UserListResponse {
  users: PortalUser[]
}

export interface AuthResponse {
  user: CurrentUser
  csrfToken: string
}

export type AuthInvalidationReason = 'unauthorized' | 'csrf'

export type AuthInvalidatedListener = (reason: AuthInvalidationReason) => void
