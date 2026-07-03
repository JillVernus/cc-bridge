const readSource = async (path: URL) => Bun.file(path).text()

test('frontend is configured for English only', async () => {
  const appSource = await readSource(new URL('./App.vue', import.meta.url))
  const i18nSource = await readSource(new URL('./plugins/i18n.ts', import.meta.url))
  const enSource = await readSource(new URL('./locales/en.ts', import.meta.url))
  const removedLocaleName = ['zh', 'CN'].join('-')
  const zhLocale = Bun.file(new URL(`./locales/${removedLocaleName}.ts`, import.meta.url))
  const localeComposable = Bun.file(new URL('./composables/useLocale.ts', import.meta.url))

  expect(await zhLocale.exists()).toBe(false)
  expect(await localeComposable.exists()).toBe(false)
  expect(appSource).not.toContain('toggleLocale')
  expect(appSource).not.toContain('currentLocale')
  expect(i18nSource).not.toContain(removedLocaleName)
  expect(i18nSource).not.toContain('navigator.language')
  expect(i18nSource).toContain("locale: 'en'")
  expect(enSource).not.toContain(removedLocaleName)
})
