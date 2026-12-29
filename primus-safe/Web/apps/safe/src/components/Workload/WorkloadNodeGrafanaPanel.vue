<template>
  <el-card class="mt-2 safe-card" shadow="never">
    <div class="flex flex-wrap items-center gap-3 mb-3">
      <span class="font-medium">{{ $t('native_zh.67c022795d') }}</span>
      <template v-if="grafanaNodes.length">
        <el-select-v2
          v-model="pendingGrafanaNodes"
          class="grafana-node-select"
          :options="grafanaNodeOptions"
          multiple
          filterable
          clearable
          collapse-tags
          :max-collapse-tags="3"
          :placeholder="$t('native_zh.465644bcb5')"
          @change="onPendingGrafanaNodesChange"
        />
        <el-button @click="selectAllGrafanaNodes">{{ $t('common.components_workload_workloadnodegrafanapanel.all_6a720856') }}</el-button>
        <el-button type="primary" :disabled="!canApplyGrafanaNodes" @click="applyGrafanaNodes"> {{ $t('native_zh.4562024dde') }} </el-button>
        <span class="text-sm text-gray-500"> {{ $t('native_zh.743aaf951e') }} {{ pendingGrafanaNodes.length }} {{ $t('native_zh.af061b41a5') }} {{ grafanaNodes.length }} {{ $t('native_zh.df2dd979aa') }} </span>
      </template>
      <span v-else class="text-sm text-gray-500">{{ $t('native_zh.e0adfcb8a0') }}</span>
    </div>
    <el-alert
      v-if="showGrafanaNodePressureWarning"
      class="mb-3"
      type="warning"
      :closable="false"
      :title="$t('common.components_workload_workloadnodegrafanapanel.8_hcu_grafana_prometheus_b5cdd7bb')"
    />
    <el-alert class="mb-3" type="info" :closable="false" :title="telemetryDescription" />
    <GrafanaIframe
      v-if="canShowGrafana"
      :path="GRAFANA_PATH"
      :orgId="1"
      :variables="{ node: appliedGrafanaNodeRegex }"
      :time="grafanaTime"
      kiosk
      refresh="30s"
      height="1050px"
      :cluster="workload?.clusterId"
    />
    <el-empty v-else :description="grafanaEmptyReason" />
  </el-card>
</template>

<script lang="ts" setup>import { uiText as localizeUiText } from '@/i18n/locale'

import { computed, ref, watch } from 'vue'
import { ElMessage } from 'element-plus'
import GrafanaIframe from '@/components/Base/GrafanaIframe.vue'
import { buildGrafanaIframeUrl } from '@/components/Base/grafanaIframeUrl'
import {
  buildExactNodeRegex,
  canonicalizeNodeSelection,
  isGrafanaUrlWithinSafeLimit,
  reconcileNodeSelection,
  sameNodeSelection,
  selectLatestDispatchNodes,
  shouldWarnForNodeCount,
  strictWorkloadTime,
} from './workloadNodeGrafana'

const GRAFANA_PATH = '/lens/grafana/d/training-node-resources/training-node-resources'

interface WorkloadGrafanaDetail {
  workloadId?: string
  nodes?: unknown
  clusterId?: string
  startTime?: string
  endTime?: string
  creationTime?: string
}

const props = withDefaults(
  defineProps<{
    expectedWorkloadId: string
    workload?: WorkloadGrafanaDetail | null
    subjectLabel?: string
    telemetryDescription?: string
  }>(),
  {
    workload: null,
    subjectLabel: '任务',
    telemetryDescription:
      '展示所选任务节点的整机 HCU、CPU 与系统内存遥测，不代表当前任务独占资源；共享节点上的其他任务和未分配 HCU 也可能包含在内。',
  },
)

const pendingGrafanaNodes = ref<string[]>([])
const appliedGrafanaNodes = ref<string[]>([])
let selectionWorkloadId = ''

