<template>
  <WorkloadHeader
    v-if="detailData"
    :detail-data="detailData"
    :edit-disabled="editDisabled"
    @edit="onEdit"
    @clone="onClone"
    @delete="onDelete"
    @stop="onStop"
  />

  <el-tabs v-model="activeTab" class="mt-4">
    <el-tab-pane :label="$t('training.pages_training_trainingdetail.overview_0efc2e6b')" name="overview">
      <el-card class="mt-2 safe-card" shadow="never">
        <div class="flex items-center">
          <div class="w-1 hx-16 bg-[var(--safe-primary)] mr-2 rounded-sm"></div>
          <span class="fs-subtitle font-medium">{{ $t('training.pages_training_trainingdetail.configuration_0652e436') }}</span>
        </div>

        <el-descriptions v-if="detailData" class="m-t-4" border :column="5" direction="vertical">
          <el-descriptions-item :label="$t('training.pages_training_trainingdetail.image_0e762927')">{{
            (Array.isArray(detailData.images) ? detailData.images[0] : undefined) ??
            detailData.image ??
            '-'
          }}</el-descriptions-item>
          <el-descriptions-item :label="$t('training.pages_training_trainingdetail.kind_0ef25ae0')">{{
            detailData.groupVersionKind?.kind ?? '-'
          }}</el-descriptions-item>
          <el-descriptions-item :label="$t('training.pages_training_trainingdetail.maxretry_826a76b6')">{{ detailData.maxRetry }}</el-descriptions-item>
          <el-descriptions-item :label="$t('training.pages_training_trainingdetail.priority_3345867e')">{{
            PRIORITY_LABEL_MAP[detailData.priority as PriorityValue]
          }}</el-descriptions-item>
          <el-descriptions-item :label="$t('training.pages_training_trainingdetail.dispatchcount_a866b131')">{{
            detailData.dispatchCount
          }}</el-descriptions-item>

          <el-descriptions-item :label="$t('training.pages_training_trainingdetail.entrypoint_f089c46a')" :span="3">
            <div>
              <span v-if="!entryPointExpanded">
                {{ truncatedEntryPoint }}...
                <el-button type="text" @click="entryPointExpanded = true">{{ $t('training.pages_training_trainingdetail.view_more_6319b15f') }}</el-button>
              </span>
              <span v-else>
                <pre style="white-space: pre-wrap; word-break: break-word">{{
                  decodedEntryPoint
                }}</pre>
                <el-button type="text" @click="entryPointExpanded = false">{{ $t('training.pages_training_trainingdetail.collapse_9cf188d3') }}</el-button>
              </span>
            </div>
          </el-descriptions-item>
          <el-descriptions-item :label="$t('training.pages_training_trainingdetail.secondsuntiltimeout_2c117285')" v-if="detailData.secondsUntilTimeout">{{
            detailData.secondsUntilTimeout
          }}</el-descriptions-item>
          <el-descriptions-item :label="$t('training.pages_training_trainingdetail.timeout_56d3c949')" v-if="detailData.timeout"
            >{{ detailData.timeout ?? 0 }}{{ $t('training.pages_training_trainingdetail.s_a0f1490a') }}</el-descriptions-item
          >

          <el-descriptions-item :label="$t('training.pages_training_trainingdetail.specifiednode_f26c8cf1')" v-if="detailData?.specifiedNodes?.length">{{
            detailData?.specifiedNodes?.join(',') || '-'
          }}</el-descriptions-item>
          <el-descriptions-item :label="$t('training.pages_training_trainingdetail.nodesaffinity_fed95312')" v-if="detailData.nodesAffinity">{{
            detailData.nodesAffinity
          }}</el-descriptions-item>
          <el-descriptions-item v-if="detailData.dependencies?.length" :label="$t('training.pages_training_trainingdetail.dependencies_495117c3')">
            <div class="flex flex-wrap gap-2">
              <el-link
                v-for="dep in detailData.dependencies"
                :key="dep"
                type="primary"
                :underline="false"
                @click="goDetail(dep)"
              >
                {{ dep }}
              </el-link>
            </div>
          </el-descriptions-item>
          <el-descriptions-item
            v-if="detailData.env && Object.keys(detailData.env).length > 0"
            :label="$t('training.pages_training_trainingdetail.env_920f8f58')"
            :span="2"
          >
            <div>
              <template v-if="Object.keys(detailData.env).length === 1">
                <div>{{ firstEnvKey }}: {{ firstEnvValue }}</div>
              </template>
              <template v-else>
                <template v-if="!envExpanded">
                  <div>{{ firstEnvKey }}: {{ firstEnvValue }}</div>
                  <el-button type="text" @click="envExpanded = true">{{ $t('training.pages_training_trainingdetail.view_more_6319b15f') }}</el-button>
                </template>
                <template v-else>
                  <div v-for="(value, key) in detailData.env" :key="key">
                    {{ key }}: {{ value }}
                  </div>
                  <el-button type="text" @click="envExpanded = false">{{ $t('training.pages_training_trainingdetail.collapse_9cf188d3') }}</el-button>
                </template>
              </template>
            </div>
          </el-descriptions-item>
          <el-descriptions-item :label="$t('training.pages_training_trainingdetail.forcehostnetwork_68ab1ac1')">{{
            detailData.forceHostNetwork ? $uiText("Yes") : $uiText("No")
          }}</el-descriptions-item>
        </el-descriptions>
      </el-card>

      <WorkloadNotificationCard :workload-id="workloadId" :phase="detailData?.phase" />

      <el-card class="mt-6 safe-card" shadow="never">
        <div class="flex items-center">
          <div class="w-1 hx-16 bg-[var(--safe-primary)] mr-2 rounded-sm"></div>
          <span class="fs-subtitle font-medium">{{ $t('training.pages_training_trainingdetail.resource_7a104738') }}</span>
        </div>
        <div class="grid gap-3 mt-4 sm:grid-cols-2 lg:grid-cols-3">
          <StatCard :label="$t('training.pages_training_trainingdetail.replicas_473ff8e9')" :value="totalReplica" :icon="DataLine" />
          <StatCard label="CPU" :value="detailData?.resources?.[0]?.cpu ?? '-'" :icon="Cpu" />
          <StatCard label="GPU" :value="detailData?.resources?.[0]?.gpu ?? '-'" :icon="Monitor" />
          <StatCard :label="$t('training.pages_training_trainingdetail.memory_89c8a285')" :value="detailData?.resources?.[0]?.memory ?? '-'" :icon="Box" />
          <StatCard
            :label="$t('training.pages_training_trainingdetail.ephemeral_storage_666e7705')"
            :value="detailData?.resources?.[0]?.ephemeralStorage ?? '-'"
            :icon="Collection"
          />
          <StatCard
            :label="$t('training.pages_training_trainingdetail.ib_shca_4888c254')"
            :value="detailData?.rdma?.resourceNames?.join(', ') || 'TCP only'"
            :icon="Connection"
          />
        </div>
      </el-card>
    </el-tab-pane>
    <el-tab-pane :label="$t('training.pages_training_trainingdetail.pods_b3ade5b9')" name="pods">
      <WorkloadPodsTable
        :pods="detailData?.pods"
        :workload-phase="detailData?.phase"
        :refresh-loading="detailLoading"
        :show-ssh="true"
        :disable-ssh="!canWrite"
        @open-log="openLog"
        @open-ssh="openSsh"
        @refresh="refreshPods"
      />
    </el-tab-pane>
    <el-tab-pane :label="$t('training.pages_training_trainingdetail.timeline_018514a3')" name="timeline">
      <WorkloadTimeline :conditions="detailData?.conditions" />
    </el-tab-pane>
    <el-tab-pane :label="$t('training.pages_training_trainingdetail.logs_126dd3b7')" name="logs" lazy v-if="userStore.envs?.enableLog">
      <div
        class="training-log-diagnosis-layout"
        :class="{ 'training-log-diagnosis-layout--with-fault': diagnosisHasFault }"
      >
        <div class="training-log-diagnosis-layout__logs">
          <LogTerminal
            ref="logTerminalRef"
            :wlid="workloadId"
            :dispatchCount="detailData?.dispatchCount"
            :nodes="detailData?.nodes"
            :ranks="detailData?.ranks"
            :failedNodes="detailData?.failedNodes"
            :isDownload="userStore.envs?.enableLogDownload"
            :progress="trainingProgress"
            narrow-node-panel
          />
        </div>
        <TrainingFaultTimeline
          v-if="diagnosisHasFault && trainingDiagnosis"
          :diagnosis="trainingDiagnosis"
          @locate-log="locateTrainingLog"
        />
      </div>
    </el-tab-pane>
    <el-tab-pane :label="$t('native_zh.cd723948ec')" name="Grafana" lazy>
      <WorkloadNodeGrafanaPanel
        :expected-workload-id="workloadId"
        :workload="detailData"
        subject-label="训练任务"
        telemetry-description="展示所选训练节点的整机 HCU、CPU 与系统内存遥测，不代表当前任务独占资源；共享节点上的其他任务和未分配 HCU 也可能包含在内。"
      />
    </el-tab-pane>
    <el-tab-pane :label="$t('training.pages_training_trainingdetail.tensorboard_6418b24f')" name="TensorBoard" lazy>
      <el-card class="mt-2 safe-card" shadow="never">
        <div class="flex flex-wrap items-center gap-3 mb-3">
          <span class="font-medium">{{ $t('training.pages_training_trainingdetail.tensorboard_6418b24f') }}</span>
          <el-tag :type="tensorBoardTagType">{{ tensorBoardStatus?.phase ?? 'Loading' }}</el-tag>
          <el-button size="small" :loading="tensorBoardLoading" @click="ensureTensorBoard"> {{ $t('native_zh.38108eaa1d') }} </el-button>
        </div>
        <el-alert
          v-if="tensorBoardStatus?.message"
          class="mb-3"
          :type="tensorBoardStatus.phase === 'Unavailable' ? 'error' : 'info'"
          :closable="false"
          :title="tensorBoardStatus.message"
        />
        <div
          v-if="tensorBoardStatus?.enabled || tensorBoardStatus?.canUpdateTensorBoard"
          class="tensorboard-config mb-4"
        >
          <el-input
            v-model="tensorBoardLogDir"
            placeholder="/workspace/output/tensorboard"
            :disabled="!tensorBoardStatus?.canUpdateTensorBoard || tensorBoardLoading"
          />
          <span class="text-sm text-gray-500"
            >{{ $t('training.pages_training_trainingdetail.tensorboard_5737c461') }}</span
          >
        </div>
        <iframe
          v-if="tensorBoardStatus?.viewerAvailable && tensorBoardIframeUrl"
          class="tensorboard-iframe"
          :src="tensorBoardIframeUrl"
          :title="$t('training.pages_training_trainingdetail.tensorboard_6418b24f')"
          sandbox="allow-scripts allow-same-origin allow-downloads"
          referrerpolicy="no-referrer"
        />
        <el-empty v-else :description="tensorBoardEmptyReason" />
      </el-card>
    </el-tab-pane>
  </el-tabs>
  <LogsDialog v-model:visible="logVisible" :wlid="workloadId" :podid="curPodId || ''" />
  <AddDialog
    v-model:visible="addVisible"
    :wlid="workloadId"
    :action="addAction"
    :limited-edit="limitedEdit"
    @success="addAction === 'Edit' ? getDetail() : router.push('/training')"
  />
  <SshConfigDialog
    v-model:visible="sshVisible"
    :wlid="workloadId"
    :podid="curPodId || ''"
    :ssh-command="curSshCommand"
  />
