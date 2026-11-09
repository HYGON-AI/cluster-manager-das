<template>
  <el-dialog
    :model-value="visible"
    :title="$t('preflight.pages_preflight_primusbenchdialog.create_hcu_primusbench_7081dbc7')"
    width="820"
    destroy-on-close
    :close-on-click-modal="false"
    @open="open"
    @close="emit('update:visible', false)"
  >
    <el-alert
      type="info"
      :closable="false"
      :title="$t('native_zh.35fd15491a')"
      class="mb-4"
    />
    <el-form ref="formRef" :model="form" :rules="rules" label-width="150px">
      <el-form-item :label="$t('preflight.pages_preflight_primusbenchdialog.name_709a2322')" prop="name">
        <div class="w-full">
          <el-input
            v-model.trim="form.name"
            :maxlength="PRIMUS_BENCH_NAME_MAX_LENGTH"
            show-word-limit
            :placeholder="$t('preflight.pages_preflight_primusbenchdialog.test_all_test_all_c1b70f1d')"
          />
          <div class="name-hint">{{ PRIMUS_BENCH_NAME_MESSAGE }}</div>
        </div>
      </el-form-item>
      <el-form-item :label="$t('preflight.pages_preflight_primusbenchdialog.nodes_9e325452')" prop="nodes">
        <el-select
          v-model="form.nodes"
          multiple
          filterable
          collapse-tags
          collapse-tags-tooltip
          :placeholder="$t('native_zh.d5439a3925')"
          class="w-full"
          :filter-method="nodeFilterMethod"
          @visible-change="nodeSelectVisibleChanged"
        >
          <template #header>
            <div class="node-select-header" @click.stop>
              <el-checkbox
                :model-value="nodeSelectionState.allSelected"
                :indeterminate="nodeSelectionState.indeterminate"
                :disabled="nodeSelectionState.disabled"
                @click.stop
                @change="toggleVisibleReadyNodes"
              > {{ $t('native_zh.73345c5df8') }}{{ filteredReadyNodes.length }}/{{ readyNodes.length }}）
              </el-checkbox>
            </div>
          </template>
          <el-option
            v-for="(node, index) in filteredNodes"
            :key="node.nodeId + '-' + index"
            :label="node.internalIP ? `${node.nodeId} (${node.internalIP})` : node.nodeId"
            :value="node.nodeId"
            :disabled="!node.available || node.occupied"
          >
            <span>{{ node.nodeId }}</span>
            <el-tag
              class="float-right"
              size="small"
              :type="node.available && !node.occupied ? 'success' : 'warning'"
            >
              {{ !node.available ? $uiText("Unavailable") : node.occupied ? $uiText("Occupied") : $uiText("Ready") }}
            </el-tag>
          </el-option>
        </el-select>
      </el-form-item>

      <el-form-item :label="$t('preflight.pages_preflight_primusbenchdialog.test_suites_04a8340b')" prop="suites">
        <div class="w-full">
          <el-checkbox-group v-model="form.suites" @change="suiteChanged">
            <el-checkbox v-for="item in suiteOptions" :key="item.value" :value="item.value">
              {{ item.label }}
            </el-checkbox>
          </el-checkbox-group>
          <div class="suite-hints">
            <div v-for="item in selectedHints" :key="item.value">
              <b>{{ item.label }}</b
              >：{{ item.hint }}
            </div>
          </div>
        </div>
      </el-form-item>

      <el-divider content-position="left">{{ $t('preflight.pages_preflight_primusbenchdialog.resources_per_node_ba53a777') }}</el-divider>
      <el-row :gutter="16">
        <el-col :span="12"
          ><el-form-item label="CPU" prop="cpu"
            ><el-input v-model="form.cpu" :placeholder="$t('native_zh.318cbcbbb2')" /></el-form-item
        ></el-col>
        <el-col :span="12"
          ><el-form-item label="HCU" prop="gpu"
            ><el-input v-model="form.gpu" :placeholder="$t('native_zh.8f37f436f5')" /></el-form-item
        ></el-col>
        <el-col :span="12"
          ><el-form-item :label="$t('preflight.pages_preflight_primusbenchdialog.memory_89c8a285')" prop="memory"
            ><el-input v-model="form.memory" :placeholder="$t('native_zh.54b6d12eda')"
              ><template #append>{{ $t('preflight.pages_preflight_primusbenchdialog.gi_20c7b482') }}</template></el-input
            ></el-form-item
          ></el-col
        >
        <el-col :span="12"
          ><el-form-item :label="$t('preflight.pages_preflight_primusbenchdialog.ephemeral_2e0924d2')" prop="ephemeralStorage"
            ><el-input v-model="form.ephemeralStorage" :placeholder="$t('native_zh.726a891030')"
              ><template #append>{{ $t('preflight.pages_preflight_primusbenchdialog.gi_20c7b482') }}</template></el-input
            ></el-form-item
          ></el-col
        >
      </el-row>

      <el-form-item :label="$t('preflight.pages_preflight_primusbenchdialog.stress_test_b8825a19')">
        <el-switch v-model="form.stressEnabled" />
        <el-input-number
          v-if="form.stressEnabled"
          v-model="form.stressMinutes"
          :min="1"
          :max="60"
          class="ml-3"
        />
        <span v-if="form.stressEnabled" class="ml-2 text-gray-500"
          >{{ $t('preflight.pages_preflight_primusbenchdialog.minutes_e3235e9b') }}</span
        >
      </el-form-item>

      <template v-if="modelSelected">
        <el-divider content-position="left">{{ $t('preflight.pages_preflight_primusbenchdialog.model_benchmark_3dc886c9') }}</el-divider>
        <template v-if="needsModelInputs">
          <el-form-item :label="$t('preflight.pages_preflight_primusbenchdialog.supported_model_f19ae225')" prop="modelCase">
            <el-select
              v-model="form.modelCase"
              filterable
              allow-create
              default-first-option
              class="w-full"
              placeholder="选择内置模型，或输入共享目录中的绝对 .sh 脚本路径"
            >
              <el-option-group
                v-for="group in modelGroups"
                :key="group.family"
                :label="group.family"
              >
                <el-option
                  v-for="item in group.cases"
                  :key="item.id"
                  :label="item.label || item.id"
                  :value="item.id"
                >
                  <span>{{ item.label || item.id }}</span>
                  <el-tag
                    class="float-right"
                    size="small"
                    :type="item.referenceAvailable ? 'success' : 'info'"
                  >
                    {{ item.referenceAvailable ? $uiText("BW1000 reference") : $uiText("actual only") }}
                  </el-tag>
                </el-option>
              </el-option-group>
            </el-select>
            <div class="text-gray-500 text-xs">内置项按 BW1000 阈值评级；自定义脚本成功时为 UNRATED。</div>
          </el-form-item>
          <el-card v-if="selectedModel" shadow="never" class="mb-4 model-detail">
            <template #header
              ><b>{{ selectedModel.label || selectedModel.id }}</b></template
            >
            <el-descriptions :column="3" size="small" border>
              <el-descriptions-item :label="$t('preflight.pages_preflight_primusbenchdialog.script_ee6d6afa')" :span="3">{{
                selectedModel.script
              }}</el-descriptions-item>
              <el-descriptions-item
                v-for="item in selectedDimensions"
                :key="item.key"
                :label="item.label"
              >
                {{ item.value ?? '-' }}
              </el-descriptions-item>
              <el-descriptions-item :label="$t('preflight.pages_preflight_primusbenchdialog.sampling_741d6c48')"
                >{{ $t('preflight.pages_preflight_primusbenchdialog.20_iterations_5_warmup_15_measured_524cd732') }}</el-descriptions-item
              >
              <el-descriptions-item :label="$t('preflight.pages_preflight_primusbenchdialog.reference_db1c7845')" :span="2">
                {{ selectedReferenceText }}
              </el-descriptions-item>
            </el-descriptions>
            <div class="mt-2 text-xs text-gray-500"> {{ $t('native_zh.b59b3fd715') }} </div>
          </el-card>
          <el-alert v-else-if="customScriptPath" type="info" :closable="false" class="mb-4">
            <template #title>自定义脚本：{{ customScriptPath }}</template>
            脚本必须位于当前工作空间已注册并挂载到任务 Pod 的共享目录中。
          </el-alert>
          <el-form-item label="模型镜像" prop="modelImage">
            <el-input v-model.trim="form.modelImage" placeholder="可选；留空使用默认 PrimusBench 镜像" />
            <div class="text-gray-500 text-xs">该镜像仅用于 model；缺少 bash、Python、torchrun 或训练依赖时直接 FAILED。</div>
          </el-form-item>
          <el-form-item :label="$t('preflight.pages_preflight_primusbenchdialog.dataset_path_e266d9ea')" prop="datasetPath"
            ><el-input v-model="form.datasetPath" :placeholder="$t('native_zh.12a6bcc949')"
          /></el-form-item>
          <el-form-item :label="$t('preflight.pages_preflight_primusbenchdialog.tokenizer_path_b1d3d9e8')" prop="tokenizerPath"
            ><el-input v-model="form.tokenizerPath" :placeholder="$t('native_zh.12a6bcc949')"
          /></el-form-item>
          <el-form-item :label="$t('preflight.pages_preflight_primusbenchdialog.checkpoint_path_e6f8f703')" prop="checkpointPath">
            <el-input v-model="form.checkpointPath" :placeholder="$t('native_zh.a9815e3ec7')" />
          </el-form-item>
          <el-form-item :label="$t('preflight.pages_preflight_primusbenchdialog.checkpoint_options_0090fa46')">
            <el-checkbox v-model="form.enableLoad">{{ $t('preflight.pages_preflight_primusbenchdialog.load_existing_checkpoint_5f33c457') }}</el-checkbox>
            <el-checkbox v-model="form.enableSave">{{ $t('preflight.pages_preflight_primusbenchdialog.save_to_separate_result_quota_0860d63e') }}</el-checkbox>
          </el-form-item>
          <el-form-item :label="$t('preflight.pages_preflight_primusbenchdialog.node_group_1792f9d1')">
            <el-select v-model="form.nodesPerGroup" class="w-full">
              <el-option
                v-for="size in PRIMUS_BENCH_NODE_GROUP_SIZES"
                :key="size"
                :label="size"
                :value="size"
              />
            </el-select>
          </el-form-item>
          <el-form-item v-if="form.nodesPerGroup !== 'all'" :label="$t('preflight.pages_preflight_primusbenchdialog.manual_groups_41a39ae1')">
            <el-input
              v-model="form.nodeGroupsText"
              type="textarea"
              :rows="4"
              resize="vertical"
              :placeholder="$t('native_zh.a4341e9d16')"
            />
          </el-form-item>
          <div class="node-group-preview">
            <div class="node-group-summary">
              <span>{{ $t('native_zh.02a8946caf') }}{{ modelNodeGroupPlan.completeGroupCount }}</span>
              <span>{{ $t('preflight.pages_preflight_primusbenchdialog.model_d4c24a1b') }}{{ modelNodeGroupPlan.skippedNodes.length }}</span>
              <span>{{ modelNodeGroupPlan.manual ? $uiText("手工分组") : $uiText("自动分组") }}</span>
            </div>
            <el-alert
              v-if="modelNodeGroupPlan.errors.length"
              type="error"
              :closable="false"
              class="mt-2"
            >
              <template #title>{{ $t('native_zh.24b7ff0766') }}</template>
              <ul class="node-group-errors">
                <li v-for="error in modelNodeGroupPlan.errors" :key="error">{{ error }}</li>
              </ul>
            </el-alert>
            <el-table
              v-if="modelNodeGroupPlan.previewGroups.length"
              :data="modelNodeGroupPlan.previewGroups"
              size="small"
              border
              class="mt-2"
            >
              <el-table-column prop="groupId" :label="$t('native_zh.726ff2fac5')" width="68" />
              <el-table-column :label="$t('native_zh.e840cd6f1e')" min-width="260"
                ><template #default="{ row }">{{ row.nodes.join(', ') }}</template></el-table-column
              >
              <el-table-column :label="$t('native_zh.c4fdaf4d2a')" width="86"
                ><template #default="{ row }">{{ row.nodes.length }}</template></el-table-column
              >
              <el-table-column :label="$t('preflight.pages_preflight_primusbenchdialog.world_size_d5ce14e6')" width="110"
                ><template #default="{ row }">{{ row.worldSize ?? '-' }}</template></el-table-column
              >
            </el-table>
            <div v-if="modelNodeGroupPlan.skippedNodes.length" class="node-group-skipped mt-2"> {{ $t('preflight.pages_preflight_primusbenchdialog.model_5b0402ad') }}{{
                modelNodeGroupPlan.skippedNodes.join(', ')
              }}{{ $t('native_zh.e013996677') }} </div>
          </div>
          <el-alert type="info" :closable="false" show-icon>
            <template #title
              >{{ $t('preflight.pages_preflight_primusbenchdialog.20_5_bw1000_95_60_d07d2e05') }}</template
            >
          </el-alert>
        </template>
      </template>

      <el-form-item label="Health 超时（秒）"><el-input-number v-model="form.healthTimeoutSecond" :min="1" :max="86400" /></el-form-item>
      <el-form-item label="Network 超时（秒）"><el-input-number v-model="form.networkTimeoutSecond" :min="1" :max="86400" /></el-form-item>
      <el-form-item label="Compute 超时（秒）"><el-input-number v-model="form.computeTimeoutSecond" :min="1" :max="86400" /></el-form-item>
      <el-form-item label="Storage 超时（秒）"><el-input-number v-model="form.storageTimeoutSecond" :min="1" :max="86400" /></el-form-item>
      <el-form-item label="Model 超时（秒）"><el-input-number v-model="form.modelTimeoutSecond" :min="1" :max="86400" /></el-form-item>
    </el-form>
    <template #footer>
      <el-button @click="emit('update:visible', false)">{{ $t('preflight.pages_preflight_primusbenchdialog.cancel_77dfd213') }}</el-button>
      <el-button type="primary" :loading="submitting" :disabled="createDisabled" @click="submit"
        >{{ $t('preflight.pages_preflight_primusbenchdialog.create_6e157c5d') }}</el-button
      >
    </template>
  </el-dialog>
