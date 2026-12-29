<template>
  <div v-if="task" class="w-header">
    <div class="w-row">
      <div class="w-left">
        <el-button @click="router.back()" :icon="ArrowLeft" text type="primary" class="mr-2 mt-1"> {{ $t('modeloptimization.pages_modeloptimization_detail.back_b52b36b7') }} </el-button>
        <h1 class="w-name">{{ task.displayName || task.id }}</h1>
        <TaskStatusTag :status="liveStatus || task.status" class="ml-2" />
      </div>
      <div class="w-right">
        <el-button
          type="warning"
          plain
          :icon="VideoPause"
          :disabled="!isRunning"
          @click="handleInterrupt"
        >{{ $t('modeloptimization.pages_modeloptimization_detail.interrupt_d5db4549') }}</el-button>
        <el-button
          type="primary"
          plain
          :icon="RefreshRight"
          :disabled="!canRetry"
          @click="handleRetry"
        >{{ $t('modeloptimization.pages_modeloptimization_detail.retry_9f5cd8a2') }}</el-button>
      </div>
    </div>
    <div class="w-meta">
      <span class="item"><span class="label">{{ $t('modeloptimization.pages_modeloptimization_detail.model_68c2cc7f') }}</span>{{ task.modelId }}</span>
      <span class="item"><span class="label">{{ $t('modeloptimization.pages_modeloptimization_detail.workspace_4ca0a75c') }}</span>{{ task.workspace }}</span>
      <span class="item" v-if="task.userName"><span class="label">{{ $t('modeloptimization.pages_modeloptimization_detail.user_9f8a2389') }}</span>{{ task.userName }}</span>
      <span class="item"><span class="label">{{ $t('modeloptimization.pages_modeloptimization_detail.created_accf40c8') }}</span>{{ formatTimeStr(task.createdAt) }}</span>
      <span class="item" v-if="task.finishedAt"><span class="label">{{ $t('modeloptimization.pages_modeloptimization_detail.finished_355bcc57') }}</span>{{ formatTimeStr(task.finishedAt) }}</span>
    </div>
    <div class="w-meta mt-2" v-if="task.message">
      <span class="item"><span class="label">{{ $t('modeloptimization.pages_modeloptimization_detail.message_68f4145f') }}</span>{{ task.message }}</span>
    </div>
  </div>

  <el-alert
    v-if="sseError"
    type="warning"
    :title="$t('modeloptimization.pages_modeloptimization_detail.realtime_connection_lost_12a99df6')"
    :closable="false"
    style="margin-bottom: 12px"
  >
    <el-button link @click="connect()">{{ $t('modeloptimization.pages_modeloptimization_detail.reconnect_6988b16a') }}</el-button>
  </el-alert>

  <!-- Task Configuration -->
  <el-card v-if="task" class="mt-4 safe-card" shadow="never">
    <div class="section-header">
      <span class="section-bar" />
      <span class="section-title">{{ $t('modeloptimization.pages_modeloptimization_detail.configuration_75416485') }}</span>
    </div>
    <el-descriptions border :column="4" size="small">
      <el-descriptions-item :label="$t('modeloptimization.pages_modeloptimization_detail.mode_a7b93d21')">{{ task.mode || '-' }}</el-descriptions-item>
      <el-descriptions-item :label="$t('modeloptimization.pages_modeloptimization_detail.framework_fb001b2c')">{{ task.framework || '-' }}</el-descriptions-item>
      <el-descriptions-item :label="$t('modeloptimization.pages_modeloptimization_detail.precision_3dd4db5c')">{{ task.precision || '-' }}</el-descriptions-item>
      <el-descriptions-item :label="$t('modeloptimization.pages_modeloptimization_detail.gpu_type_d7489821')">{{ task.gpuType || '-' }}</el-descriptions-item>
      <el-descriptions-item label="TP">{{ task.tp ?? '-' }}</el-descriptions-item>
      <el-descriptions-item label="EP">{{ task.ep ?? '-' }}</el-descriptions-item>
      <el-descriptions-item label="ISL">{{ task.isl ?? '-' }}</el-descriptions-item>
      <el-descriptions-item label="OSL">{{ task.osl ?? '-' }}</el-descriptions-item>
      <el-descriptions-item :label="$t('modeloptimization.pages_modeloptimization_detail.concurrency_2ec390bf')">{{ task.concurrency ?? '-' }}</el-descriptions-item>
      <el-descriptions-item :label="$t('modeloptimization.pages_modeloptimization_detail.geak_step_limit_544c4ddd')">{{ task.geakStepLimit ?? '-' }}</el-descriptions-item>
      <el-descriptions-item :label="$t('modeloptimization.pages_modeloptimization_detail.kernel_backends_413e71dd')">{{ task.kernelBackends?.join(', ') || '-' }}</el-descriptions-item>
      <el-descriptions-item :label="$t('modeloptimization.pages_modeloptimization_detail.current_phase_236c720c')">{{ task.currentPhaseName || (task.currentPhase ?? '-') }}</el-descriptions-item>
      <el-descriptions-item :label="$t('modeloptimization.pages_modeloptimization_detail.model_path_f59a8fbf')" :span="2">{{ task.modelPath || '-' }}</el-descriptions-item>
      <el-descriptions-item :label="$t('modeloptimization.pages_modeloptimization_detail.image_50e19fda')" :span="2">
        <span class="text-ellipsis">{{ task.image || '-' }}</span>
      </el-descriptions-item>
      <el-descriptions-item :label="$t('modeloptimization.pages_modeloptimization_detail.results_path_5e89bb49')" :span="2">{{ task.resultsPath || '-' }}</el-descriptions-item>
      <el-descriptions-item v-if="task.clawSessionId" :label="$t('modeloptimization.pages_modeloptimization_detail.claw_session_51d5d4b3')" :span="2">{{ task.clawSessionId }}</el-descriptions-item>
    </el-descriptions>
  </el-card>

  <!-- Phase Timeline -->
  <el-card v-if="phases.length" class="mt-4 safe-card" shadow="never">
    <div class="section-header">
      <span class="section-bar" />
      <span class="section-title">{{ $t('modeloptimization.pages_modeloptimization_detail.phase_timeline_082ea09c') }}</span>
    </div>
    <el-steps :active="activePhaseIdx" finish-status="success" process-status="process" align-center>
      <el-step
        v-for="p in uniquePhases"
        :key="p.phase"
        :title="p.phaseName"
        :status="phaseStatus(p)"
      />
    </el-steps>
  </el-card>

  <!-- Tabs -->
  <el-tabs v-model="activeTab" class="mt-4">
    <!-- Benchmark -->
    <el-tab-pane :label="$t('modeloptimization.pages_modeloptimization_detail.benchmark_9ed99e75')" name="benchmark">
      <el-card class="safe-card" shadow="never">
        <el-empty v-if="!benchmarks.length" :description="$t('modeloptimization.pages_modeloptimization_detail.no_benchmark_data_yet_ea7b179c')" />
        <el-table v-else :data="benchmarks" size="small">
          <el-table-column prop="label" :label="$t('modeloptimization.pages_modeloptimization_detail.label_74341e3c')" min-width="180" />
          <el-table-column prop="outputTokensPerSec" :label="$t('modeloptimization.pages_modeloptimization_detail.output_tok_s_4effc9ca')" width="130">
            <template #default="{ row }">{{ row.outputTokensPerSec != null ? Number(row.outputTokensPerSec).toFixed(1) : '-' }}</template>
          </el-table-column>
          <el-table-column prop="tpotMs" :label="$t('modeloptimization.pages_modeloptimization_detail.tpot_ms_d8270881')" width="110">
            <template #default="{ row }">{{ row.tpotMs != null ? Number(row.tpotMs).toFixed(2) : '-' }}</template>
          </el-table-column>
          <el-table-column prop="ttftMs" :label="$t('modeloptimization.pages_modeloptimization_detail.ttft_ms_77daab97')" width="110">
            <template #default="{ row }">{{ row.ttftMs != null ? Number(row.ttftMs).toFixed(2) : '-' }}</template>
          </el-table-column>
          <el-table-column prop="concurrency" :label="$t('modeloptimization.pages_modeloptimization_detail.concurrency_2ec390bf')" width="110" />
          <el-table-column prop="framework" :label="$t('modeloptimization.pages_modeloptimization_detail.framework_fb001b2c')" width="100" />
        </el-table>
      </el-card>
    </el-tab-pane>

    <!-- Kernel -->
    <el-tab-pane :label="$t('modeloptimization.pages_modeloptimization_detail.kernels_d5617d27')" name="kernel">
      <el-card class="safe-card" shadow="never">
        <el-empty v-if="!kernels.length" :description="$t('modeloptimization.pages_modeloptimization_detail.no_kernel_events_yet_ef23b71e')" />
        <el-table v-else :data="kernels" size="small">
          <el-table-column prop="name" :label="$t('modeloptimization.pages_modeloptimization_detail.kernel_74808d3d')" min-width="220" />
          <el-table-column prop="backend" :label="$t('modeloptimization.pages_modeloptimization_detail.backend_e758ca64')" width="130" />
          <el-table-column prop="status" :label="$t('modeloptimization.pages_modeloptimization_detail.status_bae7d5be')" width="120">
            <template #default="{ row }">
              <el-tag
                :type="row.status === 'patched' ? 'success' : row.status === 'failed' ? 'danger' : 'info'"
                size="small"
              >{{ row.status }}</el-tag>
            </template>
          </el-table-column>
          <el-table-column :label="$t('modeloptimization.pages_modeloptimization_detail.baseline_us_9b821c90')" width="120">
            <template #default="{ row }">{{ row.baselineUs != null ? Number(row.baselineUs).toFixed(1) : '-' }}</template>
          </el-table-column>
          <el-table-column :label="$t('modeloptimization.pages_modeloptimization_detail.optimized_us_3606e77e')" width="130">
            <template #default="{ row }">{{ row.optimizedUs != null ? Number(row.optimizedUs).toFixed(1) : '-' }}</template>
          </el-table-column>
        </el-table>
      </el-card>
    </el-tab-pane>

    <!-- Logs -->
    <el-tab-pane :label="$t('modeloptimization.pages_modeloptimization_detail.logs_126dd3b7')" name="log">
      <el-card class="safe-card" shadow="never">
        <el-empty v-if="!logs.length" :description="$t('modeloptimization.pages_modeloptimization_detail.no_logs_yet_c7462a9d')" />
        <div v-else ref="logContainer" class="log-box">
          <p v-for="(l, i) in logs" :key="i" :class="['log-line', `log-${l.level}`]">
            <span class="log-src">[{{ l.source }}]</span> {{ l.message }}
          </p>
        </div>
      </el-card>
    </el-tab-pane>

    <!-- Artifacts -->
    <el-tab-pane :label="$t('modeloptimization.pages_modeloptimization_detail.artifacts_a5b79f59')" name="artifact">
      <el-card class="safe-card" shadow="never">
        <el-empty v-if="!artifacts.length" :description="$t('modeloptimization.pages_modeloptimization_detail.no_artifacts_yet_f41eee69')" />
        <el-table v-else :data="artifacts" size="small">
          <el-table-column prop="path" :label="$t('modeloptimization.pages_modeloptimization_detail.path_519e3913')" min-width="400" />
          <el-table-column :label="$t('modeloptimization.pages_modeloptimization_detail.actions_c3cd636a')" width="120">
            <template #default="{ row }">
              <el-link type="primary" @click="handleDownload(row.path)">{{ $t('modeloptimization.pages_modeloptimization_detail.download_a479c9c3') }}</el-link>
            </template>
          </el-table-column>
        </el-table>
      </el-card>
    </el-tab-pane>
  </el-tabs>

  <el-skeleton v-if="detailLoading" :rows="8" animated class="mt-4" />
