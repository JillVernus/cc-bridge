<template>
  <section>
    <h3>
      {{ title }}<span v-if="highest > 0" class="highest">{{ t('nextReport.upTo', { value: format(highest) }) }}</span>
    </h3>
    <div class="bars" :style="columns">
      <v-tooltip v-for="day in days" :key="day.date" location="bottom" open-on-click :text="describe(day)">
        <template v-slot:activator="{ props: tooltip }">
          <div v-bind="tooltip" class="bar" role="img" :aria-label="describe(day)">
            <i :style="{ height: `${blocksOf(day.value) * BLOCK_HEIGHT}px` }" />
          </div>
        </template>
      </v-tooltip>
    </div>
    <div class="axis" aria-hidden="true">
      <span>{{ dayName(days[0].date) }}</span>
      <span v-if="days.length > 2">{{ dayName(days[Math.floor(days.length / 2)].date) }}</span>
      <span>{{ dayName(days[days.length - 1].date) }}</span>
    </div>
  </section>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import { dayOf } from '../time'

export interface DayValue {
  date: string // YYYY-MM-DD
  value: number
  note?: string // more about the value
}

const BLOCK_HEIGHT = 6
const BLOCKS = 12

const props = defineProps<{ title: string; days: DayValue[]; format: (value: number) => string }>()

const { t } = useI18n()

const columns = computed(() => ({ gridTemplateColumns: `repeat(${props.days.length}, minmax(0, 1fr))` }))
const highest = computed(() => props.days.reduce((most, { value }) => Math.max(most, value), 0))
const blocksOf = (value: number) => (value > 0 ? Math.max(1, Math.round((value / highest.value) * BLOCKS)) : 0)

const dayName = (date: string) => dayOf(`${date}T00:00:00+08:00`)
const describe = ({ date, value, note }: DayValue) =>
  `${dayName(date)}: ${[props.format(value), note].filter(Boolean).join(', ')}`
</script>

<style scoped>
section {
  min-width: 0;
}

h3 {
  display: flex;
  justify-content: space-between;
  gap: 10px;
  margin: 0;
  font-size: 13px;
  font-weight: 600;
}

.highest {
  color: var(--faint);
  font-weight: 400;
}

.bars {
  display: grid;
  height: 78px;
  margin-top: 6px;
  border-bottom: 1px solid var(--line);
}

.bar {
  display: flex;
  align-items: flex-end;
  height: 100%;
  padding: 0 min(1px, 8%);
}

.bar:hover {
  background: var(--raise);
}

.bar i {
  width: 100%;
  background: repeating-linear-gradient(to top, var(--brand) 0 4.6px, transparent 4.6px 6px);
  transition: height 0.4s ease-out;
}

.axis {
  display: flex;
  justify-content: space-between;
  margin-top: 3px;
  color: var(--faint);
  font: 11px var(--mono);
  white-space: nowrap;
}
</style>
