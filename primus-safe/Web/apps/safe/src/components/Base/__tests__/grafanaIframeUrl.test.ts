import { describe, expect, it } from 'vitest'
import { buildGrafanaIframeUrl } from '../grafanaIframeUrl'

describe('buildGrafanaIframeUrl', () => {
  it('emits repeated node variables and an explicit workload time range', () => {
    const url = buildGrafanaIframeUrl(
      {
        path: '/lens/grafana/d/training-node-resources/training-node-resources',
        orgId: 1,
        variables: { node: ['m09r2n10', 'm09r2n11'] },
        cluster: 'k8s',
        time: [new Date('2026-08-19T01:00:00Z'), 'now'],
        refresh: '5s',
        kiosk: true,
      },
      true,
    )
    const [path, rawQuery] = url.split('?')
    const query = new URLSearchParams(rawQuery)
    expect(path).toContain('training-node-resources')
    expect(query.getAll('var-node')).toEqual(['m09r2n10', 'm09r2n11'])
    expect(query.get('var-cluster')).toBe('k8s')
    expect(query.get('from')).toBe(String(new Date('2026-08-19T01:00:00Z').valueOf()))
    expect(query.get('to')).toBe('now')
    expect(query.get('refresh')).toBe('5s')
    expect(url.endsWith('&kiosk')).toBe(true)
  })

  it('does not invent a last-12-hour range when time is missing', () => {
    const url = buildGrafanaIframeUrl({ path: '/grafana', refresh: 'off' }, false)
    const query = new URLSearchParams(url.split('?')[1])
    expect(query.has('from')).toBe(false)
    expect(query.has('to')).toBe(false)
    expect(query.has('refresh')).toBe(false)
  })

  it('keeps the legacy single-variable API working', () => {
    const url = buildGrafanaIframeUrl(
      { path: '/grafana', varKey: 'var-workload_uid', varValue: 'uid-1' },
      false,
    )
    expect(new URLSearchParams(url.split('?')[1]).get('var-workload_uid')).toBe('uid-1')
  })

  it('builds an identical URL for identical polling inputs', () => {
    const options = {
      path: '/lens/grafana/d/training-node-resources/training-node-resources',
      variables: { node: ['m09r2n10'] },
      cluster: 'k8s',
      time: [new Date('2026-08-19T01:00:00Z'), 'now'] as [Date, 'now'],
      refresh: '30s',
    }
    expect(buildGrafanaIframeUrl(options, false)).toBe(buildGrafanaIframeUrl(options, false))
  })
})
