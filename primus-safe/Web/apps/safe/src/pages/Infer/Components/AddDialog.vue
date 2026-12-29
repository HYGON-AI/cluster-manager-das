<template>
  <el-drawer
    :model-value="visible"
    :title="`${props.action} Infer`"
    :close-on-click-modal="false"
    size="820px"
    :before-close="cancelAdd"
    destroy-on-close
    direction="rtl"
    :z-index="100000"
    append-to-body
    class="infer-drawer"
    @open="onOpen"
  >
    <!-- Middle content area: scrollable -->
    <div class="drawer-body">
      <el-form
        ref="ruleFormRef"
        :model="form"
        label-width="auto"
        :rules="rules"
        :validate-on-rule-change="false"
      >
        <!-- ===== Basic Information ===== -->
        <div class="section-card">
          <div class="section-header">
            <div class="section-bar"></div>
            <div>
              <div class="section-title">{{ $t('infer.pages_infer_components_adddialog.basic_information_b0d5be39') }}</div>
              <div class="section-subtitle">{{ $t('infer.pages_infer_components_adddialog.kind_name_description_entry_point_and_image_9d38dfbf') }}</div>
            </div>
          </div>

          <el-form-item :label="$t('infer.pages_infer_components_adddialog.kind_e00ac23f')" prop="groupVersionKind.kind">
            <el-select
              v-model="form.groupVersionKind.kind"
              :placeholder="$t('infer.pages_infer_components_adddialog.select_workload_type_9d1179d2')"
              :disabled="isEdit || isResume"
            >
              <el-option :label="WorkloadKind.Deployment" :value="WorkloadKind.Deployment" />
              <el-option :label="WorkloadKind.StatefulSet" :value="WorkloadKind.StatefulSet" />
            </el-select>
          </el-form-item>
          <el-form-item :label="$t('infer.pages_infer_components_adddialog.name_6ae99955')" prop="displayName">
            <el-input v-model="form.displayName" :disabled="isEdit || isResume" />
          </el-form-item>
          <el-form-item :label="$t('infer.pages_infer_components_adddialog.description_cb329146')">
            <el-input v-model="form.description" :rows="2" type="textarea" />
          </el-form-item>
          <el-form-item :label="$t('infer.pages_infer_components_adddialog.entrypoint_f089c46a')" prop="entryPoint">
            <el-input v-model="form.entryPoint" :rows="2" type="textarea" />
          </el-form-item>
          <el-form-item :label="$t('infer.pages_infer_components_adddialog.image_0e762927')" prop="image">
            <ImageInput v-model="form.image" />
          </el-form-item>
          <el-form-item :label="$t('infer.pages_infer_components_adddialog.priority_3345867e')">
            <el-select v-model="form.priority" :placeholder="$t('infer.pages_infer_components_adddialog.please_select_priority_3e9b82f9')">
              <el-option :label="$t('infer.pages_infer_components_adddialog.low_a124947c')" :value="0" />
              <el-option :label="$t('infer.pages_infer_components_adddialog.medium_d404968e')" :value="1" />
              <el-option :label="$t('infer.pages_infer_components_adddialog.high_b1a5954a')" :value="2" v-if="isManager || store.isCurrentWorkspaceAdmin()" />
            </el-select>
          </el-form-item>
        </div>

        <!-- ===== Resource ===== -->
        <div class="section-card">
          <div class="section-header">
            <div class="section-bar"></div>
            <div class="flex-1 flex items-center justify-between">
              <div>
                <div class="section-title">{{ $t('infer.pages_infer_components_adddialog.resource_021493f3') }}</div>
                <div class="section-subtitle"> {{ $t('infer.pages_infer_components_adddialog.choose_replicas_nodes_and_allocate_cpu_gpu_and_96f91724') }} </div>
              </div>
              <el-segmented class="form-seg"
                v-if="!(isEdit && form.resourceType === 'nodes')"
                v-model="form.resourceType"
                :options="
                  isEdit && form.resourceType === 'replicas' ? ['replicas'] : ['replicas', 'nodes']
                "
              />
            </div>
          </div>

          <el-text class="mx-1 mb-2 block" size="small" type="info" v-if="isEdit">
            <el-icon class="mr-1"><InfoFilled /></el-icon>{{ REPLICA_INFO }}
          </el-text>

          <el-row :gutter="20">
            <el-col :span="24" v-if="form.resourceType === 'replicas'">
              <el-form-item :label="$t('infer.pages_infer_components_adddialog.replicas_5c9d14b2')" prop="resource.replica">
                <el-input
                  v-model.number="form.resource.replica"
                  :placeholder="placeholders.replica"
                  :disabled="isEdit"
                />
              </el-form-item>
            </el-col>
            <el-col :span="24" v-if="form.resourceType === 'replicas'">
              <el-form-item :label="$t('infer.pages_infer_components_adddialog.excludednodes_e4600e10')">
                <el-select
                  v-model="form.excludedNodes"
                  multiple
                  clearable
                  filterable
                  collapse-tags
                  collapse-tags-tooltip
                  :max-collapse-tags="5"
                  :disabled="isEdit"
                  :placeholder="$t('infer.pages_infer_components_adddialog.select_or_paste_nodes_to_exclude_comma_separated_005b2fb5')"
                  ref="excludedNodesSelectRef"
                  :filter-method="filterExcludedNodes"
                  :loading="nodesLoading"
                  @visible-change="
                    async (visible: boolean) => {
                      if (visible) await fetchNodesOnDropdown()
                      handleExcludedNodesVisibleChange(excludedNodesSelectRef, visible)
                    }
                  "
                >
                  <el-option
                    v-for="n in filteredExcludedNodeOptions"
                    :key="n.nodeId"
                    :label="n.nodeId"
                    :value="n.nodeId"
                  >
                    <div class="flex items-center justify-between w-full">
                      <div class="truncate">
                        <span>{{ n.nodeId }}</span>
                        <span
                          v-if="excludedNodesSearchQuery && n.internalIP"
                          class="text-gray-400 text-xs ml-2"
                        >
                          ({{ n.internalIP }})
                        </span>
                      </div>
                      <el-tag :type="n.available ? 'success' : 'danger'" size="small" effect="plain">
                        {{ n.available ? $uiText("Available") : $uiText("Unavailable") }}
                      </el-tag>
                    </div>
                  </el-option>
                </el-select>
              </el-form-item>
            </el-col>
            <el-col :span="24" v-if="!isEdit && form.resourceType === 'nodes'">
              <el-form-item :label="$t('infer.pages_infer_components_adddialog.nodes_9e325452')" prop="nodeList">
                <div class="node-select-wrapper">
                  <el-select
                    v-model="form.nodeList"
                    multiple
                    clearable
                    filterable
                    collapse-tags
                    collapse-tags-tooltip
                    :max-collapse-tags="5"
                    :placeholder="$t('infer.pages_infer_components_adddialog.select_or_paste_nodes_comma_separated_7bcd8724')"
                    ref="nodeSelectRef"
                    :loading="nodesLoading"
                    @visible-change="
                      async (visible: boolean) => {
                        if (visible) await fetchNodesOnDropdown()
                        handleNodesVisibleChange(nodeSelectRef, visible)
                      }
                    "
                  >
                    <el-option
                      v-for="n in nodeOptions"
                      :key="n.value"
                      :label="n.label"
                      :value="n.value"
                    >
                      <div class="flex items-center justify-between w-full">
                        <span class="truncate">{{ n.label }}</span>
                        <el-tag :type="n.available ? 'success' : 'danger'" size="small" effect="plain">
                          {{ n.available ? $uiText("Available") : $uiText("Unavailable") }}
                        </el-tag>
                      </div>
                    </el-option>
                  </el-select>
                </div>
              </el-form-item>
            </el-col>
            <el-col :span="12">
              <el-form-item :label="$t('infer.pages_infer_components_adddialog.cpu_ca49ca4b')" prop="resource.cpu">
                <el-input v-model="form.resource.cpu" :placeholder="placeholders.cpu" />
              </el-form-item>
            </el-col>
            <el-col :span="12" v-if="!flavorMaxVal || flavorMaxVal['hygon.com/hcu']">
              <el-form-item label="HCU">
                <el-input v-model="form.resource.gpu" :placeholder="placeholders.gpu" />
              </el-form-item>
            </el-col>
            <el-col :span="12">
              <el-form-item :label="$t('infer.pages_infer_components_adddialog.memory_81c5d49b')" prop="resource.memory">
                <el-input v-model="form.resource.memory" :placeholder="placeholders.memory">
                  <template #append>{{ $t('infer.pages_infer_components_adddialog.gi_20c7b482') }}</template>
                </el-input>
              </el-form-item>
            </el-col>
            <el-col :span="12">
              <el-form-item :label="$t('infer.pages_infer_components_adddialog.ephemeralstorage_8208b42b')" prop="resource.ephemeralStorage">
                <el-input
                  v-model="form.resource.ephemeralStorage"
                  :placeholder="placeholders.ephemeralStorage"
                >
                  <template #append>{{ $t('infer.pages_infer_components_adddialog.gi_20c7b482') }}</template>
                </el-input>
              </el-form-item>
            </el-col>
          </el-row>
        </div>

        <!-- ===== Service Configuration ===== -->
        <div class="section-card">
          <div class="section-header">
            <div class="section-bar"></div>
            <div>
              <div class="section-title">{{ $t('infer.pages_infer_components_adddialog.service_configuration_ac91855f') }}</div>
              <div class="section-subtitle">{{ $t('infer.pages_infer_components_adddialog.protocol_ports_and_service_type_37fd8e5f') }}</div>
            </div>
          </div>

          <el-row :gutter="20">
            <el-col :span="12">
              <el-form-item :label="$t('infer.pages_infer_components_adddialog.protocol_1ed77c3f')" prop="service.protocol">
                <el-select v-model="form.service.protocol" :placeholder="$t('infer.pages_infer_components_adddialog.select_protocol_8806713d')">
                  <el-option label="TCP" value="TCP" />
                  <el-option label="UDP" value="UDP" />
                </el-select>
              </el-form-item>
            </el-col>
            <el-col :span="12">
              <el-form-item :label="$t('infer.pages_infer_components_adddialog.service_type_8941e9f9')" prop="service.serviceType">
                <el-select
                  v-model="form.service.serviceType"
                  :placeholder="$t('infer.pages_infer_components_adddialog.select_service_type_eaf5ab33')"
                  :disabled="isEdit"
                >
                  <el-option :label="$t('infer.pages_infer_components_adddialog.clusterip_80724d23')" value="ClusterIP" />
                  <el-option :label="$t('infer.pages_infer_components_adddialog.nodeport_2e14e506')" value="NodePort" />
                </el-select>
              </el-form-item>
            </el-col>
          </el-row>

          <el-row :gutter="20">
            <el-col :span="12">
              <el-form-item :label="$t('infer.pages_infer_components_adddialog.container_port_00f730a0')" prop="service.targetPort">
                <el-input-number
                  v-model="form.service.targetPort"
                  :min="0"
                  :max="65535"
                  :placeholder="$t('infer.pages_infer_components_adddialog.container_listening_port_c113aa58')"
                  @change="handleContainerPortChange"
                  class="w-full"
                />
              </el-form-item>
            </el-col>
            <el-col :span="12">
              <el-form-item :label="$t('infer.pages_infer_components_adddialog.service_port_43156612')" prop="service.port">
                <el-input-number
                  v-model="form.service.port"
                  :min="0"
                  :max="65535"
                  :placeholder="$t('infer.pages_infer_components_adddialog.external_service_port_b95cc2e4')"
                  class="w-full"
                />
              </el-form-item>
            </el-col>
          </el-row>

          <el-row :gutter="20" v-if="form.service.serviceType === 'NodePort'">
            <el-col :span="12">
              <el-form-item :label="$t('infer.pages_infer_components_adddialog.node_port_1bbd0eac')" prop="service.nodePort">
                <div class="flex items-center gap-2">
                  <el-input-number
                    v-model="form.service.nodePort"
                    :min="0"
                    :max="65535"
                    :placeholder="$t('infer.pages_infer_components_adddialog.auto_assign_if_empty_f78ae321')"
                    class="flex-1"
                  />
                  <el-tooltip
                    :content="$t('infer.pages_infer_components_adddialog.let_the_system_assign_the_nodeport_automatically_if_2f28b67e')"
                    placement="top"
                  >
                    <el-icon class="text-gray-500 cursor-help">
                      <InfoFilled />
                    </el-icon>
                  </el-tooltip>
                </div>
              </el-form-item>
            </el-col>
          </el-row>
        </div>

        <!-- ===== Health Check ===== -->
        <div class="section-card" v-if="!isEdit">
          <div class="section-header">
            <div class="section-bar"></div>
            <div>
              <div class="section-title">{{ $t('infer.pages_infer_components_adddialog.health_check_132e2f8d') }}</div>
              <div class="section-subtitle">{{ $t('infer.pages_infer_components_adddialog.configure_liveness_and_readiness_probes_28304faa') }}</div>
            </div>
          </div>

          <el-form-item :label="$t('infer.pages_infer_components_adddialog.enable_health_check_69a793a3')">
            <el-switch v-model="form.enableHealthCheck" />
          </el-form-item>

          <el-row :gutter="20" v-if="form.enableHealthCheck">
            <el-col :span="12">
              <el-form-item :label="$t('infer.pages_infer_components_adddialog.health_check_path_d57d529c')" prop="healthCheck.path" required>
                <el-input v-model="form.healthCheck.path" :placeholder="$t('infer.pages_infer_components_adddialog.e_g_health_4be875d7')" />
              </el-form-item>
            </el-col>
            <el-col :span="12">
              <el-form-item :label="$t('infer.pages_infer_components_adddialog.health_check_port_e5371348')" prop="healthCheck.port" required>
                <el-input-number
                  v-model="form.healthCheck.port"
                  :min="0"
                  :max="65535"
                  :placeholder="$t('infer.pages_infer_components_adddialog.health_check_port_570333b5')"
                  class="w-full"
                />
              </el-form-item>
            </el-col>
          </el-row>
        </div>

        <!-- ===== Advanced Options (collapsible) ===== -->
        <div class="section-card">
          <div
            class="section-header section-header--clickable"
            @click="advancedOpen = !advancedOpen"
          >
            <div class="section-bar"></div>
            <div class="flex-1">
              <div class="section-title">{{ $t('infer.pages_infer_components_adddialog.advanced_options_a73a2cee') }}</div>
              <div class="section-subtitle">{{ $t('infer.pages_infer_components_adddialog.timeout_environment_variables_and_secrets_7fda8311') }}</div>
            </div>
            <el-icon :class="['section-chevron', { 'is-open': advancedOpen }]">
              <ArrowRight />
            </el-icon>
          </div>

          <transition name="fade-slide">
            <div v-show="advancedOpen" class="advanced-body">
              <el-row :gutter="16">
                <el-col :span="12">
                  <el-form-item :label="$t('infer.pages_infer_components_adddialog.timeout_56d3c949')">
                    <el-input-number
                      v-model.number="form.timeout"
                      :min="0"
                      :step="1"
                      class="w-[160px] mr-2"
                    />
                    <el-text size="small" type="info">
                      <el-icon class="mr-1"><InfoFilled /></el-icon>
                      {{ TIMEOUT_INFO }}
                    </el-text>
                  </el-form-item>
                </el-col>
                <el-col :span="12" v-if="props.action === 'Clone'">
                  <el-form-item :label="$t('infer.pages_infer_components_adddialog.workspace_4ca0a75c')">
                    <el-select v-model="targetWorkspaceId" class="w-[200px]">
                      <el-option
                        v-for="ws in store.items"
                        :key="ws.workspaceId"
                        :label="ws.workspaceName"
                        :value="ws.workspaceId"
                      />
                    </el-select>
                  </el-form-item>
                </el-col>
                <el-col :span="12">
                  <el-form-item :label="$t('infer.pages_infer_components_adddialog.secret_e5e9fa1b')" prop="secretIds">
                    <el-select v-model="form.secretIds" multiple :disabled="isEdit" :placeholder="$t('infer.pages_infer_components_adddialog.please_select_secrets_4a9efd61')">
                      <el-option
                        v-for="item in secretOptions"
                        :key="item.value"
                        :label="item.label"
                        :value="item.value"
                      />
                    </el-select>
                  </el-form-item>
                </el-col>
                <!-- nodesAffinity -->
                <el-col :span="12" v-if="!isEdit && (form.resourceType === 'nodes' || props.action === 'Clone' || props.action === 'Resume')">
                  <el-form-item :label="$t('infer.pages_infer_components_adddialog.nodesaffinity_fed95312')">
                    <el-radio-group v-model="form.nodesAffinity" size="small">
                      <el-radio-button value="" :disabled="form.resourceType === 'nodes' && !clonedLastNodes.length">{{ $t('infer.pages_infer_components_adddialog.disabled_f4f4473d') }}</el-radio-button>
                      <el-radio-button value="required">{{ $t('infer.pages_infer_components_adddialog.required_eed6bfb4') }}</el-radio-button>
                      <el-radio-button value="preferred">{{ $t('infer.pages_infer_components_adddialog.preferred_0a3e0d9c') }}</el-radio-button>
                    </el-radio-group>
                    <el-text size="small" type="info" class="ml-2">
                      <el-icon class="mr-1"><InfoFilled /></el-icon>
                      {{ NODES_AFFINITY_INFO }}
                    </el-text>
                  </el-form-item>
                </el-col>
                <el-col :span="12" v-if="!isEdit">
                  <el-form-item :label="$t('infer.pages_infer_components_adddialog.forcehostnetwork_68ab1ac1')">
                    <el-switch v-model="form.forceHostNetwork" class="mr-2" />
                    <el-text size="small" type="info">
                      <el-icon class="mr-1"><InfoFilled /></el-icon>
                      {{ FORCE_HOST_NETWORK_INFO }}
                    </el-text>
                  </el-form-item>
                </el-col>
              </el-row>

              <el-divider border-style="dashed" class="kv-divider" />

              <el-form-item :label="$t('infer.pages_infer_components_adddialog.env_vars_c5c2372c')" class="kv-full">
                <KeyValueList v-model="form.envList" :max="20" keyMode="input" info="Add up to 20 envs" />
              </el-form-item>
            </div>
          </transition>
        </div>
      </el-form>
    </div>

    <!-- Footer fixed at bottom -->
    <template #footer>
      <div class="drawer-footer">
        <el-button @click="cancelAdd">{{ $t('infer.pages_infer_components_adddialog.cancel_77dfd213') }}</el-button>
        <el-button type="primary" :loading="submitting" @click="onSubmit(ruleFormRef)"> {{ $t('infer.pages_infer_components_adddialog.confirm_04a21221') }} </el-button>
      </div>
    </template>
  </el-drawer>
