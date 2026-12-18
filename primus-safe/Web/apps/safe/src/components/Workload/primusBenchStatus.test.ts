import { describe, expect, it } from 'vitest'
import { benchmarkPhase, modelSuiteStatus } from './primusBenchStatus'

describe('benchmark model result', () => {
  it('does not allow a successful summary to hide a failed model group', () => {
    expect(modelSuiteStatus('HEALTHY', [{ status: 'FAILED' }], [])).toBe('FAILED')
  })
  it('includes nested model checks in the summary', () => {
    expect(modelSuiteStatus('SUCCESS', [{ status: 'HEALTHY', nodeResults: [{
      nodeRank: 0, nodeName: 'node', status: 'HEALTHY', results: [{
        suite: 'model', name: 'model.training', status: 'FAILED',
      }],
    }] }], [])).toBe('FAILED')
  })
  it('accepts successful groups and preserves timeouts', () => {
    expect(modelSuiteStatus(undefined, [{ status: 'HEALTHY' }], [])).toBe('SUCCESS')
    expect(modelSuiteStatus('SUCCESS', [{ status: 'TIMEOUT' }], [])).toBe('TIMEOUT')
    expect(modelSuiteStatus(undefined, [], [])).toBe('NOT_PRODUCED')
  })
})

describe('benchmark lifecycle in the Pods tab', () => {
  it('keeps running after checks fail while model is queued or running', () => {
    expect(benchmarkPhase('Running', 'Failed')).toBe('Running')
    expect(benchmarkPhase('Pending', 'Failed')).toBe('Running')
    expect(benchmarkPhase('Pending', 'Succeeded')).toBe('Running')
  })
  it('uses only the parent final outcome', () => {
    expect(benchmarkPhase('Failed', 'Succeeded')).toBe('Failed')
    expect(benchmarkPhase('Succeeded', 'Failed')).toBe('Succeeded')
    expect(benchmarkPhase('Stopped', 'Running')).toBe('Stopped')
    expect(benchmarkPhase('Pending', 'Pending')).toBe('Pending')
  })
})
