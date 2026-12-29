// @vitest-environment happy-dom
import { mount } from '@vue/test-utils'
import { describe, expect, it } from 'vitest'
import ShanghaiDatePicker, { toPickerDate, fromPickerDate } from '@/components/ShanghaiDatePicker'

describe('Shanghai date picker', () => {
  it('displays Shanghai fields and preserves the exact instant on return', () => {
    const original = new Date('2026-12-31T16:23:45.678Z')
    const view = toPickerDate(original) as Date
    expect([view.getFullYear(), view.getMonth(), view.getDate(), view.getHours()]).toEqual([2027, 0, 1, 0])
    expect((fromPickerDate(view) as Date).getTime()).toBe(original.getTime())
    expect(fromPickerDate(view, true)).toBe('2027-01-01T00:23:45.678+08:00')
    expect(original.toISOString()).toBe('2026-12-31T16:23:45.678Z')
  })
  it('keeps ranges and clearing compatible with API filters', () => {
    const range = [new Date('2026-11-19T00:00:00Z'), new Date('2026-11-19T01:00:00Z')]
    expect(fromPickerDate(toPickerDate(range))).toEqual(range)
    expect(fromPickerDate(null)).toBe(null)
  })
  it('adapts both update and change events without changing schedule strings', async () => {
    const stub = { name: 'ElDatePicker', props: ['modelValue'], template: '<div />' }
    const wrapper = mount(ShanghaiDatePicker, { props: { modelValue: new Date('2026-11-19T01:00:00Z') }, global: { stubs: { ElDatePicker: stub } } })
    const inner = wrapper.findComponent(stub)
    expect(inner.props('modelValue').getHours()).toBe(9)
    const picked = new Date(2026, 10, 19, 10, 0, 0)
    inner.vm.$emit('update:modelValue', picked)
    inner.vm.$emit('change', picked)
    expect((wrapper.emitted('update:modelValue')![0][0] as Date).toISOString()).toBe('2026-11-19T02:00:00.000Z')
    expect((wrapper.emitted('change')![0][0] as Date).toISOString()).toBe('2026-11-19T02:00:00.000Z')
    await wrapper.setProps({ modelValue: '2026-11-19 10:00', valueFormat: 'YYYY-MM-DD HH:mm' })
    expect(inner.props('modelValue')).toBe('2026-11-19 10:00')
  })
})