</template>

<script lang="ts" setup>import { uiText as localizeUiText } from '@/i18n/locale'

import {
  defineProps,
  defineEmits,
  reactive,
  watch,
  ref,
  computed,
  nextTick,
  unref,
  toRef,
} from 'vue'
import {
  addWorkload,
  getNodeFlavorAvail,
  getWorkloadDetail,
  editWorkload,
  resumeWorkload,
} from '@/services/workload/index'
import { WorkloadKind } from '@/services/workload/type'
import { getNodesList, getImagesList, getWorkloadsList } from '@/services'
import { useSecrets, useSelectPaste } from '@/composables'
import { type FormInstance, ElMessage, ElMessageBox } from 'element-plus'
import { useWorkspaceStore } from '@/stores/workspace'
import KeyValueList from '@/components/Base/KeyValueList.vue'
import ImageInput from '@/components/Base/ImageInput.vue'
import {
  byte2Gi,
  convertKeyValueMapToList,
  convertListToKeyValueMap,
  copyText,
} from '@/utils/index'
import type { FormItemRule } from 'element-plus'
import { InfoFilled, CopyDocument, ArrowRight } from '@element-plus/icons-vue'
import { useUserStore } from '@/stores/user'
import { encodeToBase64String } from '@/utils'
import { debounce } from 'lodash'

