<template>
  <div v-loading="runLoading" :element-loading-text="$loadingText">
    <!-- Header -->
    <div v-if="run" class="flex items-center justify-between flex-wrap gap-3">
      <div class="flex items-center gap-3">
        <el-button :icon="ArrowLeft" text @click="router.push('/posttrain')" />
        <el-text class="textx-18 font-600" tag="b">{{ run.displayName }}</el-text>
        <el-tag :type="run.trainType === 'sft' ? 'success' : 'warning'" effect="plain" size="small">
          {{ run.trainType.toUpperCase() }}
        </el-tag>
        <el-tag :type="statusTagType(run.status)" :effect="isDark ? 'plain' : 'light'" size="small">
          {{ run.status }}
        </el-tag>
      </div>
      <div class="flex items-center gap-2">
        <el-button type="primary" plain size="default" @click="goWorkload">
          <el-icon class="mr-1"><Monitor /></el-icon> {{ $t('posttrain.pages_posttrain_posttraindetail.view_workload_ae1fb3cc') }} </el-button>
        <el-button type="danger" plain size="default" @click="handleDelete">
          <el-icon class="mr-1"><Delete /></el-icon> {{ $t('posttrain.pages_posttrain_posttraindetail.delete_record_a111333d') }} </el-button>
      </div>
    </div>

    <template v-if="run">
      <!-- Basic Info -->
      <el-card class="mt-4 safe-card" shadow="never">
        <div class="flex items-center">
          <div class="w-1 hx-16 bg-[var(--safe-primary)] mr-2 rounded-sm"></div>
          <span class="fs-subtitle font-medium">{{ $t('posttrain.pages_posttrain_posttraindetail.basic_info_09a7b0b9') }}</span>
        </div>
        <el-descriptions class="m-t-4" border :column="4" direction="vertical">
          <el-descriptions-item :label="$t('posttrain.pages_posttrain_posttraindetail.run_name_c4f16bb4')">{{ run.displayName }}</el-descriptions-item>
          <el-descriptions-item :label="$t('posttrain.pages_posttrain_posttraindetail.run_id_79adb123')">
            <span class="break-all">{{ run.runId }}</span>
          </el-descriptions-item>
          <el-descriptions-item :label="$t('posttrain.pages_posttrain_posttraindetail.train_type_f8e484d0')">
            <el-tag size="small" :type="run.trainType === 'sft' ? 'success' : 'warning'" effect="plain">
              {{ run.trainType.toUpperCase() }}
            </el-tag>
          </el-descriptions-item>
          <el-descriptions-item :label="$t('posttrain.pages_posttrain_posttraindetail.strategy_69fb26dd')">{{ run.strategy }}</el-descriptions-item>
          <el-descriptions-item :label="$t('posttrain.pages_posttrain_posttraindetail.status_bae7d5be')">
            <el-tag size="small" :type="statusTagType(run.status)">{{ run.status }}</el-tag>
          </el-descriptions-item>
          <el-descriptions-item :label="$t('posttrain.pages_posttrain_posttraindetail.workspace_4ca0a75c')">{{ run.workspace }}</el-descriptions-item>
          <el-descriptions-item :label="$t('posttrain.pages_posttrain_posttraindetail.cluster_d75dc68b')">{{ run.cluster || '-' }}</el-descriptions-item>
          <el-descriptions-item :label="$t('posttrain.pages_posttrain_posttraindetail.owner_89ff3122')">{{ run.userName || run.userId || '-' }}</el-descriptions-item>
          <el-descriptions-item :label="$t('posttrain.pages_posttrain_posttraindetail.workload_id_d1100759')" :span="2">
            <el-link type="primary" :underline="false" @click="goWorkload">
              {{ run.workloadId }}
              <el-icon class="ml-1"><Right /></el-icon>
            </el-link>
          </el-descriptions-item>
          <el-descriptions-item :label="$t('posttrain.pages_posttrain_posttraindetail.created_accf40c8')">{{ formatTimeStr(run.createdAt) }}</el-descriptions-item>
          <el-descriptions-item :label="$t('posttrain.pages_posttrain_posttraindetail.duration_1370004d')">{{ run.duration || '-' }}</el-descriptions-item>
          <el-descriptions-item :label="$t('posttrain.pages_posttrain_posttraindetail.base_model_234a18cf')" :span="2">{{ run.baseModelName || '-' }}</el-descriptions-item>
          <el-descriptions-item :label="$t('posttrain.pages_posttrain_posttraindetail.dataset_10526894')" :span="2">{{ run.datasetName || '-' }}</el-descriptions-item>
          <el-descriptions-item :label="$t('posttrain.pages_posttrain_posttraindetail.image_50e19fda')" :span="4">
            <span class="break-all">{{ run.image || '-' }}</span>
          </el-descriptions-item>
        </el-descriptions>
      </el-card>

      <!-- Resource -->
      <el-card class="mt-4 safe-card" shadow="never">
        <div class="flex items-center">
          <div class="w-1 hx-16 bg-[var(--safe-primary)] mr-2 rounded-sm"></div>
          <span class="fs-subtitle font-medium">{{ $t('posttrain.pages_posttrain_posttraindetail.resource_021493f3') }}</span>
        </div>
        <div class="grid gap-3 mt-4 sm:grid-cols-2 lg:grid-cols-3">
          <StatCard :label="$t('posttrain.pages_posttrain_posttraindetail.nodes_9e325452')" :value="run.nodeCount ?? '-'" :icon="DataLine" />
          <StatCard :label="$t('posttrain.pages_posttrain_posttraindetail.gpu_node_c8ee4f67')" :value="run.gpuPerNode ?? '-'" :icon="Monitor" />
          <StatCard label="CPU" :value="run.cpu || '-'" :icon="Cpu" />
          <StatCard :label="$t('posttrain.pages_posttrain_posttraindetail.memory_89c8a285')" :value="run.memory || '-'" :icon="Box" />
          <StatCard :label="$t('posttrain.pages_posttrain_posttraindetail.shared_memory_555ea2ea')" :value="run.sharedMemory || '-'" :icon="Collection" />
          <StatCard :label="$t('posttrain.pages_posttrain_posttraindetail.ephemeral_2e0924d2')" :value="run.ephemeralStorage || '-'" :icon="Collection" />
        </div>
      </el-card>

      <!-- Parameters -->
      <el-card class="mt-4 safe-card" shadow="never">
        <div class="flex items-center">
          <div class="w-1 hx-16 bg-[var(--safe-primary)] mr-2 rounded-sm"></div>
          <span class="fs-subtitle font-medium">{{ $t('posttrain.pages_posttrain_posttraindetail.parameters_a975eea3') }}</span>
        </div>
        <template v-if="run.parameterSnapshot && Object.keys(run.parameterSnapshot).length">
          <el-descriptions class="m-t-4" border :column="4" direction="vertical">
            <el-descriptions-item
              v-for="(val, key) in run.parameterSnapshot"
              :key="String(key)"
              :label="String(key)"
            >
              {{ formatParamValue(val) }}
            </el-descriptions-item>
          </el-descriptions>
        </template>
        <div v-else-if="run.parameterSummary" class="param-summary mt-4">
          {{ run.parameterSummary }}
        </div>
        <div v-else class="text-gray-400 text-sm mt-4"> {{ $t('posttrain.pages_posttrain_posttraindetail.no_parameter_data_available_80a9a543') }} </div>
      </el-card>

      <!-- Output / Registration -->
      <el-card class="mt-4 safe-card" shadow="never">
        <div class="flex items-center">
          <div class="w-1 hx-16 bg-[var(--safe-primary)] mr-2 rounded-sm"></div>
          <span class="fs-subtitle font-medium">{{ $t('posttrain.pages_posttrain_posttraindetail.output_registration_395ee5a7') }}</span>
        </div>
        <el-descriptions class="m-t-4" border :column="3" direction="vertical">
          <el-descriptions-item :label="$t('posttrain.pages_posttrain_posttraindetail.export_f3e4fadb')">
            <el-tag size="small" :type="run.exportModel ? 'success' : 'info'" effect="plain">
              {{ run.exportModel ? $uiText("Enabled") : $uiText("Disabled") }}
            </el-tag>
          </el-descriptions-item>
          <el-descriptions-item :label="$t('posttrain.pages_posttrain_posttraindetail.output_path_b61e7140')">
            <span class="text-xs break-all">{{ run.outputPath || '-' }}</span>
          </el-descriptions-item>
          <el-descriptions-item v-if="run.modelId" :label="$t('posttrain.pages_posttrain_posttraindetail.model_68c2cc7f')">
            <el-link type="primary" :underline="false" @click="goModel">
              {{ run.modelDisplayName || run.modelId }}
              <el-tag v-if="run.modelPhase" size="small" class="ml-1" effect="plain">{{ run.modelPhase }}</el-tag>
            </el-link>
          </el-descriptions-item>
        </el-descriptions>
      </el-card>

      <!-- Metrics -->
      <el-card class="mt-4 safe-card" shadow="never">
        <div class="flex items-center">
          <div class="w-1 hx-16 bg-[var(--safe-primary)] mr-2 rounded-sm"></div>
          <span class="fs-subtitle font-medium">{{ $t('posttrain.pages_posttrain_posttraindetail.metrics_ddf6a1f0') }}</span>
        </div>
        <div v-if="metricsLoading" class="text-center p-y-4 mt-4">
          <el-icon class="is-loading"><Loading /></el-icon>
        </div>
        <template v-else-if="metrics">
          <el-descriptions class="m-t-4" border :column="2" direction="vertical">
            <el-descriptions-item :label="$t('posttrain.pages_posttrain_posttraindetail.latest_loss_8c2984da')">
              {{ metrics.latestLoss != null ? Number(metrics.latestLoss).toFixed(4) : '-' }}
            </el-descriptions-item>
            <el-descriptions-item :label="$t('posttrain.pages_posttrain_posttraindetail.source_6da13add')">{{ metrics.source || '-' }}</el-descriptions-item>
          </el-descriptions>
          <div v-if="metrics.availableMetrics?.length" class="text-xs text-gray-400 mt-2"> {{ $t('posttrain.pages_posttrain_posttraindetail.available_4a8c2fb2') }} {{ metrics.availableMetrics.join(', ') }}
          </div>
          <div v-if="lossChartData.length" class="loss-chart mt-3">
            <div class="chart-label">{{ $t('posttrain.pages_posttrain_posttraindetail.loss_curve_8fdfb605') }}</div>
            <div class="sparkline">
              <svg :viewBox="`0 0 ${lossChartData.length} 100`" preserveAspectRatio="none">
                <polyline
                  :points="sparklinePoints"
                  fill="none"
                  stroke="var(--el-color-primary)"
                  stroke-width="1.5"
                  vector-effect="non-scaling-stroke"
                />
              </svg>
            </div>
          </div>
        </template>
        <div v-else class="text-gray-400 text-sm mt-4">{{ $t('posttrain.pages_posttrain_posttraindetail.no_structured_metrics_available_b6a465a5') }}</div>
      </el-card>
    </template>
  </div>