</template>

<script setup lang="ts">import { uiText as localizeUiText } from '@/i18n/locale'

import { computed, reactive, ref } from 'vue'
import { ElMessage, type FormInstance, type FormRules } from 'element-plus'
import { addPrimusBench, getNodesList, getPrimusBenchModels } from '@/services'
import type {
  PrimusBenchModelCase,
  PrimusBenchNodeGroupSize,
  PrimusBenchSuite,
} from '@/services/opsjobs/type'
import {
  isValidPrimusBenchName,
  PRIMUS_BENCH_NAME_MAX_LENGTH,
  PRIMUS_BENCH_NAME_MESSAGE,
} from './primusBenchName'
import {
  buildPrimusBenchModelPayload,
  buildPrimusBenchNodeGroupPlan,
  PRIMUS_BENCH_NODE_GROUP_SIZES,
} from './primusBenchPayload'
import {
  filterNodeOptions,
  getNodeSelectionState,
  getReadyNodeOptions,
  hasDuplicateNodeIds,
  isReadyNode,
  mergeNodeSelection,
  type NodeSelectionOption,
} from './nodeSelection'

const props = defineProps<{ visible: boolean; workspaceId: string }>()
const emit = defineEmits<{
  'update:visible': [value: boolean]
  success: [value: { jobId: string; workspaceId: string }]
}>()