const props = defineProps<{
  visible: boolean
  wlid?: string
  action: string
  prefillData?: Record<string, unknown>
}>()
const emit = defineEmits(['update:visible', 'success'])

const isEdit = computed(() => props.action === 'Edit')
const isResume = computed(() => props.action === 'Resume')
const cachedUseWorkspaceStorage = ref<boolean | undefined>(undefined)

const store = useWorkspaceStore()
const userStore = useUserStore()
const isManager = computed(() => userStore.isManager)

const nodeOptions = ref([] as Array<{ label: string; value: string; available: boolean }>)
const excludedNodeOptions = ref(
  [] as Array<{ nodeId: string; available: boolean; internalIP?: string }>,
)
const imageOptions = ref([] as Array<{ id: number; tag: string }>)
const wlOptions = ref([] as Array<{ label: string; value: string }>)
// Use composable to fetch secrets
const { secretOptions, fetchSecrets } = useSecrets('image')
const nodeSelectRef = ref()
const excludedNodesSelectRef = ref()
const excludedNodesSearchQuery = ref('')
const nodesLoading = ref(false)

const TIMEOUT_INFO = 'timeout duration in seconds'
const REPLICA_INFO = 'If a node is specified, the replica cannot be modified.'
const FORCE_HOST_NETWORK_INFO = 'Force host network (default: auto-based on resources)'
const NODES_AFFINITY_INFO = 'Node affinity: Required (strict) or Preferred (best-effort)'

