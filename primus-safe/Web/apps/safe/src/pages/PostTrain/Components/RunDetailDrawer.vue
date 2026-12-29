<template>
  <el-drawer
    :model-value="visible"
    :title="$t('posttrain.pages_posttrain_components_rundetaildrawer.run_detail_befef879')"
    size="620"
    @close="emit('update:visible', false)"
    destroy-on-close
  >
    <div v-if="loading" class="text-center p-y-8">
      <el-icon class="is-loading" :size="24"><Loading /></el-icon>
    </div>

    <template v-else-if="run">
      <!-- Basic Info -->
      <section class="drawer-section">
        <div class="section-title">{{ $t('posttrain.pages_posttrain_components_rundetaildrawer.basic_info_09a7b0b9') }}</div>
        <el-descriptions border :column="2" size="small">
          <el-descriptions-item :label="$t('posttrain.pages_posttrain_components_rundetaildrawer.run_name_c4f16bb4')">{{ run.displayName }}</el-descriptions-item>
          <el-descriptions-item :label="$t('posttrain.pages_posttrain_components_rundetaildrawer.status_bae7d5be')">
            <el-tag size="small" :type="statusTagType(run.status)">{{ run.status }}</el-tag>
          </el-descriptions-item>
          <el-descriptions-item :label="$t('posttrain.pages_posttrain_components_rundetaildrawer.train_type_f8e484d0')">
            <el-tag size="small" :type="run.trainType === 'sft' ? 'success' : 'warning'" effect="plain">
              {{ run.trainType.toUpperCase() }}
            </el-tag>
          </el-descriptions-item>
          <el-descriptions-item :label="$t('posttrain.pages_posttrain_components_rundetaildrawer.strategy_69fb26dd')">{{ run.strategy }}</el-descriptions-item>
          <el-descriptions-item :label="$t('posttrain.pages_posttrain_components_rundetaildrawer.workspace_4ca0a75c')">{{ run.workspace }}</el-descriptions-item>
          <el-descriptions-item :label="$t('posttrain.pages_posttrain_components_rundetaildrawer.owner_89ff3122')">{{ run.userName || run.userId || '-' }}</el-descriptions-item>
          <el-descriptions-item :label="$t('posttrain.pages_posttrain_components_rundetaildrawer.workload_id_d1100759')" :span="2">
            <el-link type="primary" :underline="false" @click="goWorkload">
              {{ run.workloadId }}
              <el-icon class="ml-1"><Right /></el-icon>
            </el-link>
          </el-descriptions-item>
          <el-descriptions-item :label="$t('posttrain.pages_posttrain_components_rundetaildrawer.image_50e19fda')" :span="2">
            <span class="text-xs break-all">{{ run.image || '-' }}</span>
          </el-descriptions-item>
          <el-descriptions-item :label="$t('posttrain.pages_posttrain_components_rundetaildrawer.created_accf40c8')">{{ formatTimeStr(run.createdAt) }}</el-descriptions-item>
          <el-descriptions-item :label="$t('posttrain.pages_posttrain_components_rundetaildrawer.duration_1370004d')">{{ run.duration || '-' }}</el-descriptions-item>
        </el-descriptions>
      </section>

      <!-- Resource Snapshot -->
      <section class="drawer-section">
        <div class="section-title">{{ $t('posttrain.pages_posttrain_components_rundetaildrawer.resource_snapshot_baa1af58') }}</div>
        <el-descriptions border :column="3" size="small">
          <el-descriptions-item :label="$t('posttrain.pages_posttrain_components_rundetaildrawer.nodes_9e325452')">{{ run.nodeCount ?? '-' }}</el-descriptions-item>
          <el-descriptions-item :label="$t('posttrain.pages_posttrain_components_rundetaildrawer.gpu_node_1aecc3e1')">{{ run.gpuPerNode ?? '-' }}</el-descriptions-item>
          <el-descriptions-item label="CPU">{{ run.cpu || '-' }}</el-descriptions-item>
          <el-descriptions-item :label="$t('posttrain.pages_posttrain_components_rundetaildrawer.memory_89c8a285')">{{ run.memory || '-' }}</el-descriptions-item>
          <el-descriptions-item :label="$t('posttrain.pages_posttrain_components_rundetaildrawer.shared_mem_cac38744')">{{ run.sharedMemory || '-' }}</el-descriptions-item>
          <el-descriptions-item :label="$t('posttrain.pages_posttrain_components_rundetaildrawer.ephemeral_2e0924d2')">{{ run.ephemeralStorage || '-' }}</el-descriptions-item>
        </el-descriptions>
      </section>

      <!-- Parameter Snapshot -->
      <section class="drawer-section">
        <div class="section-title">{{ $t('posttrain.pages_posttrain_components_rundetaildrawer.parameter_snapshot_6b02a489') }}</div>
        <div v-if="run.parameterSummary" class="param-summary">
          {{ run.parameterSummary }}
        </div>
        <el-collapse v-if="run.parameterSnapshot">
          <el-collapse-item :title="$t('posttrain.pages_posttrain_components_rundetaildrawer.full_parameters_json_f4519e74')" name="params">
            <pre class="param-json">{{ JSON.stringify(run.parameterSnapshot, null, 2) }}</pre>
          </el-collapse-item>
        </el-collapse>
        <div v-if="!run.parameterSummary && !run.parameterSnapshot" class="text-gray-400 text-sm"> {{ $t('posttrain.pages_posttrain_components_rundetaildrawer.no_parameter_data_available_80a9a543') }} </div>
      </section>

      <!-- Output / Registration -->
      <section class="drawer-section">
        <div class="section-title">{{ $t('posttrain.pages_posttrain_components_rundetaildrawer.output_registration_395ee5a7') }}</div>
        <el-descriptions border :column="2" size="small">
          <el-descriptions-item :label="$t('posttrain.pages_posttrain_components_rundetaildrawer.export_f3e4fadb')">
            <el-tag size="small" :type="run.exportModel ? 'success' : 'info'" effect="plain">
              {{ run.exportModel ? $uiText("Enabled") : $uiText("Disabled") }}
            </el-tag>
          </el-descriptions-item>
          <el-descriptions-item :label="$t('posttrain.pages_posttrain_components_rundetaildrawer.output_path_b61e7140')">
            <span class="text-xs break-all">{{ run.outputPath || '-' }}</span>
          </el-descriptions-item>
          <el-descriptions-item :label="$t('posttrain.pages_posttrain_components_rundetaildrawer.model_68c2cc7f')" v-if="run.modelId">
            <el-link type="primary" :underline="false" @click="goModel">
              {{ run.modelDisplayName || run.modelId }}
              <el-tag v-if="run.modelPhase" size="small" class="ml-1" effect="plain">{{ run.modelPhase }}</el-tag>
            </el-link>
          </el-descriptions-item>
        </el-descriptions>
      </section>

      <!-- Metrics -->
      <section class="drawer-section">
        <div class="section-title">{{ $t('posttrain.pages_posttrain_components_rundetaildrawer.metrics_ddf6a1f0') }}</div>
        <div v-if="metricsLoading" class="text-center p-y-4">
          <el-icon class="is-loading"><Loading /></el-icon>
        </div>
        <template v-else-if="metrics">
          <el-descriptions border :column="2" size="small" class="m-b-3">
            <el-descriptions-item :label="$t('posttrain.pages_posttrain_components_rundetaildrawer.latest_loss_8c2984da')">
              {{ metrics.latestLoss != null ? Number(metrics.latestLoss).toFixed(4) : '-' }}
            </el-descriptions-item>
            <el-descriptions-item :label="$t('posttrain.pages_posttrain_components_rundetaildrawer.source_6da13add')">{{ metrics.source || '-' }}</el-descriptions-item>
          </el-descriptions>
          <div v-if="metrics.availableMetrics?.length" class="text-xs text-gray-400"> {{ $t('posttrain.pages_posttrain_components_rundetaildrawer.available_4a8c2fb2') }} {{ metrics.availableMetrics.join(', ') }}
          </div>
          <div v-if="lossChartData.length" class="loss-chart">
            <div class="chart-label">{{ $t('posttrain.pages_posttrain_components_rundetaildrawer.loss_curve_8fdfb605') }}</div>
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
        <div v-else class="text-gray-400 text-sm">{{ $t('posttrain.pages_posttrain_components_rundetaildrawer.no_structured_metrics_available_b6a465a5') }}</div>
      </section>
    </template>
  </el-drawer>