const suiteOptions: Array<{ value: PrimusBenchSuite; label: string; hint: string }> = [
  { value: 'health', label: 'health', hint: '配置、HCU、SHCA 与 RDMA 状态检查' },
  { value: 'compute', label: 'compute', hint: 'HCU 算力与显存带宽' },
  { value: 'network', label: 'network', hint: '节点内/节点间 RCCL 与 RDMA 通信性能' },
  {
    value: 'storage',
    label: 'storage',
    hint: '平台预分配 4 GiB 文件上的顺序 I/O，不做存储压力或配置修改',
  },
  { value: 'model', label: 'model', hint: '选择内置模型或输入共享目录中的 .sh 脚本；自定义成功为 UNRATED' },
]

const initial = () => ({
  name: '',
  nodes: [] as string[],
  suites: ['health'] as PrimusBenchSuite[],
  cpu: '',
  gpu: '',
  memory: '',
  ephemeralStorage: '',
  stressEnabled: false,
  stressMinutes: 10,
  modelCase: '',
  modelImage: '',
  datasetPath: '',
  tokenizerPath: '',
  checkpointPath: '',
  enableLoad: false,
  enableSave: false,
  nodesPerGroup: 'all' as PrimusBenchNodeGroupSize,
  nodeGroupsText: '',
  timeoutSecond: 0,
  healthTimeoutSecond: 600,
  networkTimeoutSecond: 600,
  computeTimeoutSecond: 300,
  storageTimeoutSecond: 300,
  modelTimeoutSecond: 1800,
})
const form = reactive(initial())
const formRef = ref<FormInstance>()
const nodes = ref<NodeSelectionOption[]>([])
const models = ref<PrimusBenchModelCase[]>([])
const submitting = ref(false)
const nodeSearch = ref('')
const filteredNodes = computed(() => filterNodeOptions(nodes.value, nodeSearch.value))
const readyNodes = computed(() => nodes.value.filter(isReadyNode))
const filteredReadyNodes = computed(() => getReadyNodeOptions(nodes.value, nodeSearch.value))
const nodeSelectionState = computed(() =>
  getNodeSelectionState(form.nodes, filteredReadyNodes.value, nodes.value),
)
const modelSelected = computed(() => form.suites.includes('model'))
const needsModelInputs = computed(() => modelSelected.value)
const modelNodeGroupPlan = computed(() =>
  buildPrimusBenchNodeGroupPlan(form.nodes, form.nodesPerGroup, form.nodeGroupsText, form.gpu),
)
const createDisabled = computed(
  () => submitting.value || (needsModelInputs.value && modelNodeGroupPlan.value.errors.length > 0),
)
const selectedHints = computed(() =>
  suiteOptions.filter((item) => form.suites.includes(item.value)),
)
const modelGroups = computed(() => {
  const groups = new Map<string, PrimusBenchModelCase[]>()
  for (const item of models.value) {
    const family = item.family || 'Other'
    groups.set(family, [...(groups.get(family) || []), item])
  }
  return [...groups.entries()].map(([family, cases]) => ({ family, cases }))
})
const selectedModel = computed(() => models.value.find((item) => item.id === form.modelCase))
const customScriptPath = computed(() => (selectedModel.value ? '' : form.modelCase.trim()))
const dimensionLabels: Record<string, string> = {
  precision: 'Precision',
  recommendedNodes: 'Ref nodes',
  sequenceLength: 'Sequence',
  microBatchSize: 'Micro batch',
  globalBatchSize: 'Global batch',
  tensorParallel: 'TP',
  pipelineParallel: 'PP',
  expertParallel: 'EP',
  contextParallel: 'CP',
}
const selectedDimensions = computed(() =>
  Object.entries(selectedModel.value?.dimensions || {})
    .filter(([key, value]) => key !== 'model' && value !== null && value !== undefined)
    .map(([key, value]) => ({ key, label: dimensionLabels[key] || key, value })),
)
const selectedReferenceText = computed(() => {
  const references = selectedModel.value?.references || []
  if (!references.length) return '无精确 BW1000 参考；仅展示实际性能（UNRATED）'
  const first = references[0]
  return `${references.length} 条；首条 ${first.throughput ?? '-'} ${first.unit || ''}（运行时仍需全部维度精确匹配）`
})
const positive = (_rule: unknown, value: string, callback: (error?: Error) => void) =>
  /^\d+(?:\.\d+)?$/.test(value) && Number(value) > 0
    ? callback()
    : callback(new Error('请输入正数'))
