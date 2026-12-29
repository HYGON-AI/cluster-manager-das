// @vitest-environment happy-dom

import { mount } from '@vue/test-utils'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { nextTick } from 'vue'
import DateRangeFilter from '../DateRangeFilter.vue'

const DatePickerStub = {
  props: ['modelValue'],
  emits: ['update:modelValue', 'change'],
  template: '<button data-test="clear" @click="$emit(\'update:modelValue\', null); $emit(\'change\')">clear</button>',
}

const mountFilter = (initialRange?: { since: string; until: string }) => mount(DateRangeFilter, {
  props: { initialRange },
  global: { stubs: { 'el-date-picker': DatePickerStub } },
})

describe('DateRangeFilter', () => {
  beforeEach(() => {
    vi.useFakeTimers()
    vi.setSystemTime(new Date('2026-09-03T04:05:06.789Z'))
  })

  afterEach(() => vi.useRealTimers())

  it('keeps the existing first event argument and adds init metadata', async () => {
    const range = {
      since: '2025-01-01T00:00:00.000Z',
      until: '2025-02-01T00:00:00.000Z',
    }
    const wrapper = mountFilter(range)
    await nextTick()
    expect(wrapper.emitted('change')?.[0]).toEqual([range, { source: 'init' }])
  })

  it('recomputes both rolling bounds from the same instant', async () => {
    const wrapper = mountFilter()
    await nextTick()
    ;(wrapper.vm as any).refreshRolling()
    await nextTick()
    expect(wrapper.emitted('change')?.at(-1)).toEqual([{
      since: '2025-09-03T04:05:06.789Z',
      until: '2026-09-03T04:05:06.789Z',
    }, { source: 'refresh' }])
  })

  it('turns picker clear into a fresh live range', async () => {
    const wrapper = mountFilter({
      since: '2024-01-01T00:00:00.000Z',
      until: '2024-02-01T00:00:00.000Z',
    })
    await nextTick()
    await wrapper.get('[data-test="clear"]').trigger('click')
    expect(wrapper.emitted('change')?.at(-1)).toEqual([{
      since: '2025-09-03T04:05:06.789Z',
      until: '2026-09-03T04:05:06.789Z',
    }, { source: 'clear' }])
  })
})
