import type {
  TrainingAnalysisEvent,
  TrainingDiagnosisResponse,
  TrainingNodeFault,
  TrainingOperatorEvent,
} from '@/services/workload/type'

export type TimelineSource = 'trainingAnalysis' | 'nodeAgent' | 'trainingOperator'

export interface TimelineEntry {
  id: string
  source: TimelineSource
  time: string
  title: string
  severity: string
  dispatch?: string
  pod?: string
  node?: string
  rank?: number
  training?: TrainingAnalysisEvent
  nodeFault?: TrainingNodeFault
  operator?: TrainingOperatorEvent
  executedActions: string[]
  suggestedActions: string[]
}

const SOURCE_ORDER: Record<TimelineSource, number> = {
  trainingAnalysis: 0,
  nodeAgent: 1,
  trainingOperator: 2,
}

const toMs = (value?: string) => {
  if (!value) return Number.NaN
  const parsed = Date.parse(value)
  return Number.isNaN(parsed) ? Number.NaN : parsed
}

const unique = (items: Array<string | undefined>) =>
  Array.from(new Set(items.filter(Boolean) as string[]))

export const compareTimelineEntries = (left: TimelineEntry, right: TimelineEntry) => {
  const leftTime = toMs(left.time)
  const rightTime = toMs(right.time)
  const leftValid = Number.isFinite(leftTime)
  const rightValid = Number.isFinite(rightTime)
  if (leftValid && rightValid && leftTime !== rightTime) return leftTime - rightTime
  if (leftValid !== rightValid) return leftValid ? -1 : 1
  const sourceDelta = SOURCE_ORDER[left.source] - SOURCE_ORDER[right.source]
  return sourceDelta || left.id.localeCompare(right.id)
}

// Every source remains an independent event with its own timestamp. Correlation
// must never replace one source's time with another source's time.
export const buildTrainingFaultTimeline = (
  diagnosis: TrainingDiagnosisResponse,
): TimelineEntry[] => {
  const entries: TimelineEntry[] = [
    ...diagnosis.trainingEvents.map<TimelineEntry>((training) => ({
      id: `training-${training.id}`,
      source: 'trainingAnalysis',
      time: training.firstSeen,
      title: training.category || training.rule,
      severity: training.severity,
      dispatch: training.dispatch,
      pod: training.pod,
      node: training.node,
      rank: training.rank,
      training,
      executedActions: unique(training.executedActions),
      suggestedActions: unique(training.suggestedActions),
    })),
    ...diagnosis.nodeFaults.map<TimelineEntry>((fault) => ({
      id: `node-${fault.id}`,
      source: 'nodeAgent',
      time: fault.creationTime,
      title: 'Node Agent 检测到节点故障',
      severity: fault.open ? 'Critical' : 'Warning',
      node: fault.nodeId,
      nodeFault: fault,
      executedActions: unique([fault.action]),
      suggestedActions: [],
    })),
    ...diagnosis.operatorEvents.map<TimelineEntry>((operator) => ({
      id: `operator-${operator.id}`,
      source: 'trainingOperator',
      time: operator.lastTransitionTime,
      title: 'Training Operator 检测到任务异常',
      severity: operator.severity,
      operator,
      executedActions: [],
      suggestedActions: [],
    })),
  ]

  return entries.sort(compareTimelineEntries)
}
