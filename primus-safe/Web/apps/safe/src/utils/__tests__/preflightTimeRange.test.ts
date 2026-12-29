import { describe, expect, it } from 'vitest'
import {
  hasPreflightTimeQuery,
  isCanonicalUtcTimestamp,
  readPreflightTimeRange,
  rollingOneYearRange,
  withoutPreflightTimeQuery,
} from '../preflightTimeRange'

describe('preflight time range', () => {
  it('creates a rolling one-year range from one captured instant', () => {
    expect(rollingOneYearRange(new Date('2026-09-03T04:05:06.789Z'))).toEqual({
      since: '2025-09-03T04:05:06.789Z',
      until: '2026-09-03T04:05:06.789Z',
    })
  })

  it('accepts only canonical UTC timestamps and an ordered complete pair', () => {
    expect(isCanonicalUtcTimestamp('2026-09-03T04:05:06.789Z')).toBe(true)
    expect(isCanonicalUtcTimestamp('2026-09-03T04:05:06Z')).toBe(false)
    expect(isCanonicalUtcTimestamp('2026-02-30T04:05:06.789Z')).toBe(false)
    expect(readPreflightTimeRange({
      since: '2025-09-03T04:05:06.789Z',
      until: '2026-09-03T04:05:06.789Z',
    })).toEqual({
      since: '2025-09-03T04:05:06.789Z',
      until: '2026-09-03T04:05:06.789Z',
    })
    expect(readPreflightTimeRange({
      since: '2026-09-03T04:05:06.789Z',
      until: '2025-09-03T04:05:06.789Z',
    })).toBeNull()
  })

  it('rejects arrays and removes an invalid/partial pair atomically', () => {
    const query = { page: '2', since: ['2025-09-03T04:05:06.789Z'], until: null }
    expect(readPreflightTimeRange(query)).toBeNull()
    expect(hasPreflightTimeQuery(query)).toBe(true)
    expect(withoutPreflightTimeQuery(query)).toEqual({ page: '2' })
  })
})
