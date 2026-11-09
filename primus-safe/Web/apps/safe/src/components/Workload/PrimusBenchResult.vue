<template>
  <el-card v-if="isPrimusBench" class="mt-2 safe-card" shadow="never">
    <div class="flex items-center justify-between">
      <span class="fs-subtitle font-medium">PrimusBench result</span>
      <el-tag v-if="overallLabel" :type="statusTag(overallStatus)">{{ overallLabel }}</el-tag>
    </div>

    <el-alert
      v-if="fatalError"
      class="mt-3"
      type="error"
      :closable="false"
      :title="fatalError"
    />
    <el-alert
      v-else-if="!reportState || reportState.state === 'pending'"
      class="mt-3"
      type="info"
      :closable="false"
      title="报告生成中"
    />

    <template v-if="reportState?.state === 'ready' && reportState.report">
      <el-descriptions class="mt-4" :column="2" border>
        <el-descriptions-item label="完成时间">
          {{ formatTimeStr(reportState.report.finishedAt, TIME_ZONE) || '无' }}
        </el-descriptions-item>
        <el-descriptions-item label="Trust">{{ reportState.report.trust }}</el-descriptions-item>
        <el-descriptions-item label="report.json 路径" :span="2">
          <code class="break-all">{{ reportState.report.reportPath }}</code>
        </el-descriptions-item>
      </el-descriptions>
      <el-alert
        v-if="reportState.report.trust !== 'verified'"
        class="mt-3"
        type="warning"
        :closable="false"
        title="以下状态来自报告声明，尚未通过平台签名验证，因此使用中性样式展示。"
      />
    </template>

    <template v-else-if="reportState?.state === 'legacy'">
      <el-alert class="mt-3" type="warning" :closable="false" title="历史任务仅有旧版结果指针，不能安全读取结构化报告。" />
      <el-descriptions class="mt-3" :column="2" border>
        <el-descriptions-item label="状态">{{ legacyValue('status') || 'UNKNOWN' }}</el-descriptions-item>
        <el-descriptions-item label="Trust">{{ legacyValue('trust') || 'legacy-complete' }}</el-descriptions-item>
        <el-descriptions-item label="report.json 路径" :span="2">
          <code class="break-all">{{ legacyValue('reportPath') || '无' }}</code>
        </el-descriptions-item>
      </el-descriptions>
    </template>

    <el-alert
      v-else-if="reportState?.state === 'missing'"
      class="mt-3"
      type="error"
      :closable="false"
      title="任务已结束，但本次执行没有生成可验证的 report.json。"
    />

    <el-card v-if="showModelConfig" class="mt-4" shadow="never">
      <template #header><b>Model 用户提交配置</b></template>
      <el-descriptions :column="2" border>
        <el-descriptions-item label="模型 Case">{{ envValue('MODEL_CASE') }}</el-descriptions-item>
        <el-descriptions-item label="Dataset 路径">{{ envValue('MODEL_DATASET_PATH') }}</el-descriptions-item>
        <el-descriptions-item label="Tokenizer 路径">{{ envValue('MODEL_TOKENIZER_PATH') }}</el-descriptions-item>
        <el-descriptions-item label="Checkpoint 路径">{{ envValue('MODEL_CHECKPOINT_PATH') }}</el-descriptions-item>
        <el-descriptions-item label="是否 Load">{{ boolValue('MODEL_ENABLE_CHECKPOINT') }}</el-descriptions-item>
        <el-descriptions-item label="是否 Save">{{ boolValue('MODEL_ENABLE_SAVE') }}</el-descriptions-item>
      </el-descriptions>
    </el-card>

    <div v-if="suiteCards.length" class="suite-grid mt-4">
      <el-card v-for="suite in suiteCards" :key="suite.name" shadow="never">
        <el-collapse class="suite-collapse">
        <el-collapse-item :name="suite.name">
          <template #title>
            <div class="flex w-full items-center justify-between pr-4">
              <b>{{ suite.name }}</b>
              <el-tag :type="statusTag(suite.status)">{{ displayStatus(suite.status) }}</el-tag>
            </div>
          </template>
          <div v-if="suite.status === 'NOT_PRODUCED'" class="text-gray-500">未生成结果</div>
          <el-collapse v-else-if="suite.name !== 'model'">
            <el-collapse-item
              v-for="node in suite.nodes"
              :key="`${suite.name}-${node.nodeRank}`"
              :title="`${node.nodeName || `rank-${node.nodeRank}`} · ${displayStatus(node.status)}`"
            >
              <div v-if="node.error" class="mb-2 text-red-500">{{ node.error }}</div>
              <div v-for="(check, ci) in node.results" :key="`${node.nodeRank}-${ci}`" class="check-result">
                <div class="flex items-center justify-between">
                  <b>{{ check.name }}</b>
                  <el-tag size="small" :type="statusTag(check.status)">{{ displayStatus(check.status) }}</el-tag>
                </div>
                <div v-if="check.summary" class="mt-1">{{ measurementSummary(check) }}</div>
                <div v-if="check.metrics && Object.keys(check.metrics).length" class="mt-1 metric-list">
                  <span v-for="(value, key) in check.metrics" :key="String(key)">{{ measurementLabel(String(key)) }}：{{ measurementValue(String(key), value) }}</span>
                </div>
                <div class="mt-1"><b>日志路径：</b><code class="break-all">{{ check.logPath || '无' }}</code></div>
              </div>
            </el-collapse-item>
          </el-collapse>
          <el-collapse v-else-if="suite.modelGroups.length">
            <el-collapse-item v-for="group in suite.modelGroups" :key="`${suite.name}-${String(group.groupId || group.id)}`" :title="modelGroupTitle(group)">
              <div v-if="group.error" class="mb-2 text-red-500">{{ group.error }}</div>
              <div v-if="modelGroupTflops(group) !== null" class="mb-2 metric-list">
                <span><b>TFLOPS：</b>{{ metricValue(modelGroupTflops(group)) }}</span>
              </div>
              <div v-if="group.nodeResults?.length" class="model-node-results">
                <div v-for="node in group.nodeResults" :key="`${group.groupId || group.id}-${node.nodeRank}`" class="model-node-result">
                  <div class="mb-2 font-medium">{{ node.nodeName || `rank-${node.nodeRank}` }} · {{ displayStatus(node.status) }}</div>
                  <div v-if="node.error" class="mb-2 text-red-500">{{ node.error }}</div>
                  <div v-for="check in node.results" :key="`${node.nodeRank}-${check.name}`" class="check-result">
                    <div class="flex items-center justify-between"><b>{{ check.name }}</b><el-tag size="small" :type="statusTag(check.status)">{{ displayStatus(check.status) }}</el-tag></div>
                    <div v-if="check.summary" class="mt-1">{{ measurementSummary(check) }}</div>
                    <div v-if="check.metrics && Object.keys(check.metrics).length" class="mt-1 metric-list"><span v-for="(value, key) in check.metrics" :key="String(key)">{{ measurementLabel(String(key)) }}：{{ measurementValue(String(key), value) }}</span></div>
                    <div class="mt-1"><b>日志路径：</b><code class="break-all">{{ check.logPath || '无' }}</code></div>
                  </div>
                </div>
              </div>
              <div v-else class="text-gray-500">未生成节点明细</div>
            </el-collapse-item>
          </el-collapse>
          <div v-else class="text-gray-500">未生成结果</div>
          </el-collapse-item>
        </el-collapse>
      </el-card>
    </div>
  </el-card>
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount, ref, watch } from 'vue'
import { modelSuiteStatus, normalizeStatus, worst } from './primusBenchStatus'
import { mergeStageMeasurements, measurementLabel, measurementValue, measurementSummary } from './primusBenchMeasurements'
import { getPrimusBenchReport } from '@/services'
import { formatTimeStr } from '@/utils'
import type {
  PrimusBenchCheckResult,
  PrimusBenchNodeResult,
  PrimusBenchModelGroupResult,
  PrimusBenchReportResponse,
  PrimusBenchResultSuite,
} from '@/services/opsjobs/type'