</template>
<script lang="ts" setup>import { uiText as localizeUiText } from '@/i18n/locale'

import { onBeforeUnmount, onMounted, ref, computed, watch } from 'vue'
import { useRouter } from 'vue-router'
import { ElMessage } from 'element-plus'
import { type PriorityValue, PRIORITY_LABEL_MAP } from '@/services'
import { Cpu, Monitor, Collection, Connection, Box, DataLine } from '@element-plus/icons-vue'
import LogsDialog from '@/components/Workload/LogsDialog.vue'
import SshConfigDialog from '@/components/Workload/SshConfigDialog.vue'
import AddDialog from './Components/AddDialog.vue'
import LogTerminal from '@/components/Workload/LogTerminal.vue'
import TrainingFaultTimeline from '@/components/Workload/TrainingFaultTimeline.vue'
import StatCard from '@/components/Base/StatCard.vue'
import WorkloadNodeGrafanaPanel from '@/components/Workload/WorkloadNodeGrafanaPanel.vue'
import WorkloadHeader from '@/components/Workload/WorkloadHeader.vue'
import WorkloadPodsTable from '@/components/Workload/WorkloadPodsTable.vue'
import WorkloadTimeline from '@/components/Workload/WorkloadTimeline.vue'
import WorkloadNotificationCard from '@/components/Workload/WorkloadNotificationCard.vue'
import { decodeFromBase64String } from '@/utils'
import { useUserStore } from '@/stores/user'
import { useWorkloadDetail } from '@/composables/useWorkloadDetail'
import { usePodActions } from '@/composables/usePodActions'
import { useWorkloadWriteGuard } from '@/composables/useWorkloadWriteGuard'
import { isTerminalWorkloadPhase } from '@/components/Workload/workloadNodeGrafana'
import {
  createTensorBoardViewerGrant,
  getTrainingDiagnosis,
  getTensorBoardStatus,
  updateTensorBoard,
} from '@/services/workload'
import type {
  TensorBoardStatus,
  TrainingAnalysisEvent,
  TrainingDiagnosisResponse,
  TrainingProgress,
} from '@/services/workload/type'

