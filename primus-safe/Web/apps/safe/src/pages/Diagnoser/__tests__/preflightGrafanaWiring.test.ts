import { describe, expect, it } from 'vitest'
import adminDetailSource from '../PreflightDetail.vue?raw'
import workspaceDetailSource from '../../Preflight/PreflightDetail.vue?raw'

describe('Preflight Grafana route wiring', () => {
  it.each([
    ['/preflight/detail', adminDetailSource],
    ['/preflight/ws/detail', workspaceDetailSource],
  ])('%s uses the shared node dashboard panel', (_route, source) => {
    expect(source).toContain('WorkloadNodeGrafanaPanel')
    expect(source).toContain(':workload="workloadDetail"')
    expect(source).not.toContain('training-workload/training-workload')
    expect(source).not.toContain('var-workload_uid')
  })
})