</template>

<script setup lang="ts">import { uiText as localizeUiText } from '@/i18n/locale'

import { ref, computed, watch, h } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { ElMessage, ElMessageBox } from 'element-plus'
import {
  ArrowLeft, Monitor, Delete, Right, Loading,
  Cpu, Box, Collection, DataLine,
} from '@element-plus/icons-vue'
import { useDark } from '@vueuse/core'
import { formatTimeStr } from '@/utils'
import { getPostTrainRunDetail, getPostTrainRunMetrics, deletePostTrainRun } from '@/services/posttrain'
import type { PostTrainRunItem, PostTrainMetricsResp } from '@/services/posttrain'
import StatCard from '@/components/Base/StatCard.vue'

const route = useRoute()
const router = useRouter()
const isDark = useDark()

const runId = computed(() => route.query.runId as string)

const runLoading = ref(false)
const metricsLoading = ref(false)

const run = ref<PostTrainRunItem | null>(null)
const metrics = ref<PostTrainMetricsResp | null>(null)

const statusTagType = (status: string) => {
  const map: Record<string, string> = {
    Running: 'primary', Succeeded: 'success', Failed: 'danger', Pending: 'info', Stopped: 'info',
  }
  return map[status] || 'info'
}

const formatParamValue = (val: unknown): string => {
  if (typeof val === 'boolean') return val ? 'Yes' : 'No'
  if (val == null) return '-'
  return String(val)
}

