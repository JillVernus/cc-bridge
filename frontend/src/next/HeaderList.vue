<template>
  <div class="headers">
    <button v-if="hasHidden" type="button" class="link-button" :aria-pressed="showsHidden" @click="toggle">
      <v-icon size="16">{{ showsHidden ? 'mdi-eye-off-outline' : 'mdi-eye-outline' }}</v-icon>
      {{ t(showsHidden ? 'nextHeaders.hide' : 'nextHeaders.show') }}
    </button>
    <dl v-if="shown.length">
      <template v-for="[name, value] in shown" :key="name">
        <dt>{{ name }}</dt>
        <dd>
          {{ value }}
          <small v-if="removed?.[name]">{{ t('nextHeaders.removed', { rule: removed[name] }) }}</small>
          <small v-if="modified?.[name]">{{ t('nextHeaders.modified', { value: modified[name] }) }}</small>
        </dd>
      </template>
    </dl>
    <p v-else>{{ t('nextHeaders.none') }}</p>
  </div>
</template>

<script setup lang="ts">
import { computed, ref } from 'vue'
import { useI18n } from 'vue-i18n'

type Headers = Record<string, string>

// Headers of a request. Keys and cookies are masked until someone asks for them.
const props = defineProps<{
  headers?: Headers
  raw?: Headers // with the real keys and cookies
  removed?: Headers // the rule that removed a header, by name
  modified?: Headers // what was sent instead, by name
}>()

const { t } = useI18n()

const showsHidden = ref(false)
const toggle = () => {
  showsHidden.value = !showsHidden.value
}
const hasHidden = computed(() =>
  Object.entries(props.raw ?? {}).some(([name, value]) => props.headers?.[name] !== value)
)
const shown = computed(() =>
  Object.entries((showsHidden.value && props.raw) || props.headers || {}).sort(([a], [b]) => a.localeCompare(b))
)
</script>

<style scoped>
dl {
  display: grid;
  grid-template-columns: minmax(110px, auto) minmax(0, 1fr);
  gap: 5px 18px;
  margin: 0;
}

dt {
  color: var(--soft);
  overflow-wrap: anywhere;
}

dd {
  margin: 0;
  font: 13px var(--mono);
  overflow-wrap: anywhere;
}

small {
  display: block;
  color: var(--warn);
  font: 12px var(--ui);
}

p {
  margin: 0;
  color: var(--soft);
}

.link-button {
  margin-bottom: 8px;
}

@media (max-width: 760px) {
  dl {
    grid-template-columns: minmax(0, 1fr);
    gap: 0;
  }

  dd {
    margin-bottom: 8px;
  }
}
</style>
