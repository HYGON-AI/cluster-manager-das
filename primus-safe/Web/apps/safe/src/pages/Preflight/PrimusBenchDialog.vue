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
        <el-form-item :label="$uiText('训练脚本路径')" prop="modelScriptPath">
          <el-input v-model.trim="form.modelScriptPath" placeholder="/workspace/train.sh" />
        </el-form-item>
        <el-form-item :label="$uiText('训练镜像')" prop="modelImage">
          <el-input v-model.trim="form.modelImage" placeholder="registry.example.com/team/train:tag" />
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
import { addPrimusBench, getNodesList } from '@/services'
import {
  buildPrimusBenchModelPayload,
  buildPrimusBenchNodeGroupPlan,
  PRIMUS_BENCH_NODE_GROUP_SIZES,
} from './primusBenchPayload'
import type { PrimusBenchNodeGroupSize, PrimusBenchSuite } from '@/services/opsjobs/type'
import {
  isValidPrimusBenchName,
  PRIMUS_BENCH_NAME_MAX_LENGTH,
  PRIMUS_BENCH_NAME_MESSAGE,
} from './primusBenchName'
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
  { value: 'model', label: 'model', hint: '使用工作空间中的训练脚本和指定镜像运行模型测试' },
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
  modelScriptPath: '',
  modelImage: '',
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
const submitting = ref(false)
const nodeSearch = ref('')
const filteredNodes = computed(() => filterNodeOptions(nodes.value, nodeSearch.value))
const readyNodes = computed(() => nodes.value.filter(isReadyNode))
const filteredReadyNodes = computed(() => getReadyNodeOptions(nodes.value, nodeSearch.value))
const nodeSelectionState = computed(() =>
  getNodeSelectionState(form.nodes, filteredReadyNodes.value, nodes.value),
)
const modelSelected = computed(() => form.suites.includes('model'))
const modelNodeGroupPlan = computed(() =>
  buildPrimusBenchNodeGroupPlan(form.nodes, form.nodesPerGroup, form.nodeGroupsText, form.gpu),
)
const createDisabled = computed(
  () => submitting.value || (modelSelected.value && modelNodeGroupPlan.value.errors.length > 0),
)
const selectedHints = computed(() =>
  suiteOptions.filter((item) => form.suites.includes(item.value)),
)
const positive = (_rule: unknown, value: string, callback: (error?: Error) => void) =>
  /^\d+(?:\.\d+)?$/.test(value) && Number(value) > 0
    ? callback()
    : callback(new Error('请输入正数'))
const validName = (_rule: unknown, value: string, callback: (error?: Error) => void) =>
  !value || isValidPrimusBenchName(value)
    ? callback()
    : callback(new Error(PRIMUS_BENCH_NAME_MESSAGE))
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
  modelScriptPath: [{ required: true, message: '请输入训练脚本路径', trigger: 'blur' }],
  modelImage: [{ required: true, message: '请输入训练镜像', trigger: 'blur' }],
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
}
const submit = async () => {
  if (!formRef.value) return
  await formRef.value.validate()
  if (createDisabled.value) return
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
      ...(modelSelected.value
        ? {
            model: buildPrimusBenchModelPayload(
              { source: 'script', scriptPath: form.modelScriptPath, image: form.modelImage },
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