const lossChartData = computed(() => {
  return metrics.value?.series?.loss ?? metrics.value?.series?.train_loss ?? []
})

const sparklinePoints = computed(() => {
  const data = lossChartData.value
  if (!data.length) return ''
  const maxVal = Math.max(...data.map((p) => p.value))
  const minVal = Math.min(...data.map((p) => p.value))
  const range = maxVal - minVal || 1
  return data
    .map((p, i) => `${i},${100 - ((p.value - minVal) / range) * 90 - 5}`)
    .join(' ')
})

const loadRun = async () => {
  if (!runId.value) return
  runLoading.value = true
  try {
    run.value = (await getPostTrainRunDetail(runId.value)) as unknown as PostTrainRunItem
  } catch {
    run.value = null
    ElMessage.error(localizeUiText("Failed to load run detail"))
  } finally {
    runLoading.value = false
  }
}

const loadMetrics = async () => {
  if (!runId.value) return
  metricsLoading.value = true
  try {
    metrics.value = (await getPostTrainRunMetrics(runId.value)) as unknown as PostTrainMetricsResp
  } catch {
    metrics.value = null
  } finally {
    metricsLoading.value = false
  }
}

const goWorkload = () => {
  if (!run.value) return
  const path = run.value.trainType === 'rl' ? '/rayjob/detail' : '/training/detail'
  router.push({ path, query: { id: run.value.workloadId } })
}