interface WorkloadResource {
  replica?: number
  cpu?: string
  gpu?: string
  memory?: string
  ephemeralStorage?: string
}

const router = useRouter()
const userStore = useUserStore()

const { workloadId, detailData, detailLoading, getDetail, onDelete, onStop } = useWorkloadDetail({
  redirectPath: '/training',
  extractFailedNodes: true,
})

const { curPodId, curSshCommand, logVisible, sshVisible, openLog, openSsh } = usePodActions()

const { canWrite } = useWorkloadWriteGuard()

const activeTab = ref('overview')
const addVisible = ref(false)
const addAction = ref<'Clone' | 'Edit'>('Clone')
const entryPointExpanded = ref(false)
const envExpanded = ref(false)
let detailPollTimer: ReturnType<typeof setTimeout> | undefined
let detailRefreshPromise: Promise<boolean> | null = null
const tensorBoardStatus = ref<TensorBoardStatus>()
const tensorBoardLogDir = ref('')
const tensorBoardLoading = ref(false)
const tensorBoardIframeUrl = ref('')
let tensorBoardPollTimer: ReturnType<typeof setTimeout> | undefined
let tensorBoardGrantRefreshAt = 0
let tensorBoardRequestGeneration = 0
const trainingDiagnosis = ref<TrainingDiagnosisResponse>()
const trainingProgress = ref<TrainingProgress>()
const logTerminalRef = ref<{
  focusFault: (fault: { dispatch?: string; node?: string; time: string }) => void
}>()
let diagnosisPollTimer: ReturnType<typeof setTimeout> | undefined
let diagnosisRequestGeneration = 0