</template>

<script lang="ts" setup>import { uiText as localizeUiText } from '@/i18n/locale'

import { ref, computed, onMounted, watch, nextTick } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { ArrowLeft, VideoPause, RefreshRight } from '@element-plus/icons-vue'
import { ElMessage, ElMessageBox } from 'element-plus'
import {
  getOptimizationTask,
  interruptOptimizationTask,
  retryOptimizationTask,
  listOptimizationArtifacts,
  downloadOptimizationArtifact,
} from '@/services/model-optimization'
import type { OptimizationTask, ArtifactItem, PhasePayload } from '@/services/model-optimization/type'
import { formatTimeStr } from '@/utils'
import TaskStatusTag from './components/TaskStatusTag.vue'
import { useOptimizationEvents } from './composables/useOptimizationEvents'

const route = useRoute()
const router = useRouter()
const taskId = computed(() => (route.params.id as string) || '')

const task = ref<OptimizationTask | null>(null)
const detailLoading = ref(false)
const artifacts = ref<ArtifactItem[]>([])
const activeTab = ref('benchmark')
const logContainer = ref<HTMLElement | null>(null)

const {
  phases,
  benchmarks,
  kernels,
  logs,
  taskStatus: liveStatus,
  isDone,
  sseError,
  connect,
  close: closeSSE,
  reset: resetSSE,
} = useOptimizationEvents(taskId.value)

