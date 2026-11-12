import { describe, expect, it } from 'vitest'
import routerSource from '@/router/index.ts?raw'
import menuSource from '@/components/layout/BaseMenu.vue?raw'
import workspaceDetailSource from '../PreflightDetail.vue?raw'

describe('Workspace Preflight routing', () => {
  it('exposes only the workspace Bench menu and redirects legacy bookmarks', () => {
    expect(menuSource).toContain('index="/preflight/ws"')
    expect(menuSource).not.toMatch(/index\s*[:=]\s*['"]\/preflight['"]/)
    expect(routerSource).toContain("{ path: '/preflight', redirect: '/preflight/ws' }")
    expect(routerSource).toContain("{ path: '/preflight/detail', redirect: '/preflight/ws/detail' }")
    expect(routerSource).toContain("name: 'WorkspacePreflightDetail'")
    expect(routerSource).not.toContain('pages/Diagnoser/')
  })

  it('uses the shared node dashboard panel for task details', () => {
    expect(workspaceDetailSource).toContain('WorkloadNodeGrafanaPanel')
    expect(workspaceDetailSource).toContain(':workload="workloadDetail"')
    expect(workspaceDetailSource).not.toContain('training-workload/training-workload')
    expect(workspaceDetailSource).not.toContain('var-workload_uid')
  })
})