const diagnosisHasFault = computed(() => trainingDiagnosis.value?.hasFault === true)

const clearDiagnosisPoll = () => {
  if (diagnosisPollTimer) clearTimeout(diagnosisPollTimer)
  diagnosisPollTimer = undefined
}

const scheduleDiagnosisPoll = () => {
  clearDiagnosisPoll()
  if (activeTab.value !== 'logs') return
  diagnosisPollTimer = setTimeout(() => loadTrainingDiagnosis(), 5_000)
}

const loadTrainingDiagnosis = async () => {
  const id = workloadId.value
  const generation = ++diagnosisRequestGeneration
  try {
    const diagnosis = await getTrainingDiagnosis(id)
    if (generation !== diagnosisRequestGeneration || id !== workloadId.value) return
    trainingDiagnosis.value = diagnosis
    trainingProgress.value = diagnosis.sources?.trainingAnalysis?.available
      ? diagnosis.progress
      : undefined
  } catch {
    // Keep the last complete snapshot. A transient source/API failure must not
    // collapse an already-visible incident timeline.
    trainingProgress.value = undefined
  } finally {
    if (generation === diagnosisRequestGeneration) scheduleDiagnosisPoll()
  }
}

const locateTrainingLog = (event: TrainingAnalysisEvent) => {
  logTerminalRef.value?.focusFault({
    dispatch: event.dispatch,
    node: event.node,
    time: event.firstSeen,
  })
}

const tensorBoardTagType = computed(() => {
  if (tensorBoardStatus.value?.phase === 'Ready') return 'success'
  if (tensorBoardStatus.value?.phase === 'Unavailable') return 'danger'
  if (tensorBoardStatus.value?.phase === 'Stopped' || tensorBoardStatus.value?.phase === 'Revoking')
    return 'warning'
  return 'info'
})