// Prevent directly overwriting store data
const pendingWorkspaceId = ref<string>('')
// Advanced options (keep data synced)
const targetWorkspaceId = computed<string>({
  get: () => pendingWorkspaceId.value || store.currentWorkspaceId || store.firstWorkspace || '',
  set: (val: string) => {
    pendingWorkspaceId.value = val
  },
})

const showAdvanced = ref(false)
const advancedOpen = ref(false)
const fetchWorkspaceOption = () => store.fetchWorkspace(true)

const curPriority = computed(() => (isManager.value || store.isCurrentWorkspaceAdmin() ? 2 : 1))

const initialForm = () => ({
  displayName: '',
  groupVersionKind: {
    kind: WorkloadKind.Deployment,
    version: 'v1',
  },
  description: '',
  entryPoint: '',
  isSupervised: false,
  image: '',
  priority: unref(curPriority),
  resource: {
    replica: undefined as number | undefined,
    cpu: '',
    gpu: '',
    memory: '',
    ephemeralStorage: '',
  },
  envList: [
    {
      key: '',
      value: '',
    },
  ],
  labelList: [
    {
      key: '',
      value: '',
    },
  ],

  resourceType: 'replicas',
  nodeList: [] as string[],
  excludedNodes: [] as string[],

  timeout: undefined,

  secretIds: [] as string[],
  nodesAffinity: '' as '' | 'required' | 'preferred',
  forceHostNetwork: false,

  // Service configuration
  service: {
    protocol: 'TCP',
    port: null as number | null,
    targetPort: null as number | null,
    nodePort: null as number | null,
    serviceType: 'ClusterIP',
  },

  // Health check configuration
  enableHealthCheck: false,
  healthCheck: {
    path: '',
    port: null as number | null,
  },
})
const form = reactive({ ...initialForm() })

