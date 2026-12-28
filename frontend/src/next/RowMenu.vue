<template>
  <v-menu location="bottom end">
    <template #activator="{ props: menu }">
      <button v-bind="menu" type="button" class="icon-button" :aria-label="label">
        <v-icon size="18">mdi-dots-vertical</v-icon>
      </button>
    </template>
    <v-list density="compact">
      <template v-for="(item, index) in items" :key="item?.title ?? index">
        <v-divider v-if="!item" />
        <v-list-item
          v-else
          :prepend-icon="item.icon"
          :title="item.title"
          :base-color="item.danger ? 'error' : undefined"
          @click="item.act"
        />
      </template>
    </v-list>
  </v-menu>
</template>

<script setup lang="ts">
export interface RowMenuItem {
  title: string
  icon: string
  danger?: boolean
  act: () => void
}

// `null` is a line between two groups.
defineProps<{ label: string; items: (RowMenuItem | null)[] }>()
</script>
