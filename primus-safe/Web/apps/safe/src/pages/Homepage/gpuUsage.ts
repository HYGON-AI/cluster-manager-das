export interface GPUAggregationItem {
  id?: number
  cluster_name?: string
  namespace?: string
  stat_hour: string
  avg_utilization?: number | null
  allocation_rate?: number | null
  allocated_gpu_count?: number | null
  active_workload_count?: number | null
  total_gpu_capacity?: number | null
  created_at?: string
  updated_at?: string
}

export interface GpuStats {
  avgUtilization: string
  avgAllocation: string
  totalWorkloads: number | '—'
  lowUtilization: number | '—'
}

export interface GpuUsageSeries {
  times: string[]
  utilization: Array<number | null>
  allocation: Array<number | null>
}

const normalizePercent = (value: number | null | undefined) => {
  if (value == null || !Number.isFinite(value)) return null
  return value > 1 ? value : value * 100
}

const normalizePercentSamples = (values: Array<number | null | undefined>) =>
  values
    .filter((value): value is number => value != null && Number.isFinite(value))
    .map((value) => normalizePercent(value) as number)

const average = (values: number[]) =>
  values.length ? values.reduce((sum, value) => sum + value, 0) / values.length : 0

export const unwrapGpuAggregationRows = (response: unknown): GPUAggregationItem[] => {
  const payload = response as any
  for (const envelope of [payload, payload?.data]) {
    if (envelope?.errorCode ||
        (envelope?.meta?.code != null && envelope.meta.code !== 0) ||
        (envelope?.code != null && envelope.code !== 0)) {
      throw new Error('统计接口返回业务错误')
    }
  }
  const rows = payload?.data?.data ?? payload?.data ?? payload
  if (!Array.isArray(rows) || rows.some((row) =>
    !row || typeof row !== 'object' || !Number.isFinite(Date.parse(row.stat_hour)) ||
    ['avg_utilization', 'allocation_rate', 'active_workload_count'].some((key) =>
      row[key] != null && (typeof row[key] !== 'number' || !Number.isFinite(row[key]))),
  )) {
    throw new Error('统计接口响应格式异常')
  }
  return rows
}

export const GPU_AGGREGATION_PAGE_SIZE = 20

export const loadGpuAggregationRows = async (
  fetchPage: (page: number) => Promise<unknown>,
  isCurrent: () => boolean = () => true,
): Promise<GPUAggregationItem[]> => {
  const rows: GPUAggregationItem[] = []
  const seenHours = new Set<string>()
  for (let page = 1; isCurrent(); page++) {
    const batch = unwrapGpuAggregationRows(await fetchPage(page))
    if (!isCurrent()) return []
    for (const row of batch) {
      const key = `${row.cluster_name ?? ''}/${row.namespace ?? ''}/${Date.parse(row.stat_hour)}`
      if (seenHours.has(key)) throw new Error('统计接口返回重复分页数据')
      seenHours.add(key)
      rows.push(row)
    }
    if (batch.length < GPU_AGGREGATION_PAGE_SIZE) return rows
  }
  return []
}

export const buildGpuStats = (rows: GPUAggregationItem[]): GpuStats => {
  if (!rows.length) {
    return {
      avgUtilization: '—',
      avgAllocation: '—',
      totalWorkloads: '—',
      lowUtilization: '—',
    }
  }

  const utilizationSamples = normalizePercentSamples(rows.map((item) => item.avg_utilization))
  const allocationSamples = normalizePercentSamples(rows.map((item) => item.allocation_rate))
  const avgUtilization = average(utilizationSamples)
  const avgAllocation = average(allocationSamples)

  return {
    avgUtilization: utilizationSamples.length ? avgUtilization.toFixed(1) : '—',
    avgAllocation: allocationSamples.length ? avgAllocation.toFixed(1) : '—',
    totalWorkloads: rows[0]?.active_workload_count ?? '—',
    lowUtilization: utilizationSamples.length ? utilizationSamples.filter((value) => value < 30).length : '—',
  }
}

export const buildGpuUsageSeries = (rows: GPUAggregationItem[]): GpuUsageSeries => {
  const sortedRows = [...rows].sort((a, b) => Date.parse(a.stat_hour) - Date.parse(b.stat_hour))

  return {
    times: sortedRows.map((item) =>
      new Date(item.stat_hour).toLocaleString('zh-CN', {
        timeZone: 'Asia/Shanghai', hour12: false,
        month: 'short',
        day: 'numeric',
        hour: '2-digit',
        minute: '2-digit',
      }),
    ),
    utilization: sortedRows.map((item) => normalizePercent(item.avg_utilization)),
    allocation: sortedRows.map((item) => normalizePercent(item.allocation_rate)),
  }
}

export const getDateRange = (days: number): [Date, Date] => {
  const end = new Date()
  const start = new Date()
  start.setDate(start.getDate() - days)
  return [start, end]
}

export const formatDateWithTimezone = (date: Date): string => {
  const year = date.getFullYear()
  const month = String(date.getMonth() + 1).padStart(2, '0')
  const day = String(date.getDate()).padStart(2, '0')
  const hours = String(date.getHours()).padStart(2, '0')
  const minutes = String(date.getMinutes()).padStart(2, '0')
  const seconds = String(date.getSeconds()).padStart(2, '0')
  const timezoneOffset = -date.getTimezoneOffset()
  const offsetHours = String(Math.floor(Math.abs(timezoneOffset) / 60)).padStart(2, '0')
  const offsetMinutes = String(Math.abs(timezoneOffset) % 60).padStart(2, '0')
  const offsetSign = timezoneOffset >= 0 ? '+' : '-'

  return `${year}-${month}-${day}T${hours}:${minutes}:${seconds}${offsetSign}${offsetHours}:${offsetMinutes}`
}