const clonedLastNodes = ref<string[]>([])
watch(() => form.nodesAffinity, (newVal, oldVal) => {
  if (!clonedLastNodes.value.length) return
  if (newVal && !oldVal) {
    form.resourceType = 'nodes'
    form.nodeList = [...clonedLastNodes.value]
  } else if (!newVal && oldVal) {
    form.resourceType = 'replicas'
    form.nodeList = []
  }
})

const copyImage = async () => {
  if (!form.image) return
  await copyText(form.image)
}

const flavorMaxVal = ref()
const placeholders = computed(() => {
  const val = flavorMaxVal.value ?? {}
  return {
    cpu: `1 to ${Math.min(val.cpu ?? 102, 102)}`,
    gpu: `0 to ${val['hygon.com/hcu'] ?? '-'}`,
    memory: `1 to ${Math.min(Number(byte2Gi(val.memory, undefined, false)) ?? 2000, 2000)}`,
    ephemeralStorage: `1 to ${Math.min(Number(byte2Gi(val['ephemeral-storage'], undefined, false)) ?? 6000, 6000)}`,
    replica: `Replica count`,
  }
})

const nameRegex = /^[a-z](?:[-a-z0-9]{0,38}[a-z0-9])?$/

const ruleFormRef = ref<FormInstance>()
const rules: Record<string, FormItemRule[]> = reactive({
  hostname: [
    { required: true, message: 'Please input activity name', trigger: 'blur' },
    { max: 64, message: 'Must be less than 64 characters', trigger: 'blur' },
  ],

  displayName: [
    { required: true, message: 'Please input name', trigger: 'blur' },
    {
      pattern: nameRegex,
      message: 'Must start with lowercase letter, only a-z, 0-9, and "-" allowed, max 45 chars',
      trigger: 'blur',
    },
  ],
  entryPoint: [{ required: true, message: 'Please input entry point', trigger: 'blur' }],
  image: [{ required: true, message: 'Please input image', trigger: 'blur' }],
  'resource.replica': [{ required: true, message: 'Please input replica', trigger: 'blur' }],
  'resource.cpu': [{ required: true, message: 'Please input cpu', trigger: 'blur' }],
  'resource.memory': [{ required: true, message: 'Please input memory', trigger: 'blur' }],
  'resource.ephemeralStorage': [
    { required: true, message: 'Please input ephemeral storage', trigger: 'blur' },
  ],
  nodeList: [
    {
      type: 'array',
      required: true,
      message: 'Please select at least one node',
      trigger: 'change',
    },
  ],
  'service.port': [
    { required: true, message: 'Please input service port', trigger: 'blur' },
    {
      validator: (_rule: unknown, value: unknown, callback: (err?: Error) => void) => {
        const num = Number(value)
        if (isNaN(num) || num < 1 || num > 65535) {
          callback(new Error('Service port must be between 1 and 65535'))
        } else {
          callback()
        }
      },
      trigger: 'blur',
    },
  ],
  'service.targetPort': [
    { required: true, message: 'Please input container port', trigger: 'blur' },
    {
      validator: (_rule: unknown, value: unknown, callback: (err?: Error) => void) => {
        const num = Number(value)
        if (isNaN(num) || num < 1 || num > 65535) {
          callback(new Error('Container port must be between 1 and 65535'))
        } else {
          callback()
        }
      },
      trigger: 'blur',
    },
  ],
  'service.nodePort': [
    {
      validator: (_rule: unknown, value: unknown, callback: (err?: Error) => void) => {
        if (!value) {
          callback()
          return
        }
        const num = Number(value)
        if (isNaN(num) || num < 1 || num > 65535) {
          callback(new Error('Node port must be between 1 and 65535'))
        } else {
          callback()
        }
      },
      trigger: 'blur',
    },
  ],
})

