const TERMINAL_WORKLOAD_PHASES = new Set(['Succeeded', 'Failed', 'Stopped'])
const TERMINAL_OPS_JOB_PHASES = new Set(['Succeeded', 'Failed'])

export const GRAFANA_NODE_WARNING_THRESHOLD = 8
export const DEFAULT_GRAFANA_URL_LIMIT_BYTES = 7 * 1024

function normalizeNodes(nodes: unknown): string[] {
  if (!Array.isArray(nodes)) return []
  return Array.from(
    new Set(
      nodes
        .filter((node): node is string => typeof node === 'string')
        .map((node) => node.trim())
        .filter(Boolean),
    ),
  )
}

export function canonicalizeNodeSelection(nodes: unknown): string[] {
  return normalizeNodes(nodes).sort()
}

export function sameNodeSelection(left: unknown, right: unknown): boolean {
  const normalizedLeft = canonicalizeNodeSelection(left)
  const normalizedRight = canonicalizeNodeSelection(right)
  return (
    normalizedLeft.length === normalizedRight.length &&
    normalizedLeft.every((node, index) => node === normalizedRight[index])
  )
}

/** Keep valid selected nodes. An available list always yields at least its first node. */
export function reconcileNodeSelection(available: unknown, selected: unknown): string[] {
  const normalizedAvailable = normalizeNodes(available)
  if (!normalizedAvailable.length) return []

  const allowed = new Set(normalizedAvailable)
  const retained = canonicalizeNodeSelection(selected).filter((node) => allowed.has(node))
  return retained.length ? retained : [normalizedAvailable[0]]
}

/** Escape a node name so it can only be interpreted as a literal RE2 alternative. */
export function escapePrometheusRegexLiteral(value: string): string {
  return value.replace(/[\\.^$|?*+()[\]{}]/g, '\\$&')
}

/** A valid Prometheus regex that matches exactly the selected nodes, or nothing when empty. */
export function buildExactNodeRegex(nodes: unknown): string {
  const selected = canonicalizeNodeSelection(nodes)
  if (!selected.length) return 'a^'
  return `^(?:${selected.map(escapePrometheusRegexLiteral).join('|')})$`
}

export function utf8ByteLength(value: string): number {
  return new TextEncoder().encode(value).byteLength
}

export function isGrafanaUrlWithinSafeLimit(
  url: string,
  maxBytes = DEFAULT_GRAFANA_URL_LIMIT_BYTES,
): boolean {
  return maxBytes > 0 && utf8ByteLength(url) <= maxBytes
}

export function shouldWarnForNodeCount(count: number): boolean {
  return count > GRAFANA_NODE_WARNING_THRESHOLD
}

export function isTerminalWorkloadPhase(phase?: string): boolean {
  return !!phase && TERMINAL_WORKLOAD_PHASES.has(phase)
}

export function isTerminalOpsJobPhase(phase?: string): boolean {
  return !!phase && TERMINAL_OPS_JOB_PHASES.has(phase)
}

/** Return the last non-empty dispatch group, with blank and duplicate node names removed. */
export function selectLatestDispatchNodes(groups: unknown): string[] {
  if (!Array.isArray(groups)) return []

  for (let index = groups.length - 1; index >= 0; index -= 1) {
    const group = groups[index]
    if (!Array.isArray(group)) continue
    const nodes = normalizeNodes(group)
    if (nodes.length) return nodes
  }
  return []
}

export function parseUtcDate(value?: string): Date | null {
  if (!value) return null
  const normalized = value.includes('T') ? value : value.replace(' ', 'T')
  const hasZone = /(?:Z|[+-]\d{2}:?\d{2})$/i.test(normalized)
  const date = new Date(hasZone ? normalized : `${normalized}Z`)
  return Number.isFinite(date.valueOf()) ? date : null
}

/** Build a strict workload time range. Invalid or reversed ranges must not fall back to “last 12h”. */
export function strictWorkloadTime(
  startTime?: string,
  endTime?: string,
  creationTime?: string,
): [Date, Date | 'now'] | null {
  const start = parseUtcDate(startTime || creationTime)
  if (!start) return null
  if (!endTime) return [start, 'now']

  const end = parseUtcDate(endTime)
  if (!end || end.valueOf() < start.valueOf()) return null
  return [start, end]
}

export function arePreflightSnapshotsSettled(workload: any, opsJob: any): boolean {
  if (!workload || !opsJob || workload.workloadId !== opsJob.jobId) return false
  if (!isTerminalWorkloadPhase(workload.phase) || !isTerminalOpsJobPhase(opsJob.phase)) return false
  if (!workload.endTime) return false
  const range = strictWorkloadTime(workload.startTime, workload.endTime, workload.creationTime)
  return !!range && range[1] instanceof Date
}

