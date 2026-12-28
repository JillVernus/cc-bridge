<template>
  <span class="blocks" aria-hidden="true">
    <i v-for="block in 10" :key="block" :class="{ on: block <= Math.ceil(percent / 10) }" />
  </span>
</template>

<script setup lang="ts">
defineProps<{ percent: number }>()
</script>

<style scoped>
.blocks {
  display: inline-flex;
  flex: none;
  gap: 2px;
  vertical-align: middle;
}

i {
  width: 5px;
  height: 11px;
  background: var(--off);
}

/* The part around it can set the colour, for example when little is left. */
.on {
  background: var(--meter, var(--soft));
}
</style>
