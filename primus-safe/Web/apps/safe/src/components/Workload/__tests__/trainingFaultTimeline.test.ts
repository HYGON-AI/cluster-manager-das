import { describe, expect, it } from 'vitest'
import type { TrainingDiagnosisResponse } from '@/services/workload/type'
import { buildTrainingFaultTimeline } from '../trainingFaultTimeline'

const diagnosis = (): TrainingDiagnosisResponse => ({
  generatedAt: '2026-09-01T08:00:00Z',
  hasFault: true,
  analysisAvailable: true,
  sources: {},
  sessions: [],
  trainingEvents: [],
  nodeFaults: [],
  operatorEvents: [],
})

describe('buildTrainingFaultTimeline', () => {
  it('interleaves independent source events in chronological order', () => {
    const input = diagnosis()
    input.trainingEvents = [
      {
        id: 'log-1',
        sessionRef: 's',
        dispatch: '1',
        pytorchJobName: 'job',
        pytorchJobUID: 'uid',
        rule: 'nccl-timeout',
        category: 'CollectiveTimeout',
        severity: 'Critical',
        message: 'timeout',
        firstSeen: '2026-09-01T07:05:00Z',
        lastSeen: '2026-09-01T07:05:01Z',
        detectedAt: '2026-09-01T07:05:02Z',
        lastDetectedAt: '2026-09-01T07:05:02Z',
        occurrences: 1,
        overflow: false,
        executedActions: [],
        suggestedActions: [],
        affectedPodCount: 1,
        affectedNodeCount: 1,
        masterCount: 0,
        workerCount: 1,
        rankCount: 1,
        nodeSamples: ['m09r2n10'],
        samples: [],
        open: true,
      },
    ]
    input.nodeFaults = [
      {
        id: 'fault-1',
        nodeId: 'm09r2n10',
        monitorId: '304',
        message: 'disk',
        action: '',
        phase: 'Created',
        clusterId: 'k8s',
        creationTime: '2026-09-01T07:06:00Z',
        open: true,
      },
    ]
    input.operatorEvents = [
      {
        id: 'operator-1',
        type: 'K8sFailed',
        reason: 'pod-failed',
        message: 'failed',
        severity: 'Error',
        lastTransitionTime: '2026-09-01T07:07:00Z',
      },
    ]

    const entries = buildTrainingFaultTimeline(input)

    expect(entries.map((entry) => [entry.source, entry.time])).toEqual([
      ['trainingAnalysis', '2026-09-01T07:05:00Z'],
      ['nodeAgent', '2026-09-01T07:06:00Z'],
      ['trainingOperator', '2026-09-01T07:07:00Z'],
    ])
    expect(entries).toHaveLength(3)
  })

  it('keeps events separate even when their timestamps are within 30 minutes', () => {
    const input = diagnosis()
    input.trainingEvents = [
      {
        id: 'log-1',
        sessionRef: 's',
        dispatch: '1',
        pytorchJobName: 'job',
        pytorchJobUID: 'uid',
        rule: 'hang',
        category: 'Hang',
        severity: 'Error',
        message: 'hang',
        firstSeen: '2026-09-01T07:05:00Z',
        lastSeen: '2026-09-01T07:05:00Z',
        detectedAt: '2026-09-01T07:05:00Z',
        lastDetectedAt: '2026-09-01T07:05:00Z',
        occurrences: 1,
        overflow: false,
        executedActions: [],
        suggestedActions: [],
        affectedPodCount: 1,
        affectedNodeCount: 1,
        masterCount: 1,
        workerCount: 0,
        rankCount: 1,
        nodeSamples: ['m09r2n10'],
        samples: [],
        open: true,
      },
    ]
    input.nodeFaults = [
      {
        id: 'fault-1',
        nodeId: 'm09r2n10',
        monitorId: '304',
        message: 'disk',
        action: '',
        phase: 'Created',
        clusterId: 'k8s',
        creationTime: '2026-09-01T07:05:30Z',
        open: true,
      },
    ]

    const entries = buildTrainingFaultTimeline(input)

    expect(entries.map((entry) => entry.id)).toEqual(['training-log-1', 'node-fault-1'])
    expect(entries[0].nodeFault).toBeUndefined()
    expect(entries[1].training).toBeUndefined()
  })

  it('puts invalid timestamps last with deterministic source ordering', () => {
    const input = diagnosis()
    input.nodeFaults = [
      {
        id: 'fault-2',
        nodeId: 'n',
        monitorId: '1',
        message: 'bad time',
        action: '',
        phase: 'Created',
        clusterId: 'k8s',
        creationTime: 'invalid',
        open: true,
      },
    ]
    input.operatorEvents = [
      {
        id: 'operator-2',
        type: 'K8sFailed',
        reason: 'bad-time',
        message: 'bad time',
        severity: 'Error',
        lastTransitionTime: 'invalid',
      },
    ]

    expect(buildTrainingFaultTimeline(input).map((entry) => entry.source)).toEqual([
      'nodeAgent',
      'trainingOperator',
    ])
  })
})
