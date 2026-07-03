import { createI18n } from 'vue-i18n'
import en from '../locales/en'

const i18n = createI18n({
  legacy: false, // Use Composition API
  locale: 'en',
  fallbackLocale: 'en',
  messages: {
    en: en
  }
})

export default i18n

// Export type for useI18n
export type MessageSchema = typeof en
