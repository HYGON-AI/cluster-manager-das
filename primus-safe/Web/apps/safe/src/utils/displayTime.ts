// Human-facing time only. Keep API timestamps, ordering and query ranges unchanged.
export const DISPLAY_TIME_ZONE = 'Asia/Shanghai'
export type DisplayTime = string | number | Date | { valueOf(): number } | null | undefined

const formatter = new Intl.DateTimeFormat('en-GB', {
  timeZone: DISPLAY_TIME_ZONE, year: 'numeric', month: '2-digit', day: '2-digit',
  hour: '2-digit', minute: '2-digit', second: '2-digit', hourCycle: 'h23',
})

export function parseDisplayTime(value: DisplayTime): Date | undefined {
  if (value == null || value === '') return undefined
  let input: string | number = typeof value === 'string' ? value.trim() : Number(value.valueOf())
  if (typeof input === 'string') {
    if (input.startsWith('0001-01-01')) return undefined
    // Go Time.String(), including fractional seconds and a numeric zone.
    input = input.replace(/^(\d{4}-\d{2}-\d{2}) (\d{2}:\d{2}:\d{2}(?:\.\d+)?) ([+-]\d{2})(\d{2})(?: [A-Za-z+\d:-]+)?(?: m=.*)?$/, '$1T$2$3:$4')
    // Legacy API values without a zone represent UTC, just like formatTimeStr.
    if (/^\d{4}-\d{2}-\d{2}(?:[T ]\d{2}:\d{2}(?::\d{2}(?:\.\d+)?)?)?$/.test(input)) {
      input = input.replace(' ', 'T') + (input.length === 10 ? 'T00:00:00Z' : 'Z')
    }
  }
  const date = new Date(input)
  return Number.isNaN(date.getTime()) ? undefined : date
}

export function formatDisplayTime(value: DisplayTime, pattern = 'YYYY-MM-DD HH:mm:ss'): string {
  const date = parseDisplayTime(value)
  if (!date) return '-'
  const parts = Object.fromEntries(formatter.formatToParts(date).map(p => [p.type, p.value]))
  const values: Record<string, string> = {
    YYYY: parts.year, MM: parts.month, DD: parts.day, HH: parts.hour,
    mm: parts.minute, ss: parts.second, M: String(Number(parts.month)),
    D: String(Number(parts.day)), H: String(Number(parts.hour)),
  }
  return pattern.replace(/YYYY|MM|DD|HH|mm|ss|M|D|H/g, token => values[token])
}

export function formatDisplayISO(value: DisplayTime): string {
  const date = parseDisplayTime(value)
  if (!date) return typeof value === 'string' ? value : ''
  // Retain source precision when producing a human-readable diagnostic export.
  const fraction = typeof value === 'string' ? value.match(/\d{2}:\d{2}:\d{2}(\.\d+)/)?.[1] : undefined
  const millis = date.getUTCMilliseconds()
  return formatDisplayTime(date, 'YYYY-MM-DD') + 'T' + formatDisplayTime(date, 'HH:mm:ss') +
    (fraction ?? (millis ? '.' + String(millis).padStart(3, '0') : '')) + '+08:00'
}

// Use only for a displayed diagnosis/report, never for raw logs, IDs, API data or comparisons.
export function formatDiagnosticText(value: string | null | undefined): string {
  if (!value) return ''
  return value.replace(/\b\d{4}-\d{2}-\d{2}[T ]\d{2}:\d{2}:\d{2}(?:\.\d+)?(?:Z|[+-]\d{2}:\d{2}| [+-]\d{4}(?: [A-Za-z+\d:-]+)?)/g,
    (match, offset: number, text: string) => {
      // A timestamp inside a URL or filename is a locator, not display text.
      const token = text.slice(0, offset).split(/\s/).pop() || ''
      if (/[\w/=%?&-]$/.test(token)) return match
      return formatDisplayISO(match)
    })
}
