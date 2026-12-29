import { describe, expect, it } from 'vitest'
import { decodeScheduleFromApi, formatTimeStr, toUTCISOString } from '../index'
describe('Shanghai scheduling display', () => {
  it('round trips a displayed schedule without changing its instant', () => {
    const raw='2026-11-19T18:06:00Z'
    expect(decodeScheduleFromApi(raw)).toBe('2026-11-20 02:06')
    expect(toUTCISOString(decodeScheduleFromApi(raw)!)).toBe('2026-11-19T18:06:00.000Z')
  })
  it('uses Shanghai even when a legacy caller specifies a different display zone', () => {
    expect(formatTimeStr('2026-11-19T02:06:47Z', 'America/Los_Angeles')).toBe('2026-11-19 10:06:47')
  })
})
