import dayjs from 'dayjs'

export interface GrafanaIframeUrlOptions {
  path: string
  orgId?: number | string
  datasource?: string
  varKey?: string
  varValue?: string
  variables?: Record<string, string | string[]>
  time?: [Date, Date | 'now'] | null
  refresh?: string
  theme?: 'light' | 'dark'
  kiosk?: boolean
  cluster?: string
}

export function buildGrafanaIframeUrl(
  options: GrafanaIframeUrlOptions,
  darkMode: boolean,
): string {
  const params = new URLSearchParams()
  if (options.orgId != null) params.set('orgId', String(options.orgId))
  params.set('timezone', 'Asia/Shanghai')
  if (options.datasource) params.set('var-Datasource', options.datasource)
  if (options.varKey && options.varValue) params.append(options.varKey, options.varValue)
  for (const [key, rawValues] of Object.entries(options.variables || {})) {
    const values = Array.isArray(rawValues) ? rawValues : [rawValues]
    for (const value of values) {
      if (value) params.append(key.startsWith('var-') ? key : `var-${key}`, value)
    }
  }
  if (options.refresh && options.refresh !== 'off') params.set('refresh', options.refresh)
  params.set('theme', darkMode ? 'dark' : 'light')
  if (options.cluster) params.set('var-cluster', options.cluster)

  if (options.time?.[0] && options.time[1]) {
    params.set('from', String(dayjs(options.time[0]).valueOf()))
    params.set('to', options.time[1] === 'now' ? 'now' : String(dayjs(options.time[1]).valueOf()))
  }

  let url = `${options.path}?${params.toString()}`
  if (options.kiosk) url += '&kiosk'
  return url
}
