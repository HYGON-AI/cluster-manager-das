import type { PrimusBenchModelGroupResult, PrimusBenchResultStatus } from '@/services/opsjobs/type'

const severity: Record<string, number> = {
  SUCCESS: 0, SKIPPED: 1, UNRATED: 2, WARNING: 3, NOT_PRODUCED: 4,
  FAILED: 5, TIMEOUT: 5, STOPPED: 5,
}
export const normalizeStatus = (status?: string): PrimusBenchResultStatus => {
  const value = (status || 'NOT_PRODUCED').trim().toUpperCase()
  return (['HEALTHY', 'SUCCEEDED'].includes(value) ? 'SUCCESS' : value) as PrimusBenchResultStatus
}
export const worst = (statuses: string[]): PrimusBenchResultStatus => statuses
  .map(normalizeStatus)
  .sort((a, b) => (severity[b] ?? 4) - (severity[a] ?? 4))[0] || 'NOT_PRODUCED'

export const modelSuiteStatus = (
  summary: string | undefined, groups: PrimusBenchModelGroupResult[], statuses: string[],
): PrimusBenchResultStatus => worst([
  ...(summary ? [summary] : []), ...statuses,
  ...groups.flatMap((group) => [
    group.status,
    ...(group.nodeResults || []).flatMap((node) => [
      node.status, ...node.results.map((result) => result.status),
    ]),
  ]),
])

// A completed checks Pod does not determine the parent benchmark lifecycle.
export const benchmarkPhase = (parentPhase?: string, checksPhase?: string): string => {
  if (['Succeeded', 'Failed', 'Stopped'].includes(parentPhase || '')) return parentPhase!
  if (parentPhase === 'Running') return 'Running'
  if (parentPhase === 'Pending' && ['Running', 'Succeeded', 'Failed', 'Stopped'].includes(checksPhase || '')) return 'Running'
  return parentPhase || 'Pending'
}
