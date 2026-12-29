// @vitest-environment happy-dom
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, shallowMount } from '@vue/test-utils'
import { reactive } from 'vue'
import Homepage from './index.vue'

const state = vi.hoisted(() => ({ workspace: null as any, cluster: null as any, user: null as any }))
const api = vi.hoisted(() => ({ workloads: vi.fn(), stats: vi.fn(), detail: vi.fn() }))
vi.mock('@/stores/workspace', () => ({ useWorkspaceStore: () => state.workspace }))
vi.mock('@/stores/cluster', () => ({ useClusterStore: () => state.cluster }))
vi.mock('@/stores/user', () => ({ useUserStore: () => state.user }))
vi.mock('@/services/workload/index', () => ({ getWorkloadsList: api.workloads, getGPUAggregation: api.stats }))
vi.mock('@/services/workspace/index', () => ({ getWorkspaceDetail: api.detail }))
vi.mock('vue-router', () => ({ useRouter: () => ({ push: vi.fn() }) }))
vi.mock('echarts', () => ({ init: () => ({ setOption: vi.fn(), resize: vi.fn(), dispose: vi.fn() }) }))

function mountPage() {
  return shallowMount(Homepage, {
    global: { mocks: { $t: (key: string) => key }, directives: { loading: () => {} },
      renderStubDefaultSlot: true,
      stubs: { 'el-button': { template: '<button><slot /></button>' }, 'el-card': true,
        'el-icon': true, 'el-segmented': true, 'el-date-picker': true,
        'el-link': true, 'el-tag': true, 'el-empty': true },
    },
  })
}

beforeEach(() => {
  vi.clearAllMocks()
  vi.stubGlobal('ResizeObserver', class { observe() {} disconnect() {} })
  state.workspace = reactive({
    isFetched: true, currentWorkspaceId: 'one', currentScopes: [],
    items: [{ workspaceId: 'one', clusterId: 'k8s' }, { workspaceId: 'two', clusterId: 'k8s' }],
    isCurrentWorkspaceAdmin: () => false,
  })
  state.cluster = reactive({ isFetched: true, currentClusterId: 'k8s' })
  state.user = reactive({ userId: 'test-user', profile: { name: 'test' }, hasManagerAccess: false })
  api.detail.mockResolvedValue({})
  api.workloads.mockResolvedValue({ items: [], totalCount: 0 })
  api.stats.mockResolvedValue({ meta: { code: 0 }, data: { data: [] } })
})

describe('homepage scoped requests', () => {
  it('waits for workspace readiness and sends the current user, workspace and cluster', async () => {
    state.workspace.isFetched = false
    const wrapper = mountPage()
    await flushPromises()
    expect(api.workloads).not.toHaveBeenCalled()
    state.workspace.isFetched = true
    await flushPromises()
    expect(api.workloads).toHaveBeenCalledWith(expect.objectContaining({
      userId: 'test-user', workspaceId: 'one', clusterId: 'k8s', phase: ['Running', 'Pending'],
    }), { skipErrorHandler: true })
    wrapper.unmount()
  })

  it('discards a previous workspace response that arrives after the new one', async () => {
    let finishOld: (value: unknown) => void = () => {}
    api.workloads.mockImplementationOnce(() => new Promise((resolve) => { finishOld = resolve }))
    const wrapper = mountPage()
    await flushPromises()
    state.workspace.currentWorkspaceId = 'two'
    api.workloads.mockResolvedValue({ items: [{ workloadId: 'new-task', displayName: 'new-task' }], totalCount: 1 })
    await flushPromises()
    finishOld({ items: [{ workloadId: 'old-task', displayName: 'old-task' }], totalCount: 1 })
    await flushPromises()
    expect(wrapper.text()).toContain('new-task')
    expect(wrapper.text()).not.toContain('old-task')
    expect(api.workloads).toHaveBeenLastCalledWith(expect.objectContaining({ workspaceId: 'two' }), expect.anything())
    wrapper.unmount()
  })

  it('shows a workload error and retries the scoped request', async () => {
    api.workloads.mockRejectedValueOnce(new Error('403'))
    const wrapper = mountPage()
    await flushPromises()
    expect(wrapper.text()).toContain('任务列表加载失败')
    const retry = wrapper.findAll('button').find((button) => button.text() === '重试')!
    await retry.trigger('click')
    await flushPromises()
    expect(api.workloads).toHaveBeenCalledTimes(2)
    expect(wrapper.text()).not.toContain('任务列表加载失败')
    wrapper.unmount()
  })

  it('shows statistics failure when the endpoint returns HTML', async () => {
    api.stats.mockResolvedValue('<!doctype html><html>SPA</html>')
    const wrapper = mountPage()
    await flushPromises()
    expect(wrapper.text()).toContain('统计服务异常')
    expect(wrapper.text()).toContain('—')
    wrapper.unmount()
  })

  it('makes no workload or statistics request without an authorized workspace', async () => {
    state.workspace.items = []
    const wrapper = mountPage()
    await flushPromises()
    expect(api.workloads).not.toHaveBeenCalled()
    expect(api.stats).not.toHaveBeenCalled()
    wrapper.unmount()
  })

  it('discards a stale statistics failure after the workspace changes', async () => {
    let failOld: (error: Error) => void = () => {}
    api.stats.mockImplementationOnce(() => new Promise((_, reject) => { failOld = reject }))
    const wrapper = mountPage()
    await flushPromises()
    state.workspace.currentWorkspaceId = 'two'
    await flushPromises()
    failOld(new Error('old backend failure'))
    await flushPromises()
    expect(wrapper.text()).not.toContain('统计服务异常')
    expect(api.stats).toHaveBeenLastCalledWith(expect.objectContaining({ namespace: 'two' }), expect.anything())
    wrapper.unmount()
  })
})
