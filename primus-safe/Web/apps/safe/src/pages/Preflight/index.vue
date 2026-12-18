<script setup lang="ts">import { uiText as localizeUiText } from '@/i18n/locale'

import axios from 'axios'
import { h, onBeforeUnmount, ref, watch, defineOptions } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { Plus, Refresh, CopyDocument, Delete, Close } from '@element-plus/icons-vue'
import { ElMessage, ElMessageBox } from 'element-plus'
import { getOpsjobs, deleteOpsjobs, stopOpsjob, WorkloadPhaseButtonType } from '@/services'
import { copyText, formatTimeStr } from '@/utils'
import {
  hasPreflightTimeQuery,
  readPreflightTimeRange,
  rollingOneYearRange,
  withoutPreflightTimeQuery,
  type PreflightTimeRange,
} from '@/utils/preflightTimeRange'
import { useWorkspaceStore } from '@/stores/workspace'
import DateRangeFilter from '@/components/Base/DateRangeFilter.vue'
import PrimusBenchDialog from './PrimusBenchDialog.vue'

defineOptions({ name: 'WorkspacePreflight' })

type FilterMode = 'live' | 'fixed'
type DateRangeChangeSource = 'init' | 'user' | 'refresh' | 'clear'
type DateRangeFilterExpose = {
  refreshRolling: () => void
  setRange: (range: PreflightTimeRange) => void
}
type CreateSuccess = { jobId: string; workspaceId: string }

const route = useRoute()
const router = useRouter()
const wsStore = useWorkspaceStore()
const PREFLIGHT_TIME_ZONE = 'Asia/Shanghai'
const POLL_DEADLINE_MS = 10_000
const POLL_INTERVAL_MS = 1_000
const POLL_REQUEST_TIMEOUT_MS = 3_000

const initialFixedRange = readPreflightTimeRange(route.query)
const filterMode = ref<FilterMode>(initialFixedRange ? 'fixed' : 'live')
const dateFilter = ref<PreflightTimeRange>(initialFixedRange || rollingOneYearRange())
const dateRangeFilterRef = ref<DateRangeFilterExpose>()
const loading = ref(false)
const tableData = ref<any[]>([])
const addVisible = ref(false)

let requestGeneration = 0
let activeController: AbortController | null = null

if (!initialFixedRange && hasPreflightTimeQuery(route.query)) {
  void router.replace({ query: withoutPreflightTimeQuery(route.query) })
}

const beginRequest = (showLoading: boolean) => {
  activeController?.abort()
  const controller = new AbortController()
  const generation = ++requestGeneration
  activeController = controller
  loading.value = showLoading
  return { controller, generation }
}

const isCurrentRequest = (generation: number) => generation === requestGeneration

const listParams = () => ({
  type: 'preflight',
  workspaceId: wsStore.currentWorkspaceId,
  since: dateFilter.value.since,
  ...(filterMode.value === 'fixed' ? { until: dateFilter.value.until } : {}),
})

const fetchData = async () => {
  const { controller, generation } = beginRequest(true)
  try {
    const response = await getOpsjobs(listParams(), { signal: controller.signal })
    if (isCurrentRequest(generation)) tableData.value = response?.items || []
  } catch (error) {
    if (!axios.isCancel(error) && isCurrentRequest(generation)) {
      console.error('Failed to fetch preflight data:', error)
    }
  } finally {
    if (isCurrentRequest(generation)) loading.value = false
  }
}

const replaceTimeQuery = (range: PreflightTimeRange | null) => {
  const query = withoutPreflightTimeQuery(route.query)
  void router.replace({
    query: range ? { ...query, since: range.since, until: range.until } : query,
  })
}

const onDateFilterChange = (
  value: PreflightTimeRange,
  meta: { source: DateRangeChangeSource },
) => {
  dateFilter.value = value

  if (meta.source === 'clear') {
    filterMode.value = 'live'
    replaceTimeQuery(null)
  } else if (meta.source === 'user') {
    filterMode.value = 'fixed'
    replaceTimeQuery(value)
  } else if (meta.source === 'refresh' && filterMode.value === 'fixed') {
    replaceTimeQuery(value)
  }

  void fetchData()
}

const refreshList = () => {
  if (filterMode.value === 'live') {
    dateRangeFilterRef.value?.refreshRolling()
    return
  }
  void fetchData()
}