const props = defineProps<{ jobId: string; detail: any }>()
const TIME_ZONE = 'Asia/Shanghai'
const ORDER: PrimusBenchResultSuite[] = ['health', 'compute', 'network', 'storage', 'model', 'stress']
const reportState = ref<PrimusBenchReportResponse | null>(null)
const fatalError = ref('')
let timer: ReturnType<typeof setTimeout> | undefined
let controller: AbortController | undefined
let generation = 0
let failures = 0

const isPrimusBench = computed(() => Boolean(props.detail?.env?.PRIMUSBENCH_SUITES))
const isTrusted = computed(() => reportState.value?.state === 'ready' && reportState.value.report?.trust === 'verified')
const terminal = computed(() => ['Succeeded', 'Failed'].includes(props.detail?.phase))

const clearPending = () => {
  if (timer) clearTimeout(timer)
  timer = undefined
  controller?.abort()
  controller = undefined
}

const schedule = (base = 5_000) => {
  if (!isPrimusBench.value || fatalError.value) return
  const jitter = 0.9 + Math.random() * 0.2
  timer = setTimeout(() => void loadReport(), Math.round(base * jitter))
}

const loadReport = async () => {
  const jobId = props.jobId
  if (!jobId || !isPrimusBench.value || controller) return
  const requestGeneration = generation
  controller = new AbortController()
  try {
    const response = await getPrimusBenchReport(jobId, controller.signal)
    if (requestGeneration !== generation || jobId !== props.jobId) return
    reportState.value = response
    failures = 0
    if (response.state === 'pending') schedule(5_000)
  } catch (error: any) {
    if (requestGeneration !== generation || error?.name === 'CanceledError' || error?.name === 'AbortError') return
    const status = Number(error?.response?.status || 0)
    if (status === 0 || status >= 500) {
      failures += 1
      schedule(Math.min(30_000, 5_000 * 2 ** Math.min(failures, 3)))
    } else {
      fatalError.value = error?.response?.data?.errorMessage || `报告接口返回 ${status}`
    }
  } finally {
    controller = undefined
  }
}

