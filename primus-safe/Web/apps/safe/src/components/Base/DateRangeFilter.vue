<template>
  <div class="date-range-filter">
    <ShanghaiDatePicker
      v-model="dateRange"
      type="datetimerange"
      range-separator="To"
      start-placeholder="Start time"
      end-placeholder="End time"
      @change="onDateRangeChange"
    />
  </div>
</template>

<script lang="ts" setup>
import ShanghaiDatePicker from '@/components/ShanghaiDatePicker'
import { ref, onMounted } from 'vue'

const props = defineProps<{
  /** Optional initial range (e.g. restored from the URL). Falls back to the last-year default. */
  initialRange?: { since?: string; until?: string }
}>()

type DateRangeChangeSource = 'init' | 'user' | 'refresh' | 'clear'

const emit = defineEmits<{
  (e: 'change', val: { since: string; until: string }, meta: { source: DateRangeChangeSource }): void
}>()

const dateRange = ref<[Date, Date] | null>(null)

const getDefaultRange = (now = new Date()): [Date, Date] => {
  const end = new Date(now.getTime())
  const start = new Date(now.getTime())
  start.setFullYear(start.getFullYear() - 1)
  return [start, end]
}

const emitChange = (source: DateRangeChangeSource) => {
  if (dateRange.value) {
    emit('change', {
      since: dateRange.value[0].toISOString(),
      until: dateRange.value[1].toISOString(),
    }, { source })
  }
}

const onDateRangeChange = () => {
  if (!dateRange.value) {
    dateRange.value = getDefaultRange()
    emitChange('clear')
    return
  }
  emitChange('user')
}

const refresh = () => {
  const current = dateRange.value
  dateRange.value = [current ? current[0] : getDefaultRange()[0], new Date()]
  emitChange('refresh')
}

const refreshRolling = () => {
  dateRange.value = getDefaultRange()
  emitChange('refresh')
}

const setRange = (range: { since: string; until: string }) => {
  dateRange.value = [new Date(range.since), new Date(range.until)]
}

onMounted(() => {
  const init = props.initialRange
  if (init?.since && init?.until) {
    dateRange.value = [new Date(init.since), new Date(init.until)]
  } else {
    dateRange.value = getDefaultRange()
  }
  emitChange('init')
})

defineExpose({ refresh, refreshRolling, setRange })
</script>

<style scoped>
.date-range-filter {
  width: 380px;
}
.date-range-filter :deep(.el-date-editor) {
  width: 100% !important;
}
</style>