const detailRoute = (jobId: string) => ({
  path: '/preflight/ws/detail',
  query: filterMode.value === 'fixed'
    ? { id: jobId, since: dateFilter.value.since, until: dateFilter.value.until }
    : { id: jobId },
})

const abortableDelay = (duration: number, signal: AbortSignal) =>
  new Promise<void>((resolve, reject) => {
    const onAbort = () => {
      window.clearTimeout(timer)
      reject(new DOMException('Aborted', 'AbortError'))
    }
    const timer = window.setTimeout(() => {
      signal.removeEventListener('abort', onAbort)
      resolve()
    }, duration)
    signal.addEventListener('abort', onAbort, { once: true })
  })

const pollForCreatedJob = async ({ jobId, workspaceId }: CreateSuccess) => {
  if (!jobId || filterMode.value !== 'live' || wsStore.currentWorkspaceId !== workspaceId) return

  const { controller, generation } = beginRequest(false)
  const deadline = performance.now() + POLL_DEADLINE_MS

  try {
    while (isCurrentRequest(generation) && !controller.signal.aborted) {
      const remaining = deadline - performance.now()
      if (remaining <= 0) break

      const response = await getOpsjobs({
        type: 'preflight',
        workspaceId,
        jobName: jobId,
        limit: 1,
        since: dateFilter.value.since,
      }, {
        signal: controller.signal,
        timeout: Math.max(1, Math.min(POLL_REQUEST_TIMEOUT_MS, remaining)),
        suppressErrorToast: true,
      })

      if (!isCurrentRequest(generation)) return
      if ((response?.items || []).some((item: any) => item.jobId === jobId)) {
        await fetchData()
        return
      }

      await abortableDelay(Math.min(POLL_INTERVAL_MS, Math.max(0, deadline - performance.now())), controller.signal)
    }

    if (isCurrentRequest(generation)) {
      ElMessage.info(localizeUiText("PrimusBench 已创建，列表仍在同步，请稍后点击刷新"))
    }
  } catch (error) {
    const aborted = error instanceof DOMException && error.name === 'AbortError'
    if (!axios.isCancel(error) && !aborted && isCurrentRequest(generation)) {
      console.error('Failed while waiting for the created PrimusBench:', error)
      ElMessage.info(localizeUiText("PrimusBench 已创建，列表同步暂不可用，请稍后点击刷新"))
    }
  }
}

const onDelete = (jobId: string) => {
  const message = h('span', null, [
    'Are you sure you want to delete preflight: ',
    h('span', { style: 'color: var(--el-color-primary); font-weight: 600' }, jobId),
    ' ?',
  ])

  ElMessageBox.confirm(message, localizeUiText("Delete preflight"), {
    confirmButtonText: localizeUiText("Delete"), cancelButtonText: localizeUiText("Cancel"), type: 'warning',
  })
    .then(async () => {
      await deleteOpsjobs(jobId)
      ElMessage.success(localizeUiText("Delete completed"))
      await fetchData()
    })
    .catch((error) => {
      if (error === 'cancel' || error === 'close') ElMessage.info(localizeUiText("Delete canceled"))
    })
}

const onStop = (jobId: string) => {
  const message = h('span', null, [
    'Are you sure you want to stop preflight: ',
    h('span', { style: 'color: var(--el-color-primary); font-weight: 600' }, jobId),
    ' ?',
  ])

  ElMessageBox.confirm(message, localizeUiText("Stop preflight"), {
    confirmButtonText: localizeUiText("Stop"), cancelButtonText: localizeUiText("Cancel"), type: 'warning',
  })
    .then(async () => {
      await stopOpsjob(jobId)
      ElMessage.success(localizeUiText("Stop completed"))
      await fetchData()
    })
    .catch((error) => {
      if (error === 'cancel' || error === 'close') ElMessage.info(localizeUiText("Stop canceled"))
    })
}

watch(
  () => wsStore.currentWorkspaceId,
  () => {
    addVisible.value = false
    if (filterMode.value === 'live') {
      dateFilter.value = rollingOneYearRange()
      dateRangeFilterRef.value?.setRange(dateFilter.value)
    }
    void fetchData()
  },
)