const tensorBoardEmptyReason = computed(() => {
  const phase = tensorBoardStatus.value?.phase
  if (!phase) return '正在获取 TensorBoard 状态'
  if (phase === 'Disabled') return '当前任务未启用 TensorBoard'
  if (phase === 'WaitingForDispatch') return '等待训练启动；训练开始后请点击刷新'
  if (phase === 'Idle') return 'TensorBoard 尚未启动；确认目录后点击刷新'
  if (phase === 'Starting') return 'TensorBoard 正在启动'
  if (phase === 'Revoking') return 'TensorBoard 正在停止并清理'
  if (phase === 'Stopped') return '训练已经结束，TensorBoard 已停止'
  return tensorBoardStatus.value?.message || 'TensorBoard 暂不可用'
})

const clearTensorBoardPoll = () => {
  if (tensorBoardPollTimer) clearTimeout(tensorBoardPollTimer)
  tensorBoardPollTimer = undefined
}

const scheduleTensorBoardPoll = () => {
  clearTensorBoardPoll()
  if (activeTab.value !== 'TensorBoard' || tensorBoardStatus.value?.phase === 'Stopped') return
  tensorBoardPollTimer = setTimeout(() => loadTensorBoardStatus(false), 10_000)
}

const loadTensorBoardStatus = async (forceViewer = false) => {
  const id = workloadId.value
  const generation = ++tensorBoardRequestGeneration
  tensorBoardLoading.value = true
  try {
    let status: TensorBoardStatus
    try {
      status = await getTensorBoardStatus(id)
    } catch {
      if (forceViewer) ElMessage.error(localizeUiText("获取 TensorBoard 状态失败"))
      return
    }
    if (generation !== tensorBoardRequestGeneration || id !== workloadId.value) return
    tensorBoardStatus.value = status
    if (!tensorBoardLogDir.value || forceViewer) tensorBoardLogDir.value = status.logDir ?? ''
    if (
      status.viewerAvailable &&
      activeTab.value === 'TensorBoard' &&
      (forceViewer || !tensorBoardIframeUrl.value || Date.now() >= tensorBoardGrantRefreshAt)
    ) {
      try {
        const grant = await createTensorBoardViewerGrant(id)
        if (generation !== tensorBoardRequestGeneration || id !== workloadId.value) return
        tensorBoardIframeUrl.value = grant.bootstrapUrl
        tensorBoardGrantRefreshAt = Date.now() + 14 * 60_000
      } catch {
        tensorBoardIframeUrl.value = ''
        if (forceViewer) ElMessage.error(localizeUiText("获取 TensorBoard 访问授权失败"))
      }
    }
    if (!status.viewerAvailable) tensorBoardIframeUrl.value = ''
  } finally {
    if (generation === tensorBoardRequestGeneration) {
      tensorBoardLoading.value = false
      scheduleTensorBoardPoll()
    }
  }
}

const ensureTensorBoard = async () => {
  if (detailData.value?.phase !== 'Running') {
    await loadTensorBoardStatus(false)
    ElMessage.info(localizeUiText("训练容器尚未运行，TensorBoard 保持关闭；训练开始后请再次点击刷新"))
    return
  }
  const logDir = tensorBoardLogDir.value.trim()
  if (!logDir || !logDir.startsWith('/')) {
    ElMessage.warning(localizeUiText("请输入共享存储中的绝对 Unix 日志目录"))
    return
  }
  tensorBoardLoading.value = true
  try {
    tensorBoardStatus.value = await updateTensorBoard(workloadId.value, {
      enabled: true,
      logDir,
      resourceVersion: tensorBoardStatus.value?.resourceVersion,
    })
    tensorBoardIframeUrl.value = ''
    ElMessage.success(localizeUiText("TensorBoard 启动请求已提交"))
    await loadTensorBoardStatus(true)
  } finally {
    tensorBoardLoading.value = false
  }
}

const editDisabled = computed(() => {
  const d = detailData.value
  if (!d) return true
  return !['Running', 'Pending'].includes(d.phase)
})

const limitedEdit = computed(() => {
  const d = detailData.value
  if (!d) return true
  const queuePosition = d.queuePosition ?? 0
  if (d.phase === 'Pending' && queuePosition > 0) return false
  return true
})

const onEdit = () => {
  addAction.value = 'Edit'
  addVisible.value = true
}

const onClone = () => {
  addAction.value = 'Clone'
  addVisible.value = true
}

const refreshPods = async () => {
  await getDetail()
  activeTab.value = 'pods'
}

