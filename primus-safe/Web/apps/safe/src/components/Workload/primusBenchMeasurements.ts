type MeasuredCheck = { name: string; suite?: string; metrics?: Record<string, unknown> }

// Compact reports may retain measurements only in stages. Those values describe
// rank zero; do not attribute them to every other node or overwrite node evidence.
export function mergeStageMeasurements<N extends { nodeRank: number; results: MeasuredCheck[] }>(
  nodes: N[], stages: { results?: MeasuredCheck[] }[], suite: string,
): N[] {
  if (!['network', 'compute', 'storage'].includes(suite)) return nodes
  const measured = new Map<string, MeasuredCheck>()
  for (const stage of stages) for (const check of stage.results || []) {
    if (check.suite !== suite) continue
    const existing = measured.get(check.name)
    if (!existing || Object.keys(check.metrics || {}).length > Object.keys(existing.metrics || {}).length) measured.set(check.name, check)
  }
  return nodes.map((node) => node.nodeRank !== 0 ? node : {
    ...node,
    results: node.results.map((check) => Object.keys(check.metrics || {}).length || !measured.has(check.name)
      ? check : { ...check, metrics: measured.get(check.name)!.metrics }),
  })
}

const metricNames: Record<string, string> = {
  aggregate_tflops: '整机算力', aggregate_memory_gbps: '整机显存带宽',
  writeMiBps: '顺序写入吞吐', bytes: '写入数据量',
}
export const measurementLabel = (key: string) => metricNames[key] || key

export function measurementValue(key: string, value: unknown): string {
  if (typeof value !== 'number') return typeof value === 'string' ? value : JSON.stringify(value)
  if (!Number.isFinite(value)) return '无效数值'
  const format = (n: number) => n.toLocaleString('zh-CN', { maximumFractionDigits: 2 })
  if (key === 'bytes') return `${format(value / 1024 ** 3)} GiB`
  const units: Record<string, string> = { aggregate_tflops: ' TFLOPS', aggregate_memory_gbps: ' GB/s', writeMiBps: ' MiB/s' }
  return format(value) + (units[key] || '')
}

export function measurementSummary(check: { status?: string; summary?: string }): string {
  if (check.status === 'UNRATED' && /^(compute|storage) measurement completed; historical baseline is evaluated by the service$/.test(check.summary || '')) {
    return '测量已完成，实测值如下；尚未进行历史基线评级。'
  }
  return check.summary || ''
}