const submitting = ref(false)
const onSubmit = async (formEl: FormInstance | undefined) => {
  if (!formEl) return
  if (!store.currentWorkspaceId) return
  if (submitting.value) return
  try {
    await formEl.validate()
    submitting.value = true

    // Build secrets array
    const secrets = form.secretIds.map((id) => ({ id }))

    const {
      envList,
      labelList,
      resourceType,
      nodeList,
      resource,
      entryPoint,
      timeout,
      secretIds,
      healthCheck,
      excludedNodes,
      nodesAffinity: _nodesAffinity,
      ...addPayload
    } = form

    if (!flavorMaxVal.value?.['hygon.com/hcu']) form.resource.gpu = ''

    const baseResource = {
      cpu: form.resource.cpu,
      gpu: Number(form.resource.gpu) === 0 ? '' : (form.resource.gpu ?? ''),
      memory: `${form.resource.memory}Gi`,
      ephemeralStorage: `${form.resource.ephemeralStorage}Gi`,
    }

    // Build resources array - Infer only needs a single resource
    const replica = resourceType === 'replicas' ? form.resource.replica : nodeList.length
    const resources = [{ ...baseResource, replica: replica || 1 }]

    const nodeListPayload = resourceType !== 'replicas' ? { specifiedNodes: nodeList } : {}
    // excludedNodes only works in replica mode, mutually exclusive with specifiedNodes
    const excludedNodesPayload =
      resourceType === 'replicas'
        ? (() => {
            const arr = (excludedNodes ?? []).filter(Boolean)
            return arr.length ? arr : undefined
          })()
        : undefined

    // Prepare service configuration
    const servicePayload =
      form.service.targetPort && form.service.port
        ? {
            service: {
              protocol: form.service.protocol,
              port: form.service.port,
              targetPort: form.service.targetPort,
              serviceType: form.service.serviceType,
              ...(form.service.serviceType === 'NodePort' && form.service.nodePort
                ? { nodePort: form.service.nodePort }
                : { nodePort: 0 }),
            },
          }
        : {}

    // Prepare health check configuration
    const healthCheckPayload =
      form.enableHealthCheck && healthCheck.path && healthCheck.port
        ? {
            liveness: {
              path: healthCheck.path,
              port: healthCheck.port,
            },
            readiness: {
              path: healthCheck.path,
              port: healthCheck.port,
            },
          }
        : {}

    if (!isEdit.value) {
      const payload = {
        ...addPayload,
        ...nodeListPayload,
        resources,
        workspace: props.action === 'Clone' ? pendingWorkspaceId.value : store.currentWorkspaceId!,
        env: convertListToKeyValueMap(envList),
        customerLabels: convertListToKeyValueMap(labelList),
        entryPoints: [encodeToBase64String(entryPoint)],
        images: [form.image],
        ...(form.timeout ? { timeout: form.timeout } : {}),
        ...(secrets.length > 0 ? { secrets: secrets } : {}),
        ...servicePayload,
        ...healthCheckPayload,
        ...(excludedNodesPayload ? { excludedNodes: excludedNodesPayload } : {}),
        ...(form.nodesAffinity ? { nodesAffinity: form.nodesAffinity as 'required' | 'preferred' } : {}),
        ...(cachedUseWorkspaceStorage.value !== undefined ? { useWorkspaceStorage: cachedUseWorkspaceStorage.value } : {}),
      }

      if (isResume.value) {
        if (!props.wlid) return
        await resumeWorkload(props.wlid, payload)
      } else {
        await addWorkload(payload)
      }
      ElMessage({ message: `${props.action} successful`, type: 'success' })
    } else {
      if (!props.wlid) return

      await editWorkload(props.wlid, {
        description: form.description,
        priority: form.priority,
        resources,
        env: convertListToKeyValueMap(form.envList),
        entryPoints: [encodeToBase64String(form.entryPoint)],
        images: [form.image],
        ...(form.timeout !== undefined ? { timeout: form.timeout } : {}),
        ...servicePayload,
      })
      ElMessage({ message: localizeUiText("Edit successful"), type: 'success' })
    }

    if (props.action === 'Clone' && pendingWorkspaceId.value !== store.currentWorkspaceId) {
      store.setCurrentWorkspace(pendingWorkspaceId.value)
      await store.fetchWorkspace(true)
    }

    emit('update:visible', false)
    emit('success')
  } catch (err) {
    if (err && typeof err === 'object' && !(err instanceof Error)) {
      const fields = err as Record<string, Array<{ message?: string }>>
      const firstKey = Object.keys(fields)[0]
      const firstMsg = fields[firstKey]?.[0]?.message || 'Invalid form'
      formEl.scrollToField?.(firstKey as any)
      ElMessage.error(firstMsg)
    }
  } finally {
    submitting.value = false
  }
}

const cancelAdd = () => {
  ElMessageBox.confirm(localizeUiText("All fields will be cleared."), localizeUiText("Clear form & close?"), {
    confirmButtonText: localizeUiText("OK"),
    cancelButtonText: localizeUiText("Cancel"),
    type: 'warning',
  }).then(async () => {
    emit('update:visible', false)
    Object.assign(form, initialForm())
  })
}

function createBetweenRule(min: number, max: number, unit?: string): FormItemRule {
  return {
    validator: (_rule: unknown, value: unknown, callback: (err?: Error) => void) => {
      const num = Number(value)
      if (isNaN(num) || num < min || num > max) {
        callback(new Error(`Must be between ${min} and ${max}${unit ? ` ${unit}` : ''}`))
      } else {
        callback()
      }
    },
    trigger: 'blur',
  }
}
const fetchFlavorAvail = async () => {
  const flavorId = store.currentNodeFlavor
  if (!flavorId) return
  const res = await getNodeFlavorAvail(flavorId)
  flavorMaxVal.value = res
  rules['resource.cpu'] = [
    { required: true, message: 'Please input cpu', trigger: 'blur' },
    createBetweenRule(1, res.cpu),
  ]
  rules['resource.memory'] = [
    { required: true, message: 'Please input memory', trigger: 'blur' },
    createBetweenRule(1, Number(byte2Gi(res.memory ?? 0, 0, false))),
  ]
  rules['resource.ephemeralStorage'] = [
    { required: true, message: 'Please input ephemeral storage', trigger: 'blur' },
    createBetweenRule(1, Number(byte2Gi(res['ephemeral-storage'] ?? 0, 0, false))),
  ]
}

const setInitialFormValues = async () => {
  if (!props.wlid) return

  const res = await getWorkloadDetail(props.wlid)
  cachedUseWorkspaceStorage.value = res.useWorkspaceStorage

  form.displayName = res.displayName
  form.description = res.description
  // workload now supports entryPoints/images arrays; UI keeps a single entryPoint/image
  form.entryPoint =
    (Array.isArray(res.entryPoints) ? res.entryPoints[0] : undefined) ?? res.entryPoint ?? ''
  form.isSupervised = res.isSupervised ?? false
  form.image = (Array.isArray(res.images) ? res.images[0] : undefined) ?? res.image ?? ''
  form.timeout = res.timeout

  // Map groupVersionKind
  if (res.groupVersionKind) {
    form.groupVersionKind = {
      kind: res.groupVersionKind.kind || WorkloadKind.Deployment,
      version: res.groupVersionKind.version || 'v1',
    }
  }

  // Map service configuration
  if (res.service) {
    form.service = {
      protocol: res.service.protocol || 'TCP',
      port: res.service.port || null,
      targetPort: res.service.targetPort || null,
      nodePort: res.service.nodePort || null,
      serviceType: res.service.serviceType || 'ClusterIP',
    }
  }

  // Map health check configuration
  if (res.liveness && res.liveness.path && res.liveness.port) {
    form.enableHealthCheck = true
    form.healthCheck = {
      path: res.liveness.path,
      port: res.liveness.port,
    }
  }

  // Regular users cannot select high priority; auto-downgrade to medium when cloning
  form.priority =
    isManager.value || store.isCurrentWorkspaceAdmin()
      ? res.priority
      : res.priority === 2
        ? 1
        : res.priority

  if (!isEdit.value && res.specifiedNodes?.length) {
    form.resourceType = 'nodes'
    form.nodeList = res.specifiedNodes
    form.nodesAffinity = res.nodesAffinity || 'required'
    clonedLastNodes.value = []
  } else {
    form.resourceType = 'replicas'
    form.nodesAffinity = ''
    const lastNodes = res.nodes?.length ? (res.nodes[res.nodes.length - 1] ?? []) : []
    clonedLastNodes.value = lastNodes
  }

  // resources changed to array, Infer uses first element
  const firstResource = res.resources?.[0] || res.resource || {}
  const { gpuName, rdmaResource, ...clearResource } = firstResource
  form.resource = clearResource
  form.resource.memory = firstResource?.memory?.replace(/Gi$/i, '') ?? ''
  form.resource.ephemeralStorage = firstResource?.ephemeralStorage?.replace(/Gi$/i, '') ?? ''

  form.envList = convertKeyValueMapToList(res.env)
  form.labelList = convertKeyValueMapToList(res.customerLabels)

  // Handle excludedNodes
  form.excludedNodes = res.excludedNodes ?? []

  // Handle secrets - clear during Clone/Resume, keep during Edit
  if (props.action === 'Edit' && res.secrets && res.secrets.length > 0) {
    form.secretIds = res.secrets.map((s: any) => s.id)
  } else if (props.action === 'Clone' || props.action === 'Resume') {
    form.secretIds = [] // Clear secrets during Clone/Resume so users can re-select
  }

  form.forceHostNetwork = res.forceHostNetwork ?? false

  if (props.action === 'Clone') {
    fetchWorkspaceOption()
  }
  await nextTick()
  ruleFormRef.value?.clearValidate()
}

