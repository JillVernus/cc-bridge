<template>
  <p class="intro">{{ t('nextChannels.routing.messagesIntro') }}</p>
  <section v-for="pattern in COMPOSITE_PATTERNS" :key="pattern" class="box rule">
    <h3>{{ t('nextChannels.routing.modelsWith', { pattern }) }}</h3>
    <div v-for="(target, index) in modelChains[pattern]" :key="index" class="step">
      <span>{{ index ? t('nextChannels.routing.then') : t('nextChannels.routing.sendTo') }}</span>
      <select
        class="select"
        :value="target"
        :aria-label="index ? t('nextChannels.routing.backup') : t('nextChannels.routing.channel')"
        @change="updateChannelAt(pattern, index, ($event.target as HTMLSelectElement).value)"
      >
        <option value="" disabled>{{ t('nextChannels.routing.choose') }}</option>
        <optgroup v-for="pool in pools" :key="pool" :label="t(`nextChannels.routing.pools.${pool}`)">
          <option
            v-for="option in getAvailableTargetsFor(pattern, index).filter(option => option.pool === pool)"
            :key="option.key"
            :value="option.key"
          >
            {{ option.name }}
          </option>
        </optgroup>
        <option v-if="target && !isKnown(target)" :value="target">{{ t('responsesComposite.missingChannel') }}</option>
      </select>
      <button
        type="button"
        class="icon-button"
        :disabled="!index"
        :aria-label="t('nextForm.moveUp')"
        @click="moveUp(pattern, index)"
      >
        <v-icon size="18">mdi-arrow-up</v-icon>
      </button>
      <button
        type="button"
        class="icon-button"
        :aria-label="t('nextChannels.routing.removeChannel')"
        @click="removeChannelAt(pattern, index)"
      >
        <v-icon size="18">mdi-close</v-icon>
      </button>
    </div>
    <div class="step">
      <span />
      <button
        type="button"
        class="link-button"
        :disabled="modelChains[pattern].length >= availableCompositeTargets.length"
        @click="addChannelSlot(pattern)"
      >
        <v-icon size="16">mdi-plus</v-icon>{{ t('nextChannels.routing.addBackup') }}
      </button>
      <span v-if="!isModelValid(pattern)" class="problem">{{ t('nextChannels.routing.twoNeeded') }}</span>
    </div>
  </section>
</template>

<script setup lang="ts">
import { toRef } from 'vue'
import { useI18n } from 'vue-i18n'
import { useMessagesCompositeChains } from '../../composables/useMessagesCompositeChains'
import type { Channel, CompositeMapping } from '../../services/api'
import { COMPOSITE_PATTERNS } from '../../utils/compositeMappings'

const props = defineProps<{ messagesChannels: Channel[]; responsesChannels: Channel[] }>()
const mappings = defineModel<CompositeMapping[]>({ required: true })

const { t } = useI18n()
const pools = ['messages', 'responses'] as const

const {
  modelChains,
  availableCompositeTargets,
  getAvailableTargetsFor,
  updateChannelAt,
  removeChannelAt,
  addChannelSlot,
  onDragEnd: setChain,
  isModelValid
} = useMessagesCompositeChains({
  mappings,
  messagesChannels: toRef(props, 'messagesChannels'),
  responsesChannels: toRef(props, 'responsesChannels'),
  onChange: changed => (mappings.value = changed)
})

const isKnown = (target: string) => availableCompositeTargets.value.some(option => option.key === target)
const moveUp = (pattern: string, index: number) => {
  const chain = [...modelChains[pattern]]
  chain.splice(index - 1, 0, ...chain.splice(index, 1))
  setChain(pattern, chain)
}
</script>

<style scoped src="./routing.css"></style>