watch(
  () => [route.query.since, route.query.until] as const,
  () => {
    const fixedRange = readPreflightTimeRange(route.query)
    if (fixedRange) {
      if (
        filterMode.value === 'fixed' &&
        dateFilter.value.since === fixedRange.since &&
        dateFilter.value.until === fixedRange.until
      ) return
      filterMode.value = 'fixed'
      dateFilter.value = fixedRange
      dateRangeFilterRef.value?.setRange(fixedRange)
      void fetchData()
      return
    }

    if (hasPreflightTimeQuery(route.query)) replaceTimeQuery(null)
    if (filterMode.value === 'live') return
    filterMode.value = 'live'
    dateFilter.value = rollingOneYearRange()
    dateRangeFilterRef.value?.setRange(dateFilter.value)
    void fetchData()
  },
)

onBeforeUnmount(() => {
  activeController?.abort()
  requestGeneration += 1
})
</script>

<template>
  <div>
    <el-text class="block textx-18 font-500" tag="b">{{ $t('preflight.pages_preflight_index.bench_931fa888') }}</el-text>
    <div class="flex items-center justify-between m-t-4">
      <el-button type="primary" round :icon="Plus" class="text-black" @click="addVisible = true"> {{ $t('preflight.pages_preflight_index.create_bench_7f054c56') }} </el-button>
      <div class="flex items-center gap-2">
        <DateRangeFilter ref="dateRangeFilterRef" :initial-range="dateFilter" @change="onDateFilterChange" />
        <el-tooltip :content="$t('preflight.pages_preflight_index.refresh_56e3badc')" placement="top">
          <el-button :icon="Refresh" size="default" :loading="loading" @click="refreshList" />
        </el-tooltip>
      </div>
    </div>
  </div>
  <el-card class="mt-6 safe-card" shadow="never">
    <el-table
      :height="'calc(100vh / var(--zoom) - 200px)'"
      :data="tableData"
      size="large"
      class="m-t-2"
      v-loading="loading"
      :element-loading-text="$loadingText"
    >
      <el-table-column prop="jobId" :label="$t('preflight.pages_preflight_index.name_id_132e7ba9')" min-width="200" :fixed="true">
        <template #default="{ row }">
          <div class="flex flex-col items-start">
            <el-link type="primary" v-route="detailRoute(row.jobId)">{{ row.jobName }}</el-link>
            <div class="text-[13px] text-gray-400">
              {{ row.jobId }}
              <el-icon class="cursor-pointer hover:text-blue-500 transition" size="11" @click="copyText(row.jobId)">
                <CopyDocument />
              </el-icon>
            </div>
          </div>
        </template>
      </el-table-column>
      <el-table-column prop="phase" :label="$t('preflight.pages_preflight_index.phase_f6371a49')" min-width="120" header-align="center">
        <template #default="{ row }">
          <div class="text-center">
            <el-tag :type="WorkloadPhaseButtonType[row.phase]?.type || 'info'" :effect="row.phase === 'Running' ? 'dark' : 'light'">
              {{ row.phase }}
            </el-tag>
          </div>
        </template>
      </el-table-column>
      <el-table-column prop="userName" :label="$t('preflight.pages_preflight_index.user_9f8a2389')" min-width="160" show-overflow-tooltip>
        <template #default="{ row }">{{ row.userName || '-' }}</template>
      </el-table-column>
      <el-table-column prop="creationTime" :label="$t('preflight.pages_preflight_index.creationtime_b1ba65f9')" min-width="180">
        <template #default="{ row }">{{ formatTimeStr(row.creationTime, PREFLIGHT_TIME_ZONE) }}</template>
      </el-table-column>
      <el-table-column prop="endTime" :label="$t('preflight.pages_preflight_index.endtime_e18933dd')" min-width="180">
        <template #default="{ row }">{{ formatTimeStr(row.endTime, PREFLIGHT_TIME_ZONE) }}</template>
      </el-table-column>
      <el-table-column :label="$t('preflight.pages_preflight_index.actions_c3cd636a')" width="160" fixed="right">
        <template #default="{ row }">
          <el-tooltip :content="$t('preflight.pages_preflight_index.delete_f6fdbe48')" placement="top">
            <el-button circle size="default" class="btn-danger-plain" :icon="Delete" @click="onDelete(row.jobId)" />
          </el-tooltip>
          <el-button circle size="default" class="btn-warning-plain" :icon="Close" @click="onStop(row.jobId)" />
        </template>
      </el-table-column>
    </el-table>
  </el-card>
  <PrimusBenchDialog
    v-model:visible="addVisible"
    :workspace-id="wsStore.currentWorkspaceId || ''"
    @success="pollForCreatedJob"
  />
</template>