const isRunning = computed(() => (liveStatus.value || task.value?.status) === 'Running')
const canRetry = computed(() => {
  const s = liveStatus.value || task.value?.status
  return s === 'Failed' || s === 'Interrupted'
})

const uniquePhases = computed(() => {
  const map = new Map<number, PhasePayload>()
  for (const p of phases.value) map.set(p.phase, p)
  return [...map.values()].sort((a, b) => a.phase - b.phase)
})

const activePhaseIdx = computed(() => {
  const arr = uniquePhases.value
  let lastIdx = -1
  let lastItem: PhasePayload | null = null
  for (let i = arr.length - 1; i >= 0; i--) {
    if (arr[i].status === 'started' || arr[i].status === 'completed') {
      lastIdx = i
      lastItem = arr[i]
      break
    }
  }
  if (!lastItem) return 0
  return lastItem.status === 'completed' ? lastIdx + 1 : lastIdx
})

const phaseStatus = (p: PhasePayload) => {
  if (p.status === 'completed') return 'success'
  if (p.status === 'started') return 'process'
  if (p.status === 'failed') return 'error'
  return 'wait'
}

const fetchDetail = async () => {
  if (!taskId.value) return
  detailLoading.value = true
  try {
    const res = await getOptimizationTask(taskId.value)
    task.value = (res as any)?.data ?? res
  } catch (e: any) {
    console.error('[OptDetail] fetchDetail failed:', e)
    ElMessage.error(e?.message || localizeUiText("Failed to load task detail"))
  } finally {
    detailLoading.value = false
  }
}

