import { describe, expect, it } from 'vitest'
import {
  buildGpuStats,
  buildGpuUsageSeries,
  formatDateWithTimezone,
  unwrapGpuAggregationRows,
  loadGpuAggregationRows,
} from './gpuUsage'

const rows = [
  {
    stat_hour: '2026-07-08T01:00:00Z',
    avg_utilization: 0.5,
    allocation_rate: 75,
    active_workload_count: 4,
  },
  {
    stat_hour: '2026-07-08T02:00:00Z',
    avg_utilization: 80,
    allocation_rate: 0.25,
    active_workload_count: 6,
  },
]

describe('homepage gpu usage helpers', () => {
  it('unwraps Lens namespace hourly stats from supported response shapes', () => {
    expect(unwrapGpuAggregationRows({ data: { data: rows } })).toEqual(rows)
    expect(unwrapGpuAggregationRows({ data: rows })).toEqual(rows)
    expect(unwrapGpuAggregationRows(rows)).toEqual(rows)
    expect(unwrapGpuAggregationRows({ meta: { code: 0 }, data: { data: rows } })).toEqual(rows)
    expect(unwrapGpuAggregationRows({ data: [] })).toEqual([])
  })

  it('normalizes 0-1 and 0-100 percentage values when computing summary stats', () => {
    expect(buildGpuStats(rows)).toEqual({
      avgUtilization: '65.0',
      avgAllocation: '50.0',
      totalWorkloads: 4,
      lowUtilization: 0,
    })
  })

  it('does not count missing utilization samples as low utilization', () => {
    expect(
      buildGpuStats([
        { stat_hour: '2026-07-08T01:00:00Z', avg_utilization: null, allocation_rate: null },
        { stat_hour: '2026-07-08T02:00:00Z', avg_utilization: 0.2, allocation_rate: 0.4 },
      ]),
    ).toMatchObject({
      avgUtilization: '20.0',
      avgAllocation: '40.0',
      lowUtilization: 1,
    })
  })

  it('builds chart series in chronological order', () => {
    const series = buildGpuUsageSeries(rows)

    expect(series.utilization).toEqual([50, 80])
    expect(series.allocation).toEqual([75, 25])
    expect(series.times).toHaveLength(2)
  })

  it('formats dates with local timezone offset for Lens queries', () => {
    expect(formatDateWithTimezone(new Date('2026-07-08T01:02:03+08:00'))).toMatch(
      /^2026-07-0[78]T\d{2}:02:03[+-]\d{2}:\d{2}$/,
    )
  })

  it.each([
    '<!doctype html><html>SPA fallback</html>', null,
    { meta: { code: 5000, message: 'missing table' }, data: [] },
    { data: { meta: { code: 5000 }, data: [] } },
    { data: [{ stat_hour: 'invalid date' }] },
    { data: [{ stat_hour: rows[0].stat_hour, avg_utilization: '50' }] },
  ])('rejects invalid responses instead of treating them as empty data', (response) => {
    expect(() => unwrapGpuAggregationRows(response)).toThrow()
  })

  it('distinguishes missing metrics from measured zero values', () => {
    expect(buildGpuStats([])).toEqual({
      avgUtilization: '—', avgAllocation: '—', totalWorkloads: '—', lowUtilization: '—',
    })
    expect(buildGpuStats([{ stat_hour: rows[0].stat_hour, avg_utilization: 0,
      allocation_rate: 0, active_workload_count: 0 }])).toEqual({
      avgUtilization: '0.0', avgAllocation: '0.0', totalWorkloads: 0, lowUtilization: 1,
    })
    expect(buildGpuUsageSeries([{ stat_hour: rows[0].stat_hour }]).utilization).toEqual([null])
  })

  it('loads all hourly records for a seven-day interval', async () => {
    const all = Array.from({ length: 168 }, (_, hour) => ({
      stat_hour: new Date(Date.UTC(2026, 10, 11, hour)).toISOString(),
    }))
    const pages: number[] = []
    const result = await loadGpuAggregationRows(async (page) => {
      pages.push(page)
      return { meta: { code: 0 }, data: { data: all.slice((page - 1) * 20, page * 20) } }
    })
    expect(result).toEqual(all)
    expect(pages).toEqual([1, 2, 3, 4, 5, 6, 7, 8, 9])
  })

  it('stops pagination when the selected workspace or range changes', async () => {
    let current = true
    let calls = 0
    const result = await loadGpuAggregationRows(async () => {
      calls++
      current = false
      return rows
    }, () => current)
    expect(result).toEqual([])
    expect(calls).toBe(1)
  })

  it('rejects a server that repeatedly returns the first page', async () => {
    const batch = Array.from({ length: 20 }, (_, hour) => ({
      stat_hour: new Date(Date.UTC(2026, 10, 11, hour)).toISOString(),
    }))
    await expect(loadGpuAggregationRows(async () => batch)).rejects.toThrow('重复分页')
  })
})