watch(
  () => [props.jobId, isPrimusBench.value],
  () => {
    generation += 1
    clearPending()
    reportState.value = null
    fatalError.value = ''
    failures = 0
    if (props.jobId && isPrimusBench.value) void loadReport()
  },
  { immediate: true },
)

onBeforeUnmount(() => {
  generation += 1
  clearPending()
})

const suiteCards = computed(() => {
  const state = reportState.value
  const report = state?.report
  if (!report) return []
  const requested = new Set<PrimusBenchResultSuite>(state!.requestedSuites)
  if (state!.stressRequested) requested.add('stress')
  for (const node of report.nodes || []) {
    for (const result of node.results) requested.add(result.suite)
  }
  return ORDER.filter((suite) => requested.has(suite)).map((name) => {
    const nodes: PrimusBenchNodeResult[] = (report.nodes || []).map((node) => ({
      ...node,
      results: node.results.filter((result) => result.suite === name),
    })).filter((node) => node.results.length > 0 || Boolean(node.error))
    const suiteNodes = mergeStageMeasurements(nodes, report.stages || [], name)
    const modelGroups = name === 'model' ? (report.model?.groups || []) : []
    const statuses = suiteNodes.flatMap((node) => node.results.map((result) => result.status))
    const status = name === 'model'
      ? modelSuiteStatus(report.model?.status, modelGroups, statuses)
      : (state!.state === 'missing' || (terminal.value && statuses.length === 0)
        ? 'NOT_PRODUCED' : worst(statuses))
    return { name, nodes: suiteNodes, modelGroups, status }
  })
})

const overallStatus = computed(() => {
  if (reportState.value?.state === 'missing') return 'NOT_PRODUCED'
  if (reportState.value?.state === 'ready') return normalizeStatus(reportState.value.report?.status)
  if (reportState.value?.state === 'legacy') return normalizeStatus(String(reportState.value.legacyOutput?.status || ''))
  return 'PENDING'
})
const overallLabel = computed(() => {
  if (!reportState.value) return ''
  const status = displayStatus(overallStatus.value)
  return reportState.value.state === 'ready' && !isTrusted.value ? `报告声明：${status}（未验证）` : status
})

const displayStatus = (status?: string) => normalizeStatus(status)
const statusTag = (status?: string) => {
  const normalized = normalizeStatus(status)
  if (reportState.value?.state === 'ready' && !isTrusted.value) return 'info'
  if (normalized === 'SUCCESS') return 'success'
  if (normalized === 'FAILED' || normalized === 'NOT_PRODUCED') return 'danger'
  if (normalized === 'WARNING' || normalized === 'UNRATED') return 'warning'
  return 'info'
}

const showModelConfig = computed(() => reportState.value?.requestedSuites.includes('model') || Boolean(props.detail?.env?.MODEL_CASE))
const envValue = (name: string) => String(props.detail?.env?.[name] || '无')
const boolValue = (name: string) => {
  const value = String(props.detail?.env?.[name] ?? '').trim().toLowerCase()
  if (['true', '1', 'yes', 'on'].includes(value)) return '是'
  if (['false', '0', 'no', 'off'].includes(value)) return '否'
  return '无'
}
const legacyValue = (name: string) => String(reportState.value?.legacyOutput?.[name] || '')
const metricValue = (value: unknown) => typeof value === 'string' ? value : JSON.stringify(value)
const modelGroupTflops = (group: PrimusBenchModelGroupResult) => {
  const direct = [group.tflops, group.throughput].find((value) => typeof value === 'number')
  if (direct !== undefined) return direct
  for (const node of group.nodeResults || []) {
    for (const check of node.results) {
      const metrics = check.metrics || {}
      const key = Object.keys(metrics).find((name) => /tflops/i.test(name))
      if (key && typeof metrics[key] === 'number') return metrics[key]
    }
  }
  return null
}
const modelGroupTitle = (group: PrimusBenchModelGroupResult) => {
  const id = group.groupId || group.id || 'model-group'
  const nodes = group.actualNodes?.length || group.nodes?.length || group.nodeCount || 0
  const tflops = modelGroupTflops(group)
  return `${id} · ${displayStatus(group.status)} · ${nodes} 节点${tflops === null ? '' : ` · ${metricValue(tflops)} TFLOPS`}`
}
</script>

<style scoped>
.suite-grid { display: grid; gap: 12px; grid-template-columns: repeat(auto-fit, minmax(360px, 1fr)); }
.suite-collapse { width: 100%; }
.check-result { padding: 10px 0; border-bottom: 1px solid var(--el-border-color-lighter); }
.check-result:last-child { border-bottom: 0; }
.metric-list { display: flex; flex-wrap: wrap; gap: 6px 14px; color: var(--el-text-color-secondary); font-size: 12px; }
.model-node-result + .model-node-result { margin-top: 12px; padding-top: 12px; border-top: 1px solid var(--el-border-color-lighter); }
</style>
