import { describe, expect, it } from 'vitest'
import { mergeStageMeasurements, measurementValue, measurementSummary } from './primusBenchMeasurements'

describe('PrimusBench measured results', () => {
  it('recovers rank-zero stage values without overwriting per-node evidence', () => {
    const stage = [{ results: [{ name: 'storage', suite: 'storage', metrics: { writeMiBps: 10832.66 } }] }]
    const nodes = [0, 1].map(nodeRank => ({ nodeRank, results: [{ name: 'storage', suite: 'storage', metrics: {} }] }))
    const result = mergeStageMeasurements(nodes, stage, 'storage')
    expect(result[0].results[0].metrics).toEqual({ writeMiBps: 10832.66 })
    expect(result[1].results[0].metrics).toEqual({})
    expect(nodes[0].results[0].metrics).toEqual({})
    expect(mergeStageMeasurements([{ nodeRank: 0, results: [{ name: 'storage', suite: 'storage', metrics: { bytes: 42 } }] }], stage, 'storage')[0].results[0].metrics).toEqual({ bytes: 42 })
  })
  it('shows measurements with units and keeps an unrated measurement distinct from a pass', () => {
    expect(measurementValue('bytes', 4294967296)).toBe('4 GiB')
    expect(measurementValue('aggregate_tflops', 2535.779)).toContain('TFLOPS')
    expect(measurementSummary({ status: 'UNRATED', summary: 'storage measurement completed; historical baseline is evaluated by the service' })).toContain('尚未')
    expect(measurementSummary({ status: 'FAILED', summary: 'failed' })).toBe('failed')
  })
})
