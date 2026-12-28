import type { InjectionKey, Ref } from 'vue'

// Whether the sidebar is open on narrow screens, where it covers the page.
export const menuOpenKey: InjectionKey<Ref<boolean>> = Symbol('menuOpen')