const fetchNodes = async () => {
  const nodes = await getNodesList({
    workspaceId: store.currentWorkspaceId,
    limit: -1,
    brief: true,
  }).catch(() => ({ items: [] }))
  nodeOptions.value = (nodes?.items ?? []).map((n: any) => ({
    label: n.hostname ?? n.nodeName ?? n.nodeId ?? n.name,
    value: n.nodeId ?? n.name ?? n.hostname,
    available: Boolean(n.available),
  }))
  // Also populate excludedNodeOptions with the same data
  excludedNodeOptions.value = (nodes?.items ?? []).map((n: any) => ({
    nodeId: n.nodeId ?? n.name ?? n.hostname,
    available: Boolean(n.available),
    internalIP: n.internalIP,
  }))
}

const fetchNodesOnDropdown = async () => {
  if (nodesLoading.value) return
  nodesLoading.value = true
  try {
    await fetchNodes()
  } finally {
    nodesLoading.value = false
  }
}

// Filter excluded nodes based on search query
const filteredExcludedNodeOptions = computed(() => {
  if (!excludedNodesSearchQuery.value) {
    return excludedNodeOptions.value
  }
  const query = excludedNodesSearchQuery.value.toLowerCase()
  return excludedNodeOptions.value.filter(
    (n) =>
      n.nodeId.toLowerCase().includes(query) ||
      (n.internalIP && n.internalIP.toLowerCase().includes(query)),
  )
})

// Custom filter method to capture search query
const filterExcludedNodes = (query: string) => {
  excludedNodesSearchQuery.value = query
}

const fetchImage = async (tag?: string) => {
  const res = await getImagesList({ flat: true, tag })
  imageOptions.value = res ?? []
}

// Handle container port change - sync to service port and node port if they are empty
const handleContainerPortChange = (val: number) => {
  // Sync to service port if it's empty
  if (!form.service.port) {
    form.service.port = val
  }
  // Sync to node port if it's empty and NodePort is selected
  if (form.service.serviceType === 'NodePort' && !form.service.nodePort) {
    form.service.nodePort = val
  }
  // Sync to health check port if it's empty and health check is enabled
  if (form.enableHealthCheck && !form.healthCheck.port) {
    form.healthCheck.port = val
  }
}

// Watch service type change - sync targetPort to nodePort when switching to NodePort
watch(
  () => form.service.serviceType,
  (newType) => {
    // When switching to NodePort, sync targetPort to nodePort if nodePort is empty
    if (newType === 'NodePort' && !form.service.nodePort && form.service.targetPort) {
      form.service.nodePort = form.service.targetPort
    }
  },
)

// Watch health check enable change - sync targetPort to health check port when enabling
watch(
  () => form.enableHealthCheck,
  (newValue) => {
    // When enabling health check, sync targetPort to health check port if it's empty
    if (newValue && !form.healthCheck.port && form.service.targetPort) {
      form.healthCheck.port = form.service.targetPort
    }
  },
)

// Use composable to handle nodes paste functionality
const { handleSelectVisibleChange: handleNodesVisibleChange } = useSelectPaste({
  options: nodeOptions,
  modelValue: toRef(form, 'nodeList'),
  successMessagePrefix: 'Matched and selected',
  warningMessagePrefix: 'Could not find nodes',
})

// Use composable to handle excludedNodes paste functionality
const { handleSelectVisibleChange: handleExcludedNodesVisibleChange } = useSelectPaste({
  options: computed(() =>
    excludedNodeOptions.value.map((n) => ({
      label: n.nodeId,
      value: n.nodeId,
    })),
  ),
  modelValue: toRef(form, 'excludedNodes'),
  successMessagePrefix: 'Matched and excluded',
  warningMessagePrefix: 'Could not find nodes',
})

const fetchWlOptions = async () => {
  const res = await getWorkloadsList({
    phase: 'Pending,Running',
    userId: userStore.userId,
    workspaceId: store.currentWorkspaceId,
  })
  wlOptions.value = res?.items?.map((v: any) => ({
    label: v.displayName,
    value: v.workloadId,
  }))
}
const filterImageOptions = debounce(async (query: string) => {
  if (!query) {
    await fetchImage()
  } else {
    await fetchImage(query)
  }
}, 300)

watch(
  () => store.currentWorkspaceId,
  (cur) => {
    if (!pendingWorkspaceId.value || pendingWorkspaceId.value === cur) {
      pendingWorkspaceId.value = cur ?? ''
    }
  },
  { immediate: true },
)