const decodedEntryPoint = computed(() => {
  const d = detailData?.value as { entryPoints?: string[]; entryPoint?: string } | undefined
  const raw =
    (Array.isArray(d?.entryPoints) ? d?.entryPoints?.[0] : undefined) ?? d?.entryPoint ?? ''
  if (!raw) return ''
  return decodeFromBase64String(raw)
})

const truncatedEntryPoint = computed(() => {
  if (!decodedEntryPoint.value) return ''
  return decodedEntryPoint.value.slice(0, 50)
})

const firstEnvKey = computed(() => {
  if (!detailData?.value.env) return ''
  return Object.keys(detailData.value.env)[0] || ''
})
const firstEnvValue = computed(() => {
  if (!detailData?.value.env) return ''
  const key = Object.keys(detailData.value.env)[0]
  return key ? detailData.value.env[key] : ''
})

const goDetail = (id: string) => {
  router.push({ path: '/training/detail', query: { id } })
}

const totalReplica = computed(() => {
  if (!detailData.value?.resources || !Array.isArray(detailData.value.resources)) {
    return '-'
  }
  const sum = detailData.value.resources.reduce((acc: number, resource: WorkloadResource) => {
    return acc + (resource?.replica ?? 0)
  }, 0)
  return sum || '-'
})

const isCurrentDetail = computed(
  () => !!detailData.value && detailData.value.workloadId === workloadId.value,
)

const clearDetailPoll = () => {
  if (detailPollTimer) clearTimeout(detailPollTimer)
  detailPollTimer = undefined
}

const refreshLatestDetail = () => {
  if (!detailRefreshPromise) {
    detailRefreshPromise = getDetail().finally(() => {
      detailRefreshPromise = null
    })
  }
  return detailRefreshPromise
}

const scheduleDetailPoll = () => {
  clearDetailPoll()
  if (!isCurrentDetail.value || isTerminalWorkloadPhase(detailData.value?.phase)) return
  detailPollTimer = setTimeout(async () => {
    try {
      await refreshLatestDetail()
    } catch {
      // A transient detail request failure must not permanently stop future polling.
    } finally {
      scheduleDetailPoll()
    }
  }, 30_000)
}

watch(
  () => workloadId.value,
  () => {
    clearDetailPoll()
    tensorBoardRequestGeneration++
    tensorBoardStatus.value = undefined
    tensorBoardLogDir.value = ''
    tensorBoardIframeUrl.value = ''
    tensorBoardGrantRefreshAt = 0
    clearTensorBoardPoll()
    diagnosisRequestGeneration++
    trainingDiagnosis.value = undefined
    trainingProgress.value = undefined
    clearDiagnosisPoll()
  },
  { immediate: true },
)

watch(activeTab, (tab) => {
  if (tab === 'TensorBoard') loadTensorBoardStatus(true)
  else clearTensorBoardPoll()

  if (tab === 'logs') loadTrainingDiagnosis()
  else clearDiagnosisPoll()
})

watch(
  () => [detailData.value?.workloadId, detailData.value?.phase] as const,
  ([detailId]) => {
    if (detailId !== workloadId.value) return
    scheduleDetailPoll()
  },
)

onMounted(() => {
  userStore.fetchEnvs()
})

onBeforeUnmount(() => {
  clearDetailPoll()
  clearTensorBoardPoll()
  clearDiagnosisPoll()
  tensorBoardRequestGeneration++
  diagnosisRequestGeneration++
})
</script>
<style scoped>
.pulse-scale {
  animation: pulse-scale 1.4s ease-in-out infinite;
}
@keyframes pulse-scale {
  0%,
  100% {
    transform: scale(1);
  }
  50% {
    transform: scale(1.2);
  }
}
.el-descriptions__body {
  background-color: none !important;
}
.tensorboard-config {
  display: grid;
  grid-template-columns: minmax(260px, 1fr) auto auto;
  gap: 12px;
}
.tensorboard-iframe {
  width: 100%;
  height: 1050px;
  border: 0;
  border-radius: 6px;
  background: #fff;
}
.training-log-diagnosis-layout {
  min-width: 0;
}

.training-log-diagnosis-layout--with-fault {
  display: grid;
  grid-template-columns: minmax(0, 4fr) minmax(300px, 1fr);
  align-items: stretch;
  gap: 12px;
}
.training-log-diagnosis-layout__logs {
  min-width: 0;
}
@media (max-width: 768px) {
  .tensorboard-config {
    grid-template-columns: 1fr;
  }
}
</style>
