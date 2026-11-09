<template>
  <div>
    <el-text class="block textx-18 font-500" tag="b">{{ $t('diagnoser.pages_diagnoser_index.bench_931fa888') }}</el-text>
    <div class="flex items-center justify-between m-t-4">
      <el-button
        type="primary"
        round
        :icon="Plus"
        class="text-black"
        @click="
          () => {
            addVisible = true
            curJobId = ''
            curAction = 'Create'
          }
        "
      > {{ $t('diagnoser.pages_diagnoser_index.create_bench_7f054c56') }} </el-button>
      <DateRangeFilter ref="dateRangeFilterRef" :initial-range="dateFilter" @change="onDateFilterChange" />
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
      <el-table-column prop="jobId" :label="$t('diagnoser.pages_diagnoser_index.name_id_132e7ba9')" min-width="200" :fixed="true">
        <template #default="{ row }">
          <div class="flex flex-col items-start">
            <el-link type="primary" v-route="{ path: '/preflight/detail', query: { id: row.jobId } }">{{ row.jobName }}</el-link>
            <div class="text-[13px] text-gray-400">
              {{ row.jobId }}
              <el-icon
                class="cursor-pointer hover:text-blue-500 transition"
                size="11"
                @click="copyText(row.jobId)"
              >
                <CopyDocument />
              </el-icon>
            </div>
          </div>
        </template>
      </el-table-column>

      <el-table-column prop="phase" :label="$t('diagnoser.pages_diagnoser_index.phase_f6371a49')" min-width="120" header-align="center">
        <template #default="{ row }">
          <div class="text-center">
            <el-tag :type="WorkloadPhaseButtonType[row.phase]?.type || 'info'" :effect="row.phase === 'Running' ? 'dark' : 'light'">{{
              row.phase
            }}</el-tag>
          </div>
        </template>
      </el-table-column>
      <el-table-column prop="userName" :label="$t('diagnoser.pages_diagnoser_index.user_9f8a2389')" min-width="160" show-overflow-tooltip>
        <template #default="{ row }">
          {{ row.userName || '-' }}
        </template>
      </el-table-column>

      <el-table-column prop="creationTime" :label="$t('diagnoser.pages_diagnoser_index.creationtime_b1ba65f9')" min-width="180">
        <template #default="{ row }">
          {{ formatTimeStr(row.creationTime) }}
        </template>
      </el-table-column>
      <el-table-column prop="endTime" :label="$t('diagnoser.pages_diagnoser_index.endtime_e18933dd')" min-width="180">
        <template #default="{ row }">
          {{ formatTimeStr(row.endTime) }}
        </template>
      </el-table-column>

      <el-table-column :label="$t('diagnoser.pages_diagnoser_index.actions_c3cd636a')" width="160" fixed="right">
        <template #default="{ row }">
          <el-tooltip :content="$t('diagnoser.pages_diagnoser_index.clone_d8cdb573')" placement="top">
            <el-button
              circle
              size="default"
              class="btn-success-plain"
              :icon="DocumentCopy"
              @click="
                () => {
                  curAction = 'Clone'
                  curJobId = row.jobId
                  addVisible = true
                }
              "
            />
          </el-tooltip>
          <el-tooltip :content="$t('diagnoser.pages_diagnoser_index.delete_f6fdbe48')" placement="top">
            <el-button
              circle
              size="default"
              class="btn-danger-plain"
              :icon="Delete"
              @click="onDelete(row.jobId)"
            />
          </el-tooltip>
          <el-button
            circle
            size="default"
            class="btn-warning-plain"
            :icon="Close"
            @click="onStop(row.jobId)"
          />
        </template>
      </el-table-column>
    </el-table>
  </el-card>

  <AddDialog
    v-model:visible="addVisible"
    :jobid="curJobId"
    :action="curAction"
    :config="preflightConfig.config.value"
    @success="onSuccess"
  />
</template>
<script lang="ts" setup>import { uiText as localizeUiText } from '@/i18n/locale'

