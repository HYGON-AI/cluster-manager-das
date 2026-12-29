import { describe, expect, it } from 'vitest'
import {
  arePreflightSnapshotsSettled,
  buildExactNodeRegex,
  canonicalizeNodeSelection,
  isTerminalWorkloadPhase,
  isGrafanaUrlWithinSafeLimit,
  reconcileNodeSelection,
  sameNodeSelection,
  selectLatestDispatchNodes,
  shouldWarnForNodeCount,
  strictWorkloadTime,
  utf8ByteLength,
} from '@/components/Workload/workloadNodeGrafana'

describe('training Grafana helpers', () => {
  it('uses the latest non-empty dispatch and removes blank and duplicate nodes', () => {
    expect(selectLatestDispatchNodes([['old-node'], [], [' node-a ', 'node-b', 'node-a', '']])).toEqual([
      'node-a',
      'node-b',
    ])
    expect(selectLatestDispatchNodes([['node-a'], []])).toEqual(['node-a'])
    expect(selectLatestDispatchNodes(undefined)).toEqual([])
  })

  it('rejects missing, invalid and reversed time ranges', () => {
    expect(strictWorkloadTime(undefined, undefined, undefined)).toBeNull()
    expect(strictWorkloadTime('not-a-time')).toBeNull()
    expect(strictWorkloadTime('2026-08-19 12:00:00', '2026-08-19 11:00:00')).toBeNull()
  })

  it('uses creation time as fallback and keeps a running workload open-ended', () => {
    const range = strictWorkloadTime(undefined, undefined, '2026-08-19 12:00:00')
    expect(range?.[0].toISOString()).toBe('2026-08-19T12:00:00.000Z')
    expect(range?.[1]).toBe('now')
  })

  it('recognizes terminal phases', () => {
    expect(isTerminalWorkloadPhase('Stopped')).toBe(true)
    expect(isTerminalWorkloadPhase('Running')).toBe(false)
  })

  it('canonicalizes selections and ignores API order-only changes', () => {
    expect(canonicalizeNodeSelection(['node-b', ' node-a ', 'node-b'])).toEqual([
      'node-a',
      'node-b',
    ])
    expect(sameNodeSelection(['node-b', 'node-a'], ['node-a', 'node-b'])).toBe(true)
  })

  it('reconciles rescheduled nodes and defines empty-list behavior', () => {
    expect(reconcileNodeSelection(['node-a', 'node-b'], ['node-b', 'old-node'])).toEqual([
      'node-b',
    ])
    expect(reconcileNodeSelection(['node-c', 'node-d'], ['old-node'])).toEqual(['node-c'])
    expect(reconcileNodeSelection([], ['old-node'])).toEqual([])
    expect(reconcileNodeSelection(['node-a'], [])).toEqual(['node-a'])
  })

  it('builds an anchored literal RE2 selector and never matches when empty', () => {
    expect(buildExactNodeRegex(['node.b', 'node+a', 'node(1)'])).toBe(
      '^(?:node\\(1\\)|node\\+a|node\\.b)$',
    )
    expect(buildExactNodeRegex([])).toBe('a^')
  })

  it('measures UTF-8 URL bytes and enforces the configured boundary', () => {
    expect(utf8ByteLength('abc')).toBe(3)
    expect(utf8ByteLength('节点')).toBe(6)
    expect(isGrafanaUrlWithinSafeLimit('1234', 4)).toBe(true)
    expect(isGrafanaUrlWithinSafeLimit('节点', 5)).toBe(false)
  })

  it('warns above eight nodes without imposing a selection limit', () => {
    expect(shouldWarnForNodeCount(8)).toBe(false)
    expect(shouldWarnForNodeCount(9)).toBe(true)
    expect(reconcileNodeSelection(Array.from({ length: 20 }, (_, index) => `node-${index}`), [])).toHaveLength(1)
  })

  it('settles Preflight only after both snapshots are terminal with a fixed valid end time', () => {
    const workload = {
      workloadId: 'job-1',
      phase: 'Succeeded',
      startTime: '2026-08-19T12:00:00Z',
      endTime: '2026-08-19T12:10:00Z',
    }
    expect(arePreflightSnapshotsSettled(workload, { jobId: 'job-1', phase: 'Running' })).toBe(false)
    expect(
      arePreflightSnapshotsSettled(
        { ...workload, endTime: '' },
        { jobId: 'job-1', phase: 'Succeeded' },
      ),
    ).toBe(false)
    expect(arePreflightSnapshotsSettled(workload, { jobId: 'other', phase: 'Succeeded' })).toBe(false)
    expect(arePreflightSnapshotsSettled(workload, { jobId: 'job-1', phase: 'Succeeded' })).toBe(true)
  })
})