// Helper: convert object to key-value list
const objectToKeyValueList = (obj: unknown) => {
  if (!obj || typeof obj !== 'object') return undefined
  return Object.entries(obj as Record<string, unknown>).map(([key, value]) => ({
    key,
    value: String(value),
  }))
}

// Helper: apply prefill data
const applyPrefillData = () => {
  if (!props.prefillData) return

  const data = props.prefillData

  // Basic field mapping
  form.displayName = String(data.displayName ?? form.displayName)
  form.description = String(data.description ?? form.description)
  form.entryPoint = String(data.entryPoint ?? form.entryPoint)
  form.image = String(data.image ?? form.image)

  // Environment variables and labels mapping
  form.envList = objectToKeyValueList(data.env) ?? form.envList
  form.labelList = objectToKeyValueList(data.labels) ?? form.labelList

  // Resource configuration mapping
  form.resource.cpu = String(data.cpu ?? form.resource.cpu)
  form.resource.memory = String(data.memory ?? form.resource.memory)
  form.resource.gpu = String(data.gpu ?? form.resource.gpu)
  form.resource.replica = Number(data.replica ?? form.resource.replica)
  form.resource.ephemeralStorage = data.ephemeralStorage
    ? String((data.ephemeralStorage as string).replace(/Gi$/i, ''))
    : form.resource.ephemeralStorage

  // Service configuration mapping
  if (data.service) {
    const serviceData = data.service as Record<string, any>
    form.service.protocol = String(serviceData.protocol ?? form.service.protocol)
    form.service.port = serviceData.port ?? form.service.port
    form.service.targetPort = serviceData.targetPort ?? form.service.targetPort
    form.service.serviceType = String(serviceData.serviceType ?? form.service.serviceType)
    if (serviceData.nodePort) {
      form.service.nodePort = serviceData.nodePort
    }
  }
}

const onOpen = async () => {
  showAdvanced.value = false
  cachedUseWorkspaceStorage.value = undefined
  clonedLastNodes.value = []
  pendingWorkspaceId.value = store.currentWorkspaceId ?? store.firstWorkspace ?? ''
  fetchFlavorAvail()
  fetchImage()
  fetchWlOptions()
  fetchSecrets()

  if (props.action !== 'Create') {
    setInitialFormValues()
  } else {
    ruleFormRef.value?.resetFields()
    Object.assign(form, initialForm())
    applyPrefillData()
  }

  await nextTick()
  if (props.action === 'Create') {
    setTimeout(() => ruleFormRef.value?.clearValidate(), 500)
  }
}
</script>

<style>
.el-drawer__header {
  padding: 12px 24px 4px;
  margin-bottom: 0;
}
.el-drawer__title {
  font-size: 18px;
  font-weight: 600;
}
.el-drawer__body {
  padding-bottom: 0;
}
</style>
<style scoped>
.drawer-body {
  overflow-y: auto;
}

/* Wrap each group in a card */
.section-card {
  background: var(--el-bg-color-overlay);
  border-radius: 10px;
  padding: 14px 16px 10px;
  margin-bottom: 20px;
  border: 1px solid var(--el-border-color-lighter);
  box-shadow:
    0 2px 8px rgba(0, 0, 0, 0.08),
    0 1px 3px rgba(0, 0, 0, 0.04);
}

/* Use stronger shadow in dark mode */
html.dark .section-card {
  border: 1px solid rgba(255, 255, 255, 0.03);
  box-shadow:
    0 12px 35px rgba(0, 0, 0, 0.55),
    0 0 0 1px rgba(0, 0, 0, 0.7);
}

.section-card:hover {
  box-shadow:
    0 4px 12px rgba(0, 0, 0, 0.12),
    0 2px 6px rgba(0, 0, 0, 0.06);
  transform: translateY(-1px);
  transition: all 0.16s ease-out;
}

html.dark .section-card:hover {
  box-shadow:
    0 14px 40px rgba(0, 0, 0, 0.55),
    0 0 1px rgba(0, 0, 0, 0.9);
}

/* Section title */
.section-header {
  display: flex;
  align-items: flex-start;
  gap: 8px;
  margin-bottom: 10px;
}
.section-bar {
  width: 4px;
  height: 18px;
  border-radius: 999px;
  margin-top: 2px;
  background-color: var(--safe-primary);
}
.section-title {
  font-size: var(--fs-subtitle);
  font-weight: 600;
  line-height: 1.2;
}
.section-subtitle {
  margin-top: 2px;
  font-size: 12px;
  color: var(--el-text-color-secondary);
}
.section-header--clickable {
  cursor: pointer;
}

/* Advanced toggle arrow */
.section-chevron {
  transition: transform 0.18s ease-out;
  font-size: 16px;
  color: var(--el-text-color-secondary);
}
.section-chevron.is-open {
  transform: rotate(90deg);
}

/* Leave some space at the top of advanced expanded content */
.advanced-body {
  margin-top: 4px;
}

/* Add some padding for labels/env section */
.kv-divider {
  margin: 4px 0 10px;
}
.kv-full {
  margin-bottom: 8px;
}
.kv-full :deep(.key-value-list-root) {
  width: 100%;
}

/* Node select wrapper */
.node-select-wrapper {
  display: flex;
  align-items: center;
  width: 100%;
}
.node-select-wrapper .el-select {
  flex: 1;
}

/* Drawer footer */
.drawer-footer {
  display: flex;
  justify-content: flex-end;
  gap: 12px;
  padding: 10px 24px;
  border-top: 1px solid var(--el-border-color-lighter);
}

/* Keep animation */
.fade-slide-enter-active,
.fade-slide-leave-active {
  transition: all 0.25s ease;
}
.fade-slide-enter-from,
.fade-slide-leave-to {
  opacity: 0;
  transform: translateY(-4px);
}
.rotate-180 {
  transform: rotate(180deg);
}
</style>