</template>

<script setup lang="ts">
import { ref, computed, watch } from 'vue'
import { useRouter } from 'vue-router'
import { Loading, Right } from '@element-plus/icons-vue'
import { formatTimeStr } from '@/utils'
import { getPostTrainRunDetail, getPostTrainRunMetrics } from '@/services/posttrain'
import type { PostTrainRunItem, PostTrainMetricsResp } from '@/services/posttrain'

const props = defineProps<{
  visible: boolean
  runId: string
}>()

const emit = defineEmits<{
  'update:visible': [value: boolean]
}>()

const router = useRouter()
const loading = ref(false)
const metricsLoading = ref(false)
const run = ref<PostTrainRunItem | null>(null)
const metrics = ref<PostTrainMetricsResp | null>(null)

const statusTagType = (status: string) => {
  const map: Record<string, string> = {
    Running: 'primary', Succeeded: 'success', Failed: 'danger', Pending: 'info', Stopped: 'info',
  }
  return map[status] || 'info'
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

const goWorkload = () => {
  if (run.value?.workloadId) {
    router.push({ path: '/training/detail', query: { id: run.value.workloadId } })
  }
}

const goModel = () => {
  if (run.value?.modelId) {
    router.push(`/model-square/detail/${run.value.modelId}`)
  }
}

const loadDetail = async () => {
  if (!props.runId) return
  loading.value = true
  try {
    run.value = (await getPostTrainRunDetail(props.runId)) as unknown as PostTrainRunItem
  } catch {
    run.value = null
  } finally {
    loading.value = false
  }
}

const loadMetrics = async () => {
  if (!props.runId) return
  metricsLoading.value = true
  try {
    metrics.value = (await getPostTrainRunMetrics(props.runId)) as unknown as PostTrainMetricsResp
  } catch {
    metrics.value = null
  } finally {
    metricsLoading.value = false
  }
}

watch(
  () => props.visible,
  (val) => {
    if (val && props.runId) {
      loadDetail()
      loadMetrics()
    } else {
      run.value = null
      metrics.value = null
    }
  },
)
</script>

<style scoped lang="scss">
.drawer-section {
  margin-bottom: 24px;

  .section-title {
    font-size: 14px;
    font-weight: 600;
    margin-bottom: 12px;
    padding-left: 8px;
    border-left: 3px solid var(--el-color-primary);
  }
}

.param-summary {
  font-family: monospace;
  font-size: 13px;
  padding: 8px 12px;
  background: var(--el-fill-color-light);
  border-radius: 6px;
  margin-bottom: 8px;
  word-break: break-all;
}

.param-json {
  font-size: 12px;
  line-height: 1.5;
  max-height: 300px;
  overflow: auto;
  margin: 0;
  white-space: pre-wrap;
  word-break: break-all;
}

.loss-chart {
  margin-top: 12px;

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
