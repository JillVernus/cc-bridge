<template>
  <nav
    ref="sidebar"
    class="sidebar"
    :class="{ open: menuOpen, collapsed: isCollapsed }"
    :aria-label="t('next.mainNavigation')"
  >
    <div class="top">
      <a class="brand" href="#logs" aria-label="CC-Bridge" @click="menuOpen = false">
        <svg viewBox="0 0 15 9" aria-hidden="true">
          <path
            d="M2 0h2v9H2zM11 0h2v9h-2zM0 5h15v2H0zM4 2h1v1H4zM5 3h1v1H5zM6 4h3v1H6zM9 3h1v1H9zM10 2h1v1h-1zM1 2h1v1H1zM0 3h1v1H0zM13 2h1v1h-1zM14 3h1v1h-1z"
          />
        </svg>
        <span class="text">CC-Bridge</span>
      </a>
      <button
        type="button"
        class="icon-button sidebar-toggle"
        :title="t(isCollapsed ? 'next.expand' : 'next.collapse')"
        :aria-label="t(isCollapsed ? 'next.expand' : 'next.collapse')"
        @click="toggleCollapsed"
      >
        <v-icon size="18">{{ isCollapsed ? 'mdi-chevron-double-right' : 'mdi-chevron-double-left' }}</v-icon>
      </button>
      <button
        type="button"
        class="icon-button menu-close"
        :title="t('next.closeMenu')"
        :aria-label="t('next.closeMenu')"
        @click="menuOpen = false"
      >
        <v-icon size="18">mdi-chevron-double-left</v-icon>
      </button>
    </div>
    <template v-for="group in sectionGroups" :key="group.id">
      <h2>
        <span class="text">{{ t(`next.${group.id}`) }}</span>
      </h2>
      <a
        v-for="section in group.sections"
        :key="section.id"
        class="link"
        :href="`#${section.id}`"
        :title="isCollapsed ? t(`next.${section.id}`) : undefined"
        :aria-current="section.id === current ? 'page' : undefined"
        @click="menuOpen = false"
      >
        <v-icon size="18" :icon="section.icon" />
        <span class="text">{{ t(`next.${section.id}`) }}</span>
      </a>
    </template>
    <div class="foot">
      <div class="account">
        <span class="name text">{{ username }}</span>
        <ThemeMenu :theme="theme" @update:theme="emit('update:theme', $event)" @classic="emit('classic')" />
        <button
          type="button"
          class="icon-button"
          :title="t('next.logOut')"
          :aria-label="t('next.logOut')"
          @click="emit('logout')"
        >
          <v-icon size="18">mdi-logout</v-icon>
        </button>
      </div>
      <span class="text">{{ version }}</span>
    </div>
  </nav>
  <div v-if="menuOpen" class="scrim" @click="menuOpen = false" />
</template>

<script setup lang="ts">
import { nextTick, onMounted, onUnmounted, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import type { NewUiTheme } from '../composables/useUiVersion'
import { loadStored, saveStored } from '../utils/storage'
import { sectionGroups, type SectionId } from './sections'
import ThemeMenu from './ThemeMenu.vue'

defineProps<{ current: SectionId; username: string; version: string; theme: NewUiTheme }>()
const emit = defineEmits<{ 'update:theme': [theme: NewUiTheme]; classic: []; logout: [] }>()
const menuOpen = defineModel<boolean>('menuOpen', { required: true })

const { t } = useI18n()

// Only the icons, in wide windows. Narrow ones have the menu, which is always whole.
const COLLAPSED_KEY = 'newUiSidebarCollapsed'
const isCollapsed = ref(loadStored<boolean>(COLLAPSED_KEY) === true)
const toggleCollapsed = () => {
  isCollapsed.value = !isCollapsed.value
  saveStored(COLLAPSED_KEY, isCollapsed.value)
}

// On narrow screens the keyboard follows the menu, and returns to where it was.
const sidebar = ref<HTMLElement | null>(null)
let focusedBefore: Element | null = null
watch(menuOpen, async isOpen => {
  if (isOpen) focusedBefore = document.activeElement
  await nextTick()
  if (isOpen) sidebar.value?.querySelector<HTMLElement>('.link')?.focus()
  else if (focusedBefore instanceof HTMLElement) focusedBefore.focus()
})

const onKeydown = (event: KeyboardEvent) => {
  if (event.key === 'Escape') menuOpen.value = false
}
onMounted(() => window.addEventListener('keydown', onKeydown))
onUnmounted(() => window.removeEventListener('keydown', onKeydown))
</script>

<style scoped>
.sidebar {
  position: sticky;
  top: 0;
  display: flex;
  flex-direction: column;
  width: 200px;
  height: 100vh;
  height: 100dvh;
  padding: 16px 12px;
  overflow: auto;
  border-right: 1px solid var(--line);
}

.top {
  display: flex;
  align-items: center;
  justify-content: space-between;
  padding-bottom: 8px;
}

.brand {
  display: flex;
  align-items: center;
  gap: 10px;
  padding-left: 8px;
  font-size: 16px;
  font-weight: 650;
}

.brand svg {
  width: 30px;
  height: 18px;
  fill: var(--brand);
}

h2 {
  margin: 14px 8px 4px;
  color: var(--faint);
  font-size: 12px;
  font-weight: 500;
}

.link {
  display: flex;
  flex: none;
  align-items: center;
  gap: 10px;
  height: 32px;
  padding: 0 8px;
  border-radius: 3px;
  color: var(--soft);
}

.link:hover {
  background: var(--panel);
  color: var(--text);
}

.link[aria-current] {
  background: var(--raise);
  box-shadow: inset 4px 0 var(--brand);
  color: var(--text);
  font-weight: 600;
}

.foot {
  margin-top: auto;
  padding: 14px 8px 0;
  color: var(--faint);
  font-size: 12px;
}

.account {
  display: flex;
  align-items: center;
  gap: 4px;
  color: var(--text);
  font-size: 14px;
}

.name {
  flex: 1;
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
}

@media (min-width: 1101px) {
  .top .menu-close {
    display: none;
  }

  .collapsed {
    width: 57px;
    scrollbar-width: none;
  }

  /* Screen readers still read it. */
  .collapsed .text {
    position: absolute;
    width: 1px;
    height: 1px;
    overflow: hidden;
    clip-path: inset(50%);
  }

  .collapsed .top,
  .collapsed .account {
    flex-direction: column;
    gap: 10px;
  }

  .collapsed .brand {
    padding: 0;
  }

  .collapsed h2 {
    flex: none;
    height: 1px;
    margin: 8px 4px;
    background: var(--line);
  }

  .collapsed .link {
    justify-content: center;
    padding: 0;
  }

  .collapsed .foot {
    padding: 14px 0 0;
  }
}

@media (max-width: 1100px) {
  .top .sidebar-toggle {
    display: none;
  }

  .sidebar {
    position: fixed;
    left: 0;
    z-index: 1010;
    width: 250px;
    background: var(--bg);
    transform: translateX(-100%);
    transition:
      transform 0.18s,
      visibility 0.18s;
    visibility: hidden;
  }

  .sidebar.open {
    transform: none;
    transition: transform 0.18s; /* visible at once, or it cannot take the focus */
    visibility: visible;
  }

  .scrim {
    position: fixed;
    inset: 0;
    z-index: 1009;
    background: rgba(0, 0, 0, 0.6);
  }

  .link {
    height: 42px;
  }
}
</style>
