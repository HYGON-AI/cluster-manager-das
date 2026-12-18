export interface PreflightTimeRange {
  since: string
  until: string
}

type QueryValue = string | null | Array<string | null> | undefined
type QueryLike = Record<string, QueryValue>

const CANONICAL_UTC_TIMESTAMP = /^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}\.\d{3}Z$/

export const isCanonicalUtcTimestamp = (value: unknown): value is string => {
  if (typeof value !== 'string' || !CANONICAL_UTC_TIMESTAMP.test(value)) return false
  const timestamp = Date.parse(value)
  return Number.isFinite(timestamp) && new Date(timestamp).toISOString() === value
}

export const readPreflightTimeRange = (query: QueryLike): PreflightTimeRange | null => {
  const { since, until } = query
  if (!isCanonicalUtcTimestamp(since) || !isCanonicalUtcTimestamp(until)) return null
  return Date.parse(since) <= Date.parse(until) ? { since, until } : null
}

export const hasPreflightTimeQuery = (query: QueryLike) =>
  Object.prototype.hasOwnProperty.call(query, 'since') || Object.prototype.hasOwnProperty.call(query, 'until')

export const withoutPreflightTimeQuery = <T extends QueryLike>(query: T): Omit<T, 'since' | 'until'> => {
  const { since: _since, until: _until, ...rest } = query
  return rest
}

export const rollingOneYearRange = (now = new Date()): PreflightTimeRange => {
  const until = new Date(now.getTime())
  const since = new Date(now.getTime())
  since.setFullYear(since.getFullYear() - 1)
  return { since: since.toISOString(), until: until.toISOString() }
}