import { ref, h } from 'vue'
import { getOpsjobs, deleteOpsjobs, stopOpsjob } from '@/services'
import { WorkloadPhaseButtonType } from '@/services/workload/type'
import { CopyDocument, DocumentCopy, Close, Plus } from '@element-plus/icons-vue'
import { copyText, formatTimeStr } from '@/utils/index'
import dayjs from 'dayjs'
import utc from 'dayjs/plugin/utc'
import { useRouter } from 'vue-router'
import AddDialog from './Components/AddDialog.vue'
import { Delete } from '@element-plus/icons-vue'
import { ElMessage, ElMessageBox } from 'element-plus'
import { usePreflightConfig } from '@/composables/usePreflightConfig'
import DateRangeFilter from '@/components/Base/DateRangeFilter.vue'

dayjs.extend(utc)

const router = useRouter()

// Use system mode configuration
const preflightConfig = usePreflightConfig('system')

const dateRangeFilterRef = ref()
const addVisible = ref(false)
const curJobId = ref()
const curAction = ref<'Create' | 'Edit' | 'Clone'>('Create')

// Time filter parameters
const dateFilter = ref<{ since: string; until: string }>({ since: '', until: '' })
// const initialSearchParams = {
//   userName: '',
//   description: '',
//   phase: [],
//   dateRange: '',
// }
// const searchParams = reactive({ ...initialSearchParams })

const loading = ref(false)
const tableData = ref([])

const jumpToDetail = (id: string) => {
  router.push({ path: '/preflight/detail', query: { id } })
}

const onSuccess = () => {
  dateRangeFilterRef.value?.refresh()
}

// Keep the date range in the URL query so returning from a detail page restores
// the same filter. We prime dateFilter from the URL before the picker mounts and
// pass it as :initial-range, so the picker also displays the restored range.
const readQuery = () => {
  const q = router.currentRoute.value.query
  dateFilter.value = {
    since: (q.since as string) || '',
    until: (q.until as string) || '',
  }
}
readQuery()

const writeQuery = () => {
  const query: Record<string, string> = {}
  if (dateFilter.value.since) query.since = dateFilter.value.since
  if (dateFilter.value.until) query.until = dateFilter.value.until
  router.replace({ query })
}

const onDateFilterChange = (val: { since: string; until: string }) => {
  dateFilter.value = val
  writeQuery()
  fetchData()
}

const fetchData = async () => {
  try {
    loading.value = true
    const res = await getOpsjobs({
      type: 'preflight',
      since: dateFilter.value.since,
      until: dateFilter.value.until,
    })
    tableData.value = res?.items || []
  } catch (err) {
    if (err instanceof Error) throw err
  } finally {
    loading.value = false
  }
}

const onDelete = (id: string) => {
  const msg = h('span', null, [
    'Are you sure you want to delete preflight: ',
    h('span', { style: 'color: var(--el-color-primary); font-weight: 600' }, id),
    ' ?',
  ])

  ElMessageBox.confirm(msg, localizeUiText("Delete preflight"), {
    confirmButtonText: localizeUiText("Delete"),
    cancelButtonText: localizeUiText("Cancel"),
    type: 'warning',
  })
    .then(async () => {
      await deleteOpsjobs(id)
      ElMessage({
        type: 'success',
        message: localizeUiText("Delete completed"),
      })
      fetchData()
    })
    .catch((err) => {
      if (err === 'cancel' || err === 'close') {
        ElMessage.info(localizeUiText("Delete canceled"))
      }
    })
}

const onStop = (id: string) => {
  const msg = h('span', null, [
    'Are you sure you want to stop preflight: ',
    h('span', { style: 'color: var(--el-color-primary); font-weight: 600' }, id),
    ' ?',
  ])

  ElMessageBox.confirm(msg, localizeUiText("Stop preflight"), {
    confirmButtonText: localizeUiText("Stop"),
    cancelButtonText: localizeUiText("Cancel"),
    type: 'warning',
  })
    .then(async () => {
      await stopOpsjob(id)
      ElMessage({
        type: 'success',
        message: localizeUiText("Stop completed"),
      })
      fetchData()
    })
    .catch((err) => {
      if (err === 'cancel' || err === 'close') {
        ElMessage.info(localizeUiText("Stop canceled"))
      }
    })
}

// fetchData is auto-called by DateRangeFilter's change event triggered on mount

defineOptions({
  name: 'diagnoserPage',
})
</script>
<style scoped></style>
