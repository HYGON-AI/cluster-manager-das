import { describe, expect, it } from 'vitest'
import { toPickerDate, fromPickerDate } from '@/components/ShanghaiDatePicker'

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
})