const goModel = () => {
  if (run.value?.modelId) {
    router.push(`/model-square/detail/${run.value.modelId}`)
  }
}

const handleDelete = async () => {
  if (!run.value) return
  const msg = h('span', null, [
    'Delete training record ',
    h('b', null, run.value.displayName),
    '? This only removes the record, not the actual workload.',
  ])
  try {
    await ElMessageBox.confirm(msg, localizeUiText("Delete Record"), {
      confirmButtonText: localizeUiText("Delete"),
      cancelButtonText: localizeUiText("Cancel"),
      type: 'warning',
    })
    await deletePostTrainRun(run.value.runId)
    ElMessage.success(localizeUiText("Record deleted"))
    router.push('/posttrain')
  } catch (err) {
    if (err !== 'cancel' && err !== 'close') {
      ElMessage.error(localizeUiText("Failed to delete record"))
    }
  }
}

watch(runId, () => {
  loadRun()
  loadMetrics()
}, { immediate: true })

defineOptions({ name: 'PostTrainDetail' })
</script>

<style scoped lang="scss">
.param-summary {
  font-family: ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, monospace;
  font-size: 13px;
  padding: 8px 12px;
  background: var(--el-fill-color-light);
  border-radius: 6px;
  word-break: break-all;
}

.loss-chart {
  .chart-label {
    font-size: 12px;
    color: var(--el-text-color-secondary);
    margin-bottom: 4px;
  }

  .sparkline {
    height: 80px;
    border: 1px solid var(--el-border-color-lighter);
    border-radius: 6px;
    padding: 4px;

    svg {
      width: 100%;
      height: 100%;
    }
  }
}
</style>