const fetchArtifacts = async () => {
  if (!taskId.value) return
  try {
    const res = await listOptimizationArtifacts(taskId.value)
    artifacts.value = (res as any)?.items ?? res ?? []
  } catch {
    artifacts.value = []
  }
}

const handleDownload = (path: string) => {
  downloadOptimizationArtifact(taskId.value, path)
}

const handleInterrupt = async () => {
  try {
    await ElMessageBox.confirm(localizeUiText("Interrupt this task?"), localizeUiText("Interrupt"), {
      confirmButtonText: localizeUiText("Interrupt"),
      type: 'warning',
    })
    await interruptOptimizationTask(taskId.value)
    ElMessage.success(localizeUiText("Task interrupted"))
  } catch (e: any) {
    if (e === 'cancel' || e === 'close') return
    ElMessage.error(e?.message || localizeUiText("Failed to interrupt task"))
  } finally {
    fetchDetail()
  }
}

const handleRetry = async () => {
  try {
    await ElMessageBox.confirm(localizeUiText("Retry this task?"), localizeUiText("Retry"), {
      confirmButtonText: localizeUiText("Retry"),
      type: 'info',
    })
    await retryOptimizationTask(taskId.value)
    ElMessage.success(localizeUiText("Task retried"))
    resetSSE()
    connect()
  } catch (e: any) {
    if (e === 'cancel' || e === 'close') return
    ElMessage.error(e?.message || localizeUiText("Failed to retry task"))
  } finally {
    fetchDetail()
  }
}

watch(logs, async () => {
  await nextTick()
  if (logContainer.value) {
    logContainer.value.scrollTop = logContainer.value.scrollHeight
  }
}, { deep: true })

watch(isDone, (v) => {
  if (v) {
    fetchDetail()
    fetchArtifacts()
  }
})

onMounted(async () => {
  await fetchDetail()
  fetchArtifacts()
  connect()
})
</script>

<style scoped>
.w-header { margin-bottom: 8px; }
.w-row { display: flex; justify-content: space-between; align-items: center; }
.w-left { display: flex; align-items: center; gap: 4px; }
.w-right { display: flex; gap: 8px; }
.w-name { font-size: 20px; font-weight: 600; margin: 0; }
.w-meta { display: flex; flex-wrap: wrap; gap: 16px 24px; margin-top: 8px; font-size: 13px; color: var(--el-text-color-secondary); }
.w-meta .label { font-weight: 500; margin-right: 6px; }
.mt-2 { margin-top: 8px; }
.text-ellipsis { overflow: hidden; text-overflow: ellipsis; white-space: nowrap; max-width: 400px; display: inline-block; vertical-align: bottom; }

.section-header { display: flex; align-items: center; gap: 8px; margin-bottom: 16px; }
.section-bar { width: 3px; height: 16px; border-radius: 2px; background: var(--safe-primary, var(--el-color-primary)); }
.section-title { font-weight: 600; font-size: 14px; }

.log-box {
  max-height: calc(100vh / var(--zoom) - 380px);
  overflow-y: auto;
  font-family: ui-monospace, SFMono-Regular, Menlo, monospace;
  font-size: 12px;
  white-space: pre-wrap;
  background: #111;
  color: #ddd;
  padding: 12px;
  border-radius: 6px;
}
.log-line { margin: 0; padding: 1px 0; }
.log-src { color: #888; margin-right: 6px; }
.log-info { color: #0f0; }
.log-warn { color: #ff0; }
.log-error { color: #f44; }
</style>