const validName = (_rule: unknown, value: string, callback: (error?: Error) => void) =>
  !value || isValidPrimusBenchName(value)
    ? callback()
    : callback(new Error(PRIMUS_BENCH_NAME_MESSAGE))
const absolutePath = (_rule: unknown, value: string, callback: (error?: Error) => void) =>
  !needsModelInputs.value || (value.startsWith('/') && !value.includes('/../'))
    ? callback()
    : callback(new Error('请输入干净的绝对路径'))
const rules: FormRules = {
  name: [
    { required: true, message: '请输入任务名称', trigger: 'blur' },
    { validator: validName, trigger: ['change', 'blur'] },
  ],
  nodes: [
    { required: true, type: 'array', min: 1, message: '至少选择一个节点', trigger: 'change' },
  ],
  suites: [
    { required: true, type: 'array', min: 1, message: '至少选择一个检测项', trigger: 'change' },
  ],
  cpu: [{ validator: positive, trigger: 'blur' }],
  gpu: [{ validator: positive, trigger: 'blur' }],
  memory: [{ validator: positive, trigger: 'blur' }],
  ephemeralStorage: [{ validator: positive, trigger: 'blur' }],
  modelCase: [
    {
      validator: (_r, value, callback) => {
        if (!needsModelInputs.value) return callback()
        if (!value) return callback(new Error('请选择内置模型或输入脚本路径'))
        if (models.value.some((item) => item.id === value)) return callback()
        return value.startsWith('/') && value.endsWith('.sh') && !value.includes('/../')
          ? callback()
          : callback(new Error('自定义脚本必须是干净的绝对 .sh 路径'))
      },
      trigger: ['change', 'blur'],
    },
  ],
  datasetPath: [{ validator: absolutePath, trigger: 'blur' }],
  tokenizerPath: [{ validator: absolutePath, trigger: 'blur' }],
  checkpointPath: [{ validator: absolutePath, trigger: 'blur' }],
}

