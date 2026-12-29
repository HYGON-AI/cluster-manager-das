// @vitest-environment happy-dom

import { defineComponent, nextTick, ref } from 'vue'
import { flushPromises, mount } from '@vue/test-utils'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { getOpsjobsDetail } from '@/services'
import { usePreflightDetailPolling } from '../usePreflightDetailPolling'

vi.mock('@/services', () => ({
  getOpsjobsDetail: vi.fn(),
}))

const terminalWorkload = {
  workloadId: 'job-1',
  phase: 'Succeeded',
  startTime: '2026-08-19T12:00:00Z',
  endTime: '2026-08-19T12:10:00Z',
}

describe('usePreflightDetailPolling', () => {
  afterEach(() => {
    vi.useRealTimers()
    vi.clearAllMocks()
  })

  it('keeps polling after Workload ends until the matching OpsJob result is terminal', async () => {
    vi.useFakeTimers()
    const mockedOpsDetail = vi.mocked(getOpsjobsDetail)
    mockedOpsDetail
      .mockResolvedValueOnce({ jobId: 'job-1', phase: 'Running' })
      .mockResolvedValueOnce({ jobId: 'job-1', phase: 'Succeeded', outputs: [{ name: 'result' }] })

    const workloadId = ref('job-1')
    const workloadDetail = ref<any>(null)
    const opsJobDetail = ref<any>(null)
    const getWorkloadDetail = vi.fn(async () => {
      workloadDetail.value = terminalWorkload
      return true
    })

    const wrapper = mount(
      defineComponent({
        setup() {
          usePreflightDetailPolling({
            workloadId,
            workloadDetail,
            getWorkloadDetail,
            opsJobDetail,
            intervalMs: 1_000,
          })
          return () => null
        },
      }),
    )

    await flushPromises()
    expect(mockedOpsDetail).toHaveBeenCalledTimes(1)
    await vi.advanceTimersByTimeAsync(1_000)
    await flushPromises()
    expect(mockedOpsDetail).toHaveBeenCalledTimes(2)
    expect(opsJobDetail.value.phase).toBe('Succeeded')

    await vi.advanceTimersByTimeAsync(5_000)
    expect(mockedOpsDetail).toHaveBeenCalledTimes(2)
    wrapper.unmount()
  })

  it('does not let a previous route response settle the next workload', async () => {
    vi.useFakeTimers()
    const mockedOpsDetail = vi.mocked(getOpsjobsDetail)
    let resolveOld: ((value: any) => void) | undefined
    mockedOpsDetail
      .mockImplementationOnce(
        () => new Promise((resolve) => { resolveOld = resolve }),
      )
      .mockResolvedValue({ jobId: 'job-2', phase: 'Running' })

    const workloadId = ref('job-1')
    const workloadDetail = ref<any>(null)
    const opsJobDetail = ref<any>(null)
    const getWorkloadDetail = vi.fn(async () => false)

    const wrapper = mount(
      defineComponent({
        setup() {
          usePreflightDetailPolling({
            workloadId,
            workloadDetail,
            getWorkloadDetail,
            opsJobDetail,
            intervalMs: 1_000,
          })
          return () => null
        },
      }),
    )

    await flushPromises()
    expect(mockedOpsDetail).toHaveBeenCalledTimes(1)
    workloadId.value = 'job-2'
    await nextTick()
    resolveOld?.({ jobId: 'job-1', phase: 'Succeeded' })
    await flushPromises()
    expect(mockedOpsDetail).toHaveBeenCalledTimes(2)
    expect(opsJobDetail.value?.jobId).toBe('job-2')
    wrapper.unmount()
  })
})
