import { describe, expect, it } from 'vitest'
import { formatDisplayTime, formatDisplayISO, formatDiagnosticText } from '../displayTime'

describe('Shanghai display time', () => {
  it.each([
    '2026-11-19T02:06:47Z', '2026-11-19T10:06:47+08:00',
    '2026-11-18T18:06:47-08:00', '2026-11-19 02:06:47',
    '2026-11-19 02:06:47 +0000 UTC',
  ])('renders the same instant in Shanghai: %s', value => {
    expect(formatDisplayTime(value)).toBe('2026-11-19 10:06:47')
  })
  it('handles day/year boundaries and midnight without 24:00', () => {
    expect(formatDisplayTime('2026-12-31T16:00:00Z')).toBe('2027-01-01 00:00:00')
    expect(formatDisplayTime('2026-11-19T18:06:47Z')).toBe('2026-11-20 02:06:47')
  })
  it('preserves the instant and fractional precision in an export', () => {
    const raw='2026-11-19T18:06:47.123456789Z'
    const displayed=formatDisplayISO(raw)
    expect(displayed).toBe('2026-11-20T02:06:47.123456789+08:00')
    expect(Date.parse(displayed)).toBe(Date.parse(raw))
  })
  it('converts report prose, but leaves log locators and identifiers alone', () => {
    const raw='last activity 2026-11-19T18:06:47Z; https://example/log?since=2026-11-19T18:06:47Z /logs/job-2026-11-19T18:06:47Z'
    const result=formatDiagnosticText(raw)
    expect(result).toBe('last activity 2026-11-20T02:06:47+08:00; https://example/log?since=2026-11-19T18:06:47Z /logs/job-2026-11-19T18:06:47Z')
    expect(formatDiagnosticText(result)).toBe(result)
  })
  it('does not mutate dates used for ordering and queries', () => {
    const raw=new Date('2026-11-19T02:06:47Z');const before=raw.toISOString()
    formatDisplayTime(raw);formatDisplayISO(raw)
    expect(raw.toISOString()).toBe(before)
    expect(formatDisplayTime(null)).toBe('-')
    expect(formatDisplayTime('invalid')).toBe('-')
    expect(formatDisplayTime('0001-01-01T00:00:00Z')).toBe('-')
  })
})
