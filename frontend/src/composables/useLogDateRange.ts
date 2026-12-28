import { computed, readonly, ref, type UnwrapNestedRefs } from 'vue'
import { todayInSingapore } from '../utils/reportPeriod'

export type DateUnit = 'day' | 'week' | 'month'

const twoDigits = (value: number) => String(value).padStart(2, '0')
const toDateString = (date: Date) =>
  `${date.getFullYear()}-${twoDigits(date.getMonth() + 1)}-${twoDigits(date.getDate())}`
const addDays = (date: Date, days: number) => new Date(date.getFullYear(), date.getMonth(), date.getDate() + days)

const firstAndLastDay = (date: Date, unit: DateUnit): [Date, Date] => {
  switch (unit) {
    case 'day':
      return [date, date]
    case 'week': {
      const monday = addDays(date, -((date.getDay() + 6) % 7))
      return [monday, addDays(monday, 6)]
    }
    case 'month':
      return [new Date(date.getFullYear(), date.getMonth(), 1), new Date(date.getFullYear(), date.getMonth() + 1, 0)]
  }
}

// The statistics have days in Singapore time, wherever the browser is.
const today = () => {
  const [year, month, day] = todayInSingapore().split('-').map(Number)
  return new Date(year, month - 1, day)
}

// The day, week or month whose requests are shown.
export const useLogDateRange = () => {
  const unit = ref<DateUnit>('day')
  const date = ref(today())
  const openedOn = ref(date.value) // a period that was current when it was opened stays so after midnight
  const open = (newDate: Date) => {
    date.value = newDate
    openedOn.value = today()
  }
  const setUnit = (newUnit: DateUnit) => {
    unit.value = newUnit
    open(today())
  }

  const days = computed(() => firstAndLastDay(date.value, unit.value))
  const range = computed(() => ({
    from: `${toDateString(days.value[0])}T00:00:00+08:00`,
    to: `${toDateString(days.value[1])}T23:59:59+08:00`
  }))
  const isCurrent = computed(() => {
    const [firstToday] = firstAndLastDay(openedOn.value, unit.value)
    return toDateString(days.value[0]) === toDateString(firstToday)
  })

  const move = (step: 1 | -1) => {
    const current = date.value
    // From the first day: the 31st does not exist in every month.
    if (unit.value === 'month') open(new Date(current.getFullYear(), current.getMonth() + step, 1))
    else open(addDays(current, step * (unit.value === 'week' ? 7 : 1)))
  }

  return {
    unit: readonly(unit),
    setUnit,
    range,
    isCurrent,
    year: computed(() => String(date.value.getFullYear())),
    month: computed(() => twoDigits(date.value.getMonth() + 1)),
    days: computed(() => {
      const [first, last] = days.value.map(day => twoDigits(day.getDate()))
      return unit.value === 'day' ? first : `${first}-${last}`
    }),
    previous: () => move(-1),
    next: () => {
      if (!isCurrent.value) move(1)
    }
  }
}

export type LogDateRange = UnwrapNestedRefs<ReturnType<typeof useLogDateRange>>