const nodeFilterMethod = (query: string) => {
  nodeSearch.value = query
}
const nodeSelectVisibleChanged = (visible: boolean) => {
  if (!visible) nodeSearch.value = ''
}
const toggleVisibleReadyNodes = () => {
  if (hasDuplicateNodeIds(nodes.value)) {
    ElMessage.warning(localizeUiText("节点数据包含重复 nodeId，已禁用全选"))
    return
  }
  form.nodes = mergeNodeSelection(form.nodes, filteredReadyNodes.value, nodes.value)
  void formRef.value?.validateField('nodes')
}

const suiteChanged = (_value: PrimusBenchSuite[]) => undefined
const open = async () => {
  Object.assign(form, initial())
  nodeSearch.value = ''
  const openedWorkspaceId = props.workspaceId
  const nodeResponse = await getNodesList({ workspaceId: openedWorkspaceId, limit: -1 })
  if (props.workspaceId !== openedWorkspaceId) return
  nodes.value = (nodeResponse?.items || []).map((node: any) => ({
    nodeId: node.nodeId,
    internalIP: node.internalIP,
    available: node.available,
    occupied: Array.isArray(node.workloads) && node.workloads.length > 0,
  }))
  if (hasDuplicateNodeIds(nodes.value)) {
    ElMessage.warning(localizeUiText("节点数据包含重复 nodeId，已禁用全选"))
  }
  try {
    const catalog = await getPrimusBenchModels(openedWorkspaceId)
    if (props.workspaceId !== openedWorkspaceId) return
    models.value = catalog?.cases || []
  } catch (error) {
    models.value = []
    console.error('Failed to load PrimusBench model catalog:', error)
    ElMessage.warning(localizeUiText("模型目录暂不可用；health/compute/network/storage 测试仍可创建"))
  }
}
const submit = async () => {
  if (!formRef.value) return
  await formRef.value.validate()
  if (createDisabled.value) {
    if (needsModelInputs.value && modelNodeGroupPlan.value.errors.length)
      ElMessage.error(modelNodeGroupPlan.value.errors[0])
    return
  }
  const submittedWorkspaceId = props.workspaceId
  submitting.value = true
  try {
    const response = await addPrimusBench({
      name: form.name,
      workspaceId: submittedWorkspaceId,
      inputs: [...new Set(form.nodes)].map((value) => ({ name: 'node', value })),
      suites: form.suites,
      timeoutSecond: 0,
      healthTimeoutSecond: form.healthTimeoutSecond,
      networkTimeoutSecond: form.networkTimeoutSecond,
      computeTimeoutSecond: form.computeTimeoutSecond,
      storageTimeoutSecond: form.storageTimeoutSecond,
      modelTimeoutSecond: form.modelTimeoutSecond,
      resource: {
        cpu: form.cpu,
        gpu: form.gpu,
        memory: `${form.memory}Gi`,
        ephemeralStorage: `${form.ephemeralStorage}Gi`,
      },
      stress: {
        enabled: form.stressEnabled,
        minutes: form.stressEnabled ? form.stressMinutes : undefined,
      },
      ...(needsModelInputs.value
        ? {
            model: buildPrimusBenchModelPayload(
              {
                source: selectedModel.value ? 'case' : 'script',
                caseId: selectedModel.value ? form.modelCase : '',
                scriptPath: selectedModel.value ? '' : form.modelCase,
                image: form.modelImage,
                datasetPath: form.datasetPath,
                tokenizerPath: form.tokenizerPath,
                checkpointPath: form.checkpointPath,
                enableLoad: form.enableLoad,
                enableSave: form.enableSave,
              },
              modelNodeGroupPlan.value,
            ),
          }
        : {}),
    })
    ElMessage.success(localizeUiText("PrimusBench created"))
    emit('update:visible', false)
    emit('success', { jobId: response.jobId, workspaceId: submittedWorkspaceId })
  } finally {
    submitting.value = false
  }
}
</script>

<style scoped>
.node-select-header {
  padding: 4px 12px;
  border-bottom: 1px solid var(--el-border-color-lighter);
}
.name-hint {
  margin-top: 4px;
  color: var(--el-text-color-secondary);
  font-size: 12px;
  line-height: 1.5;
}
.suite-hints {
  margin-top: 8px;
  color: var(--el-text-color-secondary);
  font-size: 12px;
  line-height: 1.7;
}
.model-detail {
  margin-left: 150px;
}
.node-group-preview {
  margin-left: 150px;
  margin-bottom: 16px;
}
.node-group-summary {
  display: flex;
  flex-wrap: wrap;
  gap: 12px;
  color: var(--el-text-color-secondary);
  font-size: 12px;
}
.node-group-errors {
  margin: 0;
  padding-left: 18px;
  line-height: 1.6;
}
.node-group-skipped {
  color: var(--el-text-color-secondary);
  font-size: 12px;
  line-height: 1.6;
}
</style>
