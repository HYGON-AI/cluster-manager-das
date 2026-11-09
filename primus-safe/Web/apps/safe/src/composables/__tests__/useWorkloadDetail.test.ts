// @vitest-environment happy-dom
import { nextTick } from 'vue'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { useWorkloadDetail } from '../useWorkloadDetail'

const mocks = vi.hoisted(() => ({
  route: { query: { id: 'workload-a' } as { id?: string } },
  routeProxy: undefined as any,
  getWorkloadDetail: vi.fn(),
  setCurrentWorkspace: vi.fn(),
  store: { currentWorkspaceId: 'workspace-old' },
}))

vi.mock('vue-router', async () => {
  const { reactive } = await import('vue')
  mocks.routeProxy = reactive(mocks.route)
  return {
    useRoute: () => mocks.routeProxy,
    useRouter: () => ({ push: vi.fn() }),
  }
})
vi.mock('@/services', () => ({
  getWorkloadDetail: mocks.getWorkloadDetail,
  deleteWorkload: vi.fn(),
  stopWorkload: vi.fn(),
  addWorkload: vi.fn(),
}))
vi.mock('@/stores/workspace', () => ({
  useWorkspaceStore: () => ({
    get currentWorkspaceId() {
      return mocks.store.currentWorkspaceId
    },
    setCurrentWorkspace: mocks.setCurrentWorkspace,
  }),
}))

function deferred<T>() {
  let resolve!: (value: T) => void
  const promise = new Promise<T>((done) => {
    resolve = done
  })
  return { promise, resolve }
}

describe('useWorkloadDetail request ordering', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    mocks.routeProxy.query.id = 'workload-a'
    mocks.store.currentWorkspaceId = 'workspace-old'
    mocks.setCurrentWorkspace.mockImplementation(async (id: string) => {
      mocks.store.currentWorkspaceId = id
    })
  })

  it('rejects a stale response and only applies the current workload side effects', async () => {
    const first = deferred<any>()
    const second = deferred<any>()
    mocks.getWorkloadDetail.mockImplementation((id: string) =>
      id === 'workload-a' ? first.promise : second.promise,
    )
    const processData = vi.fn()
    const state = useWorkloadDetail({ redirectPath: '/training', processData })

    mocks.routeProxy.query.id = 'workload-b'
    await nextTick()
    second.resolve({ workloadId: 'workload-b', workspaceId: 'workspace-b' })
    await vi.waitFor(() => expect(state.detailData.value?.workloadId).toBe('workload-b'))
    first.resolve({ workloadId: 'workload-a', workspaceId: 'workspace-a' })
    await nextTick()
    await Promise.resolve()

    expect(state.detailData.value?.workloadId).toBe('workload-b')
    expect(mocks.setCurrentWorkspace).toHaveBeenCalledTimes(1)
    expect(mocks.setCurrentWorkspace).toHaveBeenCalledWith('workspace-b')
    expect(processData).toHaveBeenCalledTimes(1)
    expect(processData).toHaveBeenCalledWith(expect.objectContaining({ workloadId: 'workload-b' }))
  })
})
