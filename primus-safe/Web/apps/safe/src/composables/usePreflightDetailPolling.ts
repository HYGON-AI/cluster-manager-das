import { onBeforeUnmount, ref, watch, type ComputedRef, type Ref } from 'vue'
import { getOpsjobsDetail } from '@/services'
import { arePreflightSnapshotsSettled } from '@/components/Workload/workloadNodeGrafana'

interface UsePreflightDetailPollingOptions {
  workloadId: ComputedRef<string>
  workloadDetail: Ref<any>
  getWorkloadDetail: () => Promise<boolean>
  opsJobDetail: Ref<any>
  intervalMs?: number
}

export function usePreflightDetailPolling(options: UsePreflightDetailPollingOptions) {
  const loading = ref(false)
  const intervalMs = options.intervalMs ?? 30_000
  let timer: ReturnType<typeof setTimeout> | undefined
  let generation = 0
  let activeRefresh: Promise<void> | null = null

  const clearTimer = () => {
    if (timer) clearTimeout(timer)
    timer = undefined
  }

  const schedule = () => {
    clearTimer()
    if (!options.workloadId.value) return
    timer = setTimeout(() => void refresh(), intervalMs)
  }

  const runRefresh = async () => {
    const requestedWorkloadId = options.workloadId.value
    if (!requestedWorkloadId) return
    const requestedGeneration = generation
    loading.value = true

    const [opsResult, workloadResult] = await Promise.allSettled([
      getOpsjobsDetail(requestedWorkloadId),
      options.getWorkloadDetail(),
    ])

    if (
      requestedGeneration !== generation ||
      options.workloadId.value !== requestedWorkloadId
    ) {
      return
    }

    const opsSucceeded =
      opsResult.status === 'fulfilled' && opsResult.value?.jobId === requestedWorkloadId
    const workloadSucceeded =
      workloadResult.status === 'fulfilled' &&
      workloadResult.value === true &&
      options.workloadDetail.value?.workloadId === requestedWorkloadId

    if (opsSucceeded) options.opsJobDetail.value = opsResult.value

    if (
      !opsSucceeded ||
      !workloadSucceeded ||
      !arePreflightSnapshotsSettled(options.workloadDetail.value, options.opsJobDetail.value)
    ) {
      schedule()
    }
  }

  const refresh = () => {
    clearTimer()
    if (!activeRefresh) {
      activeRefresh = runRefresh().finally(() => {
        activeRefresh = null
        loading.value = false
      })
    }
    return activeRefresh
  }

  watch(
    options.workloadId,
    () => {
      generation += 1
      const requestedGeneration = generation
      clearTimer()
      options.opsJobDetail.value = null
      const startCurrentWorkload = async () => {
        if (activeRefresh) await activeRefresh
        if (generation === requestedGeneration && options.workloadId.value) await refresh()
      }
      void startCurrentWorkload()
    },
    { immediate: true },
  )

  onBeforeUnmount(() => {
    generation += 1
    clearTimer()
  })

  return { loading, refresh }
}
