import { ref, type Ref } from 'vue'
import i18n from '../plugins/i18n'
import type { Channel, OAuthTokens } from '../services/api'
import { emailOfIdToken, maskAccountId, parseOAuthTokens } from '../utils/oauthTokens'

const ERROR_TEXTS = {
  noEligibleAccount: 'addChannel.oauthExportNoEligibleAccount',
  noAccessToken: 'addChannel.oauthMissingAccessToken',
  noAccountId: 'addChannel.oauthMissingAccountId',
  noRefreshToken: 'addChannel.oauthMissingRefreshToken',
  invalidJson: 'addChannel.oauthInvalidJson'
} as const

// The login of an OpenAI account in the channel form, pasted as JSON.
export const useOAuthImport = (tokens: Ref<OAuthTokens | undefined>) => {
  const { t } = i18n.global

  const text = ref('')
  const error = ref('')
  const warning = ref('')
  const account = ref<{ email?: string; accountId: string } | null>(null)

  let saved: OAuthTokens | undefined
  const show = (login?: OAuthTokens, email = emailOfIdToken(login?.id_token)) => {
    account.value = login ? { email, accountId: maskAccountId(login.account_id) } : null
  }
  const load = (channel: Channel | null) => {
    text.value = ''
    error.value = ''
    warning.value = ''
    saved = channel?.oauthTokens
    show(saved)
  }

  const read = () => {
    error.value = ''
    warning.value = ''
    if (!text.value.trim()) {
      tokens.value = saved && { ...saved }
      show(saved)
      return
    }
    const result = parseOAuthTokens(text.value)
    if ('error' in result) {
      error.value = t(ERROR_TEXTS[result.error])
      tokens.value = undefined
      show()
      return
    }
    tokens.value = result.tokens
    show(result.tokens, result.email)
    const { expiresAt } = result
    if (expiresAt) warning.value = t('addChannel.oauthExportNoRefreshTokenWarning', { expiresAt })
  }

  return { text, error, warning, account, load, read }
}