const isCurrentDetail = computed(
  () => !!props.workload && props.workload.workloadId === props.expectedWorkloadId,
)
const grafanaNodes = computed(() =>
  isCurrentDetail.value ? selectLatestDispatchNodes(props.workload?.nodes) : [],
)
const grafanaNodeOptions = computed(() =>
  grafanaNodes.value.map((node) => ({ label: node, value: node })),
)
const grafanaTime = computed<[Date, Date | 'now'] | null>(() => {
  if (!isCurrentDetail.value) return null
  return strictWorkloadTime(
    props.workload?.startTime,
    props.workload?.endTime,
    props.workload?.creationTime,
  )
})
const canShowGrafana = computed(
  () => isCurrentDetail.value && appliedGrafanaNodes.value.length > 0 && grafanaTime.value !== null,
)
const appliedGrafanaNodeRegex = computed(() => buildExactNodeRegex(appliedGrafanaNodes.value))
const canApplyGrafanaNodes = computed(
  () =>
    pendingGrafanaNodes.value.length > 0 &&
    !sameNodeSelection(pendingGrafanaNodes.value, appliedGrafanaNodes.value),
)
const showGrafanaNodePressureWarning = computed(() =>
  shouldWarnForNodeCount(Math.max(pendingGrafanaNodes.value.length, appliedGrafanaNodes.value.length)),
)
const grafanaEmptyReason = computed(() => {
  if (!isCurrentDetail.value) return `正在获取当前${props.subjectLabel}信息`
  if (!grafanaNodes.value.length) return `当前${props.subjectLabel}没有可用的调度节点，未加载 Grafana`
  return `${props.subjectLabel}时间范围无效，未加载 Grafana`
})

const buildCandidateGrafanaUrl = (nodes: string[]) =>
  buildGrafanaIframeUrl(
    {
      path: GRAFANA_PATH,
      orgId: 1,
      variables: { node: buildExactNodeRegex(nodes) },
      time: grafanaTime.value,
      refresh: '30s',
      kiosk: true,
      cluster: props.workload?.clusterId,
    },
    false,
  )

const isSafeGrafanaNodeSelection = (nodes: string[]) =>
  isGrafanaUrlWithinSafeLimit(buildCandidateGrafanaUrl(nodes))

const onPendingGrafanaNodesChange = (nodes: string[]) => {
  if (nodes.length || !grafanaNodes.value.length) return
  pendingGrafanaNodes.value = [grafanaNodes.value[0]]
  ElMessage.warning(localizeUiText("至少选择一个任务节点"))
}

const selectAllGrafanaNodes = () => {
  const allNodes = canonicalizeNodeSelection(grafanaNodes.value)
  if (!allNodes.length) return
  if (!isSafeGrafanaNodeSelection(allNodes)) {
    ElMessage.error(localizeUiText("任务节点过多，完整 Grafana 地址超过安全长度，请通过搜索分批选择"))
    return
  }
  pendingGrafanaNodes.value = allNodes
}

const applyGrafanaNodes = () => {
  const selected = reconcileNodeSelection(grafanaNodes.value, pendingGrafanaNodes.value)
  if (!selected.length) return
  if (!isSafeGrafanaNodeSelection(selected)) {
    ElMessage.error(localizeUiText("所选节点生成的 Grafana 地址超过安全长度，请减少节点后重试"))
    return
  }
  pendingGrafanaNodes.value = selected
  appliedGrafanaNodes.value = selected
}

watch(
  () => props.expectedWorkloadId,
  () => {
    selectionWorkloadId = ''
    pendingGrafanaNodes.value = []
    appliedGrafanaNodes.value = []
  },
  { immediate: true },
)

watch(
  () => [props.workload?.workloadId, grafanaNodes.value] as const,
  ([detailId, availableNodes]) => {
    if (detailId !== props.expectedWorkloadId) return
    if (selectionWorkloadId !== detailId) {
      selectionWorkloadId = detailId || ''
      const initialSelection = availableNodes.length ? [availableNodes[0]] : []
      pendingGrafanaNodes.value = initialSelection
      appliedGrafanaNodes.value = initialSelection
      return
    }

    const nextPending = reconcileNodeSelection(availableNodes, pendingGrafanaNodes.value)
    const nextApplied = reconcileNodeSelection(availableNodes, appliedGrafanaNodes.value)
    if (!sameNodeSelection(nextPending, pendingGrafanaNodes.value)) {
      pendingGrafanaNodes.value = nextPending
    }
    if (!sameNodeSelection(nextApplied, appliedGrafanaNodes.value)) {
      appliedGrafanaNodes.value = nextApplied
    }
  },
)
</script>

<style scoped>
.grafana-node-select {
  width: min(720px, 100%);
}
</style>
