<template>
  <nav ref="sidebar" class="sidebar" :class="{ open: menuOpen }" :aria-label="t('next.mainNavigation')">
    <a class="brand" href="#logs" @click="menuOpen = false">
      <svg viewBox="0 0 15 9" aria-hidden="true">
        <path
          d="M2 0h2v9H2zM11 0h2v9h-2zM0 5h15v2H0zM4 2h1v1H4zM5 3h1v1H5zM6 4h3v1H6zM9 3h1v1H9zM10 2h1v1h-1zM1 2h1v1H1zM0 3h1v1H0zM13 2h1v1h-1zM14 3h1v1h-1z"
        />
      </svg>
      CC-Bridge
    </a>
    <template v-for="group in sectionGroups" :key="group.id">
      <h2>{{ t(`next.${group.id}`) }}</h2>
      <a
        v-for="section in group.sections"
        :key="section.id"
        class="link"
        :href="`#${section.id}`"
        :aria-current="section.id === current ? 'page' : undefined"
        @click="menuOpen = false"
      >
        <v-icon size="18" :icon="section.icon" />
        {{ t(`next.${section.id}`) }}
      </a>
    </template>
    <div class="foot">
      <div class="account">
        <span class="name">{{ username }}</span>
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
      {{ version }}
    </div>
  </nav>
  <div v-if="menuOpen" class="scrim" @click="menuOpen = false" />
</template>

<script setup lang="ts">
import { nextTick, onMounted, onUnmounted, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import type { NewUiTheme } from '../composables/useUiVersion'
import { sectionGroups, type SectionId } from './sections'
import ThemeMenu from './ThemeMenu.vue'

defineProps<{ current: SectionId; username: string; version: string; theme: NewUiTheme }>()
const emit = defineEmits<{ 'update:theme': [theme: NewUiTheme]; classic: []; logout: [] }>()
const menuOpen = defineModel<boolean>('menuOpen', { required: true })

const { t } = useI18n()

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
  height: 100vh;
  height: 100dvh;
  padding: 16px 12px;
  overflow: auto;
  border-right: 1px solid var(--line);
}

.brand {
  display: flex;
  align-items: center;
  gap: 10px;
  padding: 0 8px 14px;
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

@media (max-width: 1100px) {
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
