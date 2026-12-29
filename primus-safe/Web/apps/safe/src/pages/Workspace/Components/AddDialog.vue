<template>
  <el-drawer
    :model-value="visible"
    :title="`${props.action} Workspace`"
    :close-on-click-modal="false"
    size="820px"
    direction="rtl"
    destroy-on-close
    append-to-body
    class="training-drawer"
    @close="emit('update:visible', false)"
    @open="onOpen"
  >
    <div class="drawer-body">
      <el-form
        ref="ruleFormRef"
        :model="form"
        label-width="120px"
        :rules="rules"
        :validate-on-rule-change="false"
      >
        <!-- ===== Basic Information ===== -->
        <div class="section-card">
          <div class="section-header">
            <div class="section-bar"></div>
            <div>
              <div class="section-title">{{ $t('workspace.pages_workspace_components_adddialog.basic_information_b0d5be39') }}</div>
              <div class="section-subtitle">{{ $t('workspace.pages_workspace_components_adddialog.name_description_and_cluster_assignment_4c723df7') }}</div>
            </div>
          </div>

          <el-row :gutter="16">
            <el-col :span="12">
              <el-form-item :label="$t('workspace.pages_workspace_components_adddialog.name_709a2322')" prop="name">
                <el-input v-model="form.name" :disabled="isEdit" />
              </el-form-item>
            </el-col>
            <el-col :span="12">
              <el-form-item :label="$t('workspace.pages_workspace_components_adddialog.cluster_d75dc68b')" prop="clusterId">
                <el-select v-model="form.clusterId" :placeholder="$t('workspace.pages_workspace_components_adddialog.please_select_cluster_a8d0824e')">
                  <el-option
                    v-for="item in store.items"
                    :key="item.clusterId"
                    :label="item.clusterId"
                    :value="item.clusterId"
                  />
                </el-select>
              </el-form-item>
            </el-col>
          </el-row>

          <el-form-item :label="$t('workspace.pages_workspace_components_adddialog.description_55f8ebc8')">
            <el-input v-model="form.description" :rows="2" type="textarea" />
          </el-form-item>

          <el-row :gutter="16">
            <el-col :span="12">
              <el-form-item :label="$t('workspace.pages_workspace_components_adddialog.node_flavor_f8481702')" prop="flavorId">
                <el-select v-model="form.flavorId" :placeholder="$t('workspace.pages_workspace_components_adddialog.please_select_flavor_name_3a7428ba')">
                  <el-option v-for="item in state.flavorOptions" :key="item" :label="item" :value="item" />
                </el-select>
              </el-form-item>
            </el-col>
            <el-col :span="12">
              <el-form-item :label="$t('workspace.pages_workspace_components_adddialog.image_secret_7d83112a')">
                <el-select
                  v-model="form.imageSecretIds"
                  multiple
                  clearable
                  :placeholder="$t('workspace.pages_workspace_components_adddialog.please_select_image_secret_s_b329e13e')"
                >
                  <el-option
                    v-for="item in state.imageSecretOptions"
                    :key="item"
                    :label="item"
                    :value="item"
                  />
                </el-select>
              </el-form-item>
            </el-col>
          </el-row>

          <el-form-item :label="$t('workspace.pages_workspace_components_adddialog.managers_4f7b3cfa')" v-if="isEdit">
            <el-select v-model="form.managers" filterable :placeholder="$t('workspace.pages_workspace_components_adddialog.please_select_managers_4b751901')" multiple>
              <el-option
                v-for="item in state.userOptions"
                :key="item.id"
                :label="item.name"
                :value="item.id"
              />
            </el-select>
          </el-form-item>
        </div>

        <!-- ===== Scheduling & Policy ===== -->
        <div class="section-card">
          <div class="section-header">
            <div class="section-bar"></div>
            <div>
              <div class="section-title">{{ $t('workspace.pages_workspace_components_adddialog.scheduling_policy_fa2e346b') }}</div>
              <div class="section-subtitle">{{ $t('workspace.pages_workspace_components_adddialog.scopes_resource_limits_and_access_policy_ab83d54c') }}</div>
            </div>
          </div>

          <el-form-item :label="$t('workspace.pages_workspace_components_adddialog.scopes_c23540e5')" prop="scopes">
            <el-checkbox-group v-model="form.scopes">
              <el-checkbox v-for="item in SCOPES_KEYS" :key="item" :label="item" :value="item" />
            </el-checkbox-group>
          </el-form-item>

          <el-form-item :label="$t('workspace.pages_workspace_components_adddialog.max_runtime_ab21a84d')" v-if="selectedScopes.length">
            <div class="limit-entries">
              <div v-for="scope in runtimeConfiguredScopes" :key="scope" class="limit-row">
                <el-tag closable effect="plain" @close="removeRuntimeScope(scope)">{{ scope }}</el-tag>
                <el-input-number
                  v-model="form.maxRuntime[scope]"
                  :min="0"
                  :step="1"
                  :precision="0"
                  controls-position="right"
                  :placeholder="$t('workspace.pages_workspace_components_adddialog.hours_5aedee09')"
                  size="small"
                  class="limit-input"
                />
                <span class="limit-unit">{{ $t('workspace.pages_workspace_components_adddialog.h_27d5482e') }}</span>
              </div>
              <el-dropdown v-if="runtimeAvailableScopes.length" trigger="click" @command="addRuntimeScope">
                <el-button size="small" text type="primary">{{ $t('workspace.pages_workspace_components_adddialog.add_109b936a') }}</el-button>
                <template #dropdown>
                  <el-dropdown-menu>
                    <el-dropdown-item v-for="s in runtimeAvailableScopes" :key="s" :command="s">{{ s }}</el-dropdown-item>
                  </el-dropdown-menu>
                </template>
              </el-dropdown>
            </div>
          </el-form-item>

          <el-form-item :label="$t('workspace.pages_workspace_components_adddialog.idle_time_b69171e1')" v-if="selectedScopes.length">
            <div class="limit-entries">
              <div v-for="scope in idleTimeConfiguredScopes" :key="scope" class="limit-row">
                <el-tag closable effect="plain" @close="removeIdleTimeScope(scope)">{{ scope }}</el-tag>
                <el-input-number
                  v-model="form.idleTime[scope]"
                  :min="0"
                  :step="5"
                  :precision="0"
                  controls-position="right"
                  :placeholder="$t('workspace.pages_workspace_components_adddialog.minutes_be2e2bb6')"
                  size="small"
                  class="limit-input"
                />
                <span class="limit-unit">{{ $t('workspace.pages_workspace_components_adddialog.min_b6c935d4') }}</span>
              </div>
              <el-dropdown v-if="idleTimeAvailableScopes.length" trigger="click" @command="addIdleTimeScope">
                <el-button size="small" text type="primary">{{ $t('workspace.pages_workspace_components_adddialog.add_109b936a') }}</el-button>
                <template #dropdown>
                  <el-dropdown-menu>
                    <el-dropdown-item v-for="s in idleTimeAvailableScopes" :key="s" :command="s">{{ s }}</el-dropdown-item>
                  </el-dropdown-menu>
                </template>
              </el-dropdown>
            </div>
          </el-form-item>

          <el-row :gutter="16">
            <el-col :span="12">
              <el-form-item :label="$t('workspace.pages_workspace_components_adddialog.replica_7a1b287d')" prop="replica">
                <el-input v-model.number="form.replica" />
              </el-form-item>
            </el-col>
            <el-col :span="12">
              <el-form-item :label="$t('workspace.pages_workspace_components_adddialog.queue_policy_e7f3a75e')" prop="queuePolicy">
                <el-select v-model="form.queuePolicy" :placeholder="$t('workspace.pages_workspace_components_adddialog.please_select_queue_policy_ab31bf71')">
                  <el-option :label="$t('workspace.pages_workspace_components_adddialog.fifo_132fa939')" value="fifo" />
                  <el-option :label="$t('workspace.pages_workspace_components_adddialog.balance_8dfa30e0')" value="balance" />
                </el-select>
              </el-form-item>
            </el-col>
          </el-row>

          <el-row :gutter="16">
            <el-col :span="12">
              <el-form-item :label="$t('workspace.pages_workspace_components_adddialog.preemption_28e3bb18')" label-width="150px">
                <el-switch v-model="form.enablePreempt" />
              </el-form-item>
            </el-col>
            <el-col :span="12">
              <el-form-item :label="$t('workspace.pages_workspace_components_adddialog.default_accessible_10d7094f')" label-width="150px">
                <el-switch v-model="form.isDefault" />
              </el-form-item>
            </el-col>
          </el-row>
        </div>

        <!-- ===== Volumes ===== -->
        <div class="section-card">
          <div class="section-header">
            <div class="section-bar"></div>
            <div class="flex-1 flex items-center justify-between">
              <div>
                <div class="section-title">{{ $t('workspace.pages_workspace_components_adddialog.volumes_39c0ee03') }}</div>
                <div class="section-subtitle">{{ $t('workspace.pages_workspace_components_adddialog.persistent_storage_configuration_8b701630') }}</div>
              </div>
              <el-space wrap>
                <el-button size="small" @click="addVolume('pfs')">{{ $t('workspace.pages_workspace_components_adddialog.pfs_0b5ea72f') }}</el-button>
                <el-button size="small" @click="addVolume('hostpath')">{{ $t('workspace.pages_workspace_components_adddialog.hostpath_29ba1310') }}</el-button>
              </el-space>
            </div>
          </div>

          <el-card v-for="(v, i) in form.volumes" :key="v.uid" class="volume-card mb-3">
            <template #header>
              <div class="flex items-center justify-between">
                <div>
                  <b>{{ v.type?.toUpperCase() }}</b>
                  <span class="text-gray-500 ml-2">#{{ i + 1 }}</span>
                </div>
                <el-button type="danger" link @click="removeVolume(i)">{{ $t('workspace.pages_workspace_components_adddialog.remove_e963907d') }}</el-button>
              </div>
            </template>

            <el-form-item
              :prop="`volumes.${i}.mountPath`"
              :rules="[{ required: true, message: 'mountPath is required', trigger: 'blur' }]"
              :label="$t('workspace.pages_workspace_components_adddialog.mount_path_cd854720')"
            >
              <el-input v-model="v.mountPath" :disabled="v.disabled" />
            </el-form-item>

            <template v-if="v.type === 'hostpath'">
              <el-form-item
                :prop="`volumes.${i}.hostPath`"
                :rules="[{ required: true, message: 'hostPath is required', trigger: 'blur' }]"
                :label="$t('workspace.pages_workspace_components_adddialog.host_path_a56cdc31')"
              >
                <el-input v-model="v.hostPath" :disabled="v.disabled" />
              </el-form-item>
            </template>

            <template v-else>
              <el-form-item
                :prop="`volumes.${i}.capacity`"
                :rules="[{ required: true, message: 'capacity is required', trigger: 'blur' }]"
                :label="$t('workspace.pages_workspace_components_adddialog.capacity_45bd908d')"
              >
                <el-input v-model="v.capacity" :disabled="v.disabled">
                  <template #append>
                    <el-select v-model="v.capacityAppend" :placeholder="$t('workspace.pages_workspace_components_adddialog.select_85982229')" style="width: 85px">
                      <el-option v-for="u in CAP_UNITS" :key="u" :label="u" :value="u" />
                    </el-select>
                  </template>
                </el-input>
              </el-form-item>

              <el-form-item
                :prop="`volumes.${i}.provisioningStrategy`"
                :label="$t('workspace.pages_workspace_components_adddialog.strategy_69fb26dd')"
              >
                <el-segmented
                  class="form-seg"
                  v-model="v.provisioningStrategy"
                  :options="['storageClass', 'PV Selector']"
                  :disabled="v.disabled"
                />
              </el-form-item>

              <el-form-item
                v-if="v.provisioningStrategy === 'storageClass'"
                :prop="`volumes.${i}.storageClass`"
                :rules="[{ required: true, message: 'storageClass is required', trigger: 'blur' }]"
                :label="$t('workspace.pages_workspace_components_adddialog.storage_class_5a021cba')"
              >
                <el-input v-model="v.storageClass" :disabled="v.disabled" />
              </el-form-item>

              <el-form-item
                v-else
                :prop="`volumes.${i}.selectorKV`"
                :rules="[{ required: true, message: 'selector is required', trigger: 'blur' }]"
                :label="$t('workspace.pages_workspace_components_adddialog.pv_selector_36ebfe83')"
              >
                <div class="flex gap-2 w-full items-center" v-if="v.selectorKV">
                  <el-input
                    v-model="v.selectorKV.key"
                    :placeholder="$t('workspace.pages_workspace_components_adddialog.label_key_0433e6af')"
                    :disabled="v.disabled"
                  />
                  <el-input
                    v-model="v.selectorKV.value"
                    :placeholder="$t('workspace.pages_workspace_components_adddialog.label_value_70f3598e')"
                    :disabled="v.disabled"
                  />
                  <el-tooltip
                    :content="$t('workspace.pages_workspace_components_adddialog.selector_is_a_label_query_over_volumes_to_03a91fe8')"
                    placement="top"
                  >
                    <el-icon><InfoFilled /></el-icon>
                  </el-tooltip>
                </div>
              </el-form-item>

              <el-form-item :label="$t('workspace.pages_workspace_components_adddialog.sub_path_1edf2e64')" :prop="`volumes.${i}.subPath`">
                <el-input v-model="v.subPath" :disabled="v.disabled" />
              </el-form-item>
            </template>

            <el-row :gutter="16">
              <el-col :span="16">
                <el-form-item :label="$t('workspace.pages_workspace_components_adddialog.access_mode_de2580d4')" :prop="`volumes.${i}.accessMode`">
                  <el-select v-model="v.accessMode" style="width: 220px" :disabled="v.disabled">
                    <el-option :label="$t('workspace.pages_workspace_components_adddialog.readwriteonce_020d271a')" value="ReadWriteOnce" />
                    <el-option :label="$t('workspace.pages_workspace_components_adddialog.readonlymany_c255376e')" value="ReadOnlyMany" />
                    <el-option :label="$t('workspace.pages_workspace_components_adddialog.readwritemany_7a4dd112')" value="ReadWriteMany" />
                    <el-option :label="$t('workspace.pages_workspace_components_adddialog.readwriteoncepod_77ff1c25')" value="ReadWriteOncePod" />
                  </el-select>
                </el-form-item>
              </el-col>
              <el-col :span="8">
                <el-form-item :label="$t('workspace.pages_workspace_components_adddialog.user_dir_4b4b6161')" :prop="`volumes.${i}.enableUserDir`">
                  <el-switch v-model="v.enableUserDir" :disabled="v.disabled" />
                </el-form-item>
              </el-col>
            </el-row>
          </el-card>

          <el-empty v-if="!form.volumes.length" :description="$t('workspace.pages_workspace_components_adddialog.no_volumes_added_fdf1dbb1')" :image-size="48" />
        </div>
      </el-form>
    </div>

    <template #footer>
      <div class="drawer-footer">
        <el-button @click="emit('update:visible', false)">{{ $t('workspace.pages_workspace_components_adddialog.cancel_77dfd213') }}</el-button>
        <el-button type="primary" @click="onSubmit(ruleFormRef)">{{ $t('workspace.pages_workspace_components_adddialog.confirm_04a21221') }}</el-button>
      </div>
    </template>
  </el-drawer>
</template>

<script lang="ts" setup>import { uiText as localizeUiText } from '@/i18n/locale'

import { defineProps, defineEmits, reactive, onMounted, ref, computed, nextTick, watch } from 'vue'
import { getNodeFlavors, getSecrets } from '@/services'
import type { FlavorOptionsType } from '@/services'
import type {
  Volume,
  VolumeType,
  QueuePolicy,
  UserSelfData,
  CapUnit,
  PersistentVolumeResponse,
  PvPrefill,
  SelectorKV,
  UserT,
  VolumeWithStrategy,
  PfsVolumeWithStrategy,
} from '@/services'
import {
  addWorkspace,
  editWorkspace,
  getPersistentVolumes,
  getWorkspaceDetail,
  SCOPES_KEYS,
} from '@/services'
import { getUserDataList } from '@/services/login'
import { type FormInstance, type FormRules, ElMessage } from 'element-plus'
import { InfoFilled } from '@element-plus/icons-vue'
import { useClusterStore } from '@/stores/cluster'

const props = defineProps<{
  visible: boolean
  action: string
  wsid: string
}>()
const emit = defineEmits(['update:visible', 'success'])
const isEdit = computed(() => props.action === 'Edit')

const store = useClusterStore()

const state = reactive({
  flavorOptions: [] as string[],
  imageSecretOptions: [] as string[],
  userOptions: [] as UserT[],
  pvPrefill: null as PvPrefill | null,
})
const initialForm = reactive({
  name: '',
  description: '',
  clusterId: '',
  imageSecretIds: [],
  flavorId: '',
  replica: undefined,
  queuePolicy: 'fifo' as QueuePolicy,
  enablePreempt: false,
  isDefault: false,
  managers: [],
  volumes: [] as Volume[],
  scopes: ['Train', 'Infer', 'Authoring'],
  maxRuntime: {} as Record<string, number | undefined>,
  idleTime: {} as Record<string, number | undefined>,
})

const form = reactive({ ...initialForm })

const ruleFormRef = ref<FormInstance>()
const rules = reactive<FormRules>({
  flavorId: [{ required: true, message: 'Please select flavor name', trigger: 'change' }],
  scopes: [{ required: true, message: 'Please select scope', trigger: 'change' }],
  clusterId: [{ required: true, message: 'Please select cluster', trigger: 'change' }],
  name: [{ required: true, message: 'Please input workspace name', trigger: 'change' }],
})

const newVolume = (t: VolumeType): Volume => {
  if (t === 'hostpath') {
    return {
      uid: Date.now().toString(),
      type: 'hostpath',
      mountPath: '',
      hostPath: '',
      accessMode: 'ReadWriteMany',
      enableUserDir: false,
    }
  }
  return {
    uid: Date.now().toString(),
    type: t,
    mountPath: '',
    subPath: '',
    capacity: '',
    capacityAppend: 'Pi',
    storageClass: '',
    accessMode: 'ReadWriteMany',
    enableUserDir: false,
    provisioningStrategy: 'storageClass',
    selectorKV: { key: '', value: '' },
  }
}

const addVolume = (t: VolumeType) => {
  const volume = newVolume(t)
  form.volumes.push(volume)
}

const removeVolume = (i: number) => {
  form.volumes.splice(i, 1)
}

const toOneRecord = (kv?: SelectorKV): Record<string, string> | undefined => {
  const k = kv?.key?.trim()
  const v = kv?.value?.trim()
  if (!k || !v) return undefined
  return { [k]: v }
}
const toOneKV = (rec?: Record<string, string>) => {
  const [k, v] = Object.entries(rec ?? {})[0] ?? []
  return k && v ? { key: k, value: v } : undefined
}

const onSubmit = async (formEl: FormInstance | undefined) => {
  if (!formEl) return
  try {
    await formEl.validate()

    const volumesPayload = form.volumes?.map(({ uid, ...rest }) => {
      const clone = { ...rest }

      if (clone.type !== 'hostpath' && clone.capacity) {
        clone.capacity = `${clone.capacity}${clone.capacityAppend ?? 'Pi'}`
      }

      // Format selectorKV and handle extra fields
      if (clone.type !== 'hostpath' && clone.provisioningStrategy === 'PV Selector') {
        clone.selector = toOneRecord(clone.selectorKV)
        clone.storageClass = ''
      } else if (clone.type !== 'hostpath' && clone.provisioningStrategy === 'storageClass') {
        clone.selector = undefined
      }

      delete (clone as any).provisioningStrategy
      delete (clone as any).selectorKV
      delete (clone as any).capacityAppend
      delete (clone as any).disabled

      return clone
    }) as unknown as Volume[]

    const maxRuntime: Record<string, number> = {}
    runtimeConfiguredScopes.value.forEach((scope) => {
      const value = form.maxRuntime?.[scope]
      if (typeof value === 'number' && Number.isFinite(value)) {
        maxRuntime[scope] = value
      }
    })

    const idleTime: Record<string, string> = {}
    idleTimeConfiguredScopes.value.forEach((scope) => {
      const value = form.idleTime?.[scope]
      if (typeof value === 'number' && Number.isFinite(value) && value > 0) {
        idleTime[scope] = minutesToGoDuration(value)
      }
    })

    const { managers, ...payload } = form

    if (!isEdit.value) {
      await addWorkspace({
        ...payload,
        volumes: volumesPayload,
        maxRuntime,
        idleTime,
      })
      ElMessage({ message: localizeUiText("Create successful"), type: 'success' })
    } else {
      const { name: _n, ...payload } = form
      if (!props.wsid) return
      await editWorkspace(props.wsid, { ...payload, volumes: volumesPayload, maxRuntime, idleTime })
      ElMessage({ message: localizeUiText("Edit successful"), type: 'success' })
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
  }
}

// Parse and split capacity return value into val + unit
const CAP_UNITS: CapUnit[] = ['Pi', 'Ti', 'Gi']
const parseCapacity = (raw?: string): { val: string; unit: CapUnit } => {
  if (!raw) return { val: '', unit: 'Pi' }
  const s = String(raw).trim()

  // Match: number (including decimal) + optional space + unit (Gi/Ti/Pi), case-insensitive
  const m = s.match(/^(\d+(?:\.\d+)?)(?:\s*)(Gi|Ti|Pi)?$/i)

  if (!m) {
    // Invalid format: treat all as value, default Pi
    return { val: s.replace(/[^\d.]/g, ''), unit: 'Pi' }
  }

  const val = m[1]
  const unit = m[2] ?? 'Pi'
  const unitNorm = (unit[0].toUpperCase() + unit.slice(1).toLowerCase()) as CapUnit
  return { val, unit: CAP_UNITS.includes(unitNorm) ? unitNorm : 'Pi' }
}

const setInitialFormValues = async () => {
  if (!props.wsid) return

  const res = await getWorkspaceDetail(props.wsid)

  form.name = res.workspaceName
  form.scopes = res.scopes
  form.clusterId = res.clusterId
  form.description = res.description
  form.flavorId = res.flavorId
  form.imageSecretIds = res.imageSecretIds
  form.replica = res.targetNodeCount
  form.queuePolicy = res.queuePolicy
  form.enablePreempt = res.enablePreempt
  form.isDefault = res.isDefault
  form.managers = res.managers?.map((v: any) => v.id)
  form.maxRuntime = res.maxRuntime ?? {}

  // Parse idleTime from Go duration strings to minutes
  const rawIdleTime = (res as any).idleTime ?? {}
  const parsedIdleTime: Record<string, number | undefined> = {}
  for (const [scope, dur] of Object.entries(rawIdleTime)) {
    parsedIdleTime[scope] = goDurationToMinutes(dur as string)
  }
  form.idleTime = parsedIdleTime

  form.volumes = (res.volumes ?? []).map((v: any) => {
    if (v.type === 'hostpath')
      return {
        ...v,
        disabled: !!v.id, // Edit mode: existing volumes are read-only
      }

    // Parse capacity -> capacity + capacityAppend
    const { val, unit } = parseCapacity(v.capacity)

    const hasSelector = v.selector && Object.keys(v.selector).length > 0

    return {
      ...v,
      capacity: val,
      capacityAppend: unit,
      provisioningStrategy: hasSelector ? 'PV Selector' : 'storageClass',
      selectorKV: hasSelector ? toOneKV(v.selector) : undefined,
      disabled: !!v.id,
    }
  })
}

async function loadPersistentVolumes() {
  if (!props.wsid) return
  try {
    const res = (await getPersistentVolumes(props.wsid)) as PersistentVolumeResponse
    const first = res?.items?.[0]
    if (!first) {
      state.pvPrefill = null
      return
    }

    const [key, value] = Object.entries(first.labels ?? {})[0] ?? []
    const { val, unit } = parseCapacity(first.capacity?.storage)
    state.pvPrefill = {
      storageClassName: first.storageClassName,
      labelKV: key && value ? { key, value } : undefined,
      capacity: val ? { value: val, unit } : undefined,
      accessMode: first.accessModes?.[0],
    }
  } catch {
    state.pvPrefill = null
  }
}

function isEditableNewPfs(v: VolumeWithStrategy): v is PfsVolumeWithStrategy {
  return isEdit.value && v?.type === 'pfs' && !v?.disabled
}

function applyPvPrefill(v: VolumeWithStrategy) {
  if (!isEditableNewPfs(v) || !state.pvPrefill) return

  const prefill = state.pvPrefill
  const capacityPrefill = prefill.capacity
  const shouldFillCapacity = !v.capacity && !!capacityPrefill
  v.capacity = shouldFillCapacity ? capacityPrefill.value : v.capacity
  v.capacityAppend = shouldFillCapacity ? capacityPrefill.unit : v.capacityAppend
  v.accessMode = !v.accessMode && prefill.accessMode ? prefill.accessMode : v.accessMode

  const isSelector = v.provisioningStrategy === 'PV Selector'
  const isStorageClass = v.provisioningStrategy === 'storageClass'
  const hasSelector = v.selectorKV?.key || v.selectorKV?.value
  v.selectorKV =
    isSelector && !hasSelector && prefill.labelKV ? { ...prefill.labelKV } : v.selectorKV
  v.storageClass =
    isStorageClass && !v.storageClass && prefill.storageClassName
      ? prefill.storageClassName
      : v.storageClass
}
const initSelectOptions = async () => {
  const flavors = await getNodeFlavors()
  state.flavorOptions = flavors?.items?.map((item: FlavorOptionsType) => item.flavorId)
  const users = await getUserDataList()
  const imageSecrets = await getSecrets({ type: 'image' }).catch(() => ({ items: [] }))

  state.userOptions = users?.items?.map((item: UserSelfData) => ({ id: item.id, name: item.name }))
  form.flavorId = state.flavorOptions?.[0] ?? ''
  state.imageSecretOptions = (imageSecrets?.items ?? []).map(
    (s: any) => s.secretId ?? s.name ?? s.id,
  )
}

onMounted(async () => {
  initSelectOptions()
})

const onOpen = async () => {
  if (isEdit.value) {
    await setInitialFormValues()
    await loadPersistentVolumes()
  } else {
    ruleFormRef.value?.resetFields()
    Object.assign(form, initialForm)
    initSelectOptions()
  }
  await nextTick()
}

const selectedScopes = computed(() => form.scopes ?? [])

// Max Runtime: append-style helpers
const runtimeConfiguredScopes = computed(() =>
  selectedScopes.value.filter((s) => s in form.maxRuntime),
)
const runtimeAvailableScopes = computed(() =>
  selectedScopes.value.filter((s) => !(s in form.maxRuntime)),
)
const addRuntimeScope = (scope: string) => {
  form.maxRuntime[scope] = undefined
}
const removeRuntimeScope = (scope: string) => {
  delete form.maxRuntime[scope]
}

// Idle Time: append-style helpers
const idleTimeConfiguredScopes = computed(() =>
  selectedScopes.value.filter((s) => s in form.idleTime),
)
const idleTimeAvailableScopes = computed(() =>
  selectedScopes.value.filter((s) => !(s in form.idleTime)),
)
const addIdleTimeScope = (scope: string) => {
  form.idleTime[scope] = 15
}
const removeIdleTimeScope = (scope: string) => {
  delete form.idleTime[scope]
}

// Convert minutes (number) to Go duration string: 15 → "0h15m", 90 → "1h30m"
const minutesToGoDuration = (minutes: number): string => {
  const h = Math.floor(minutes / 60)
  const m = minutes % 60
  return `${h}h${m}m`
}

// Convert Go duration string to minutes: "0h15m0s" → 15, "1h30m0s" → 90
const goDurationToMinutes = (dur: string): number | undefined => {
  if (!dur) return undefined
  const hMatch = dur.match(/(\d+)h/)
  const mMatch = dur.match(/(\d+)m/)
  const h = hMatch ? parseInt(hMatch[1], 10) : 0
  const m = mMatch ? parseInt(mMatch[1], 10) : 0
  return (h * 60 + m) || undefined
}

// Watch volumes strategy and KV changes
watch(
  () => form.volumes,
  (vols: VolumeWithStrategy[]) => {
    if (!Array.isArray(vols)) return
    vols.forEach((v: VolumeWithStrategy) => {
      if (v.provisioningStrategy === 'PV Selector') {
        if (!v.selectorKV) v.selectorKV = { key: '', value: '' } as SelectorKV
        v.storageClass = ''
      } else if (v.provisioningStrategy === 'storageClass') {
        v.selector = undefined
        v.selectorKV = undefined
      }
      applyPvPrefill(v)
    })
  },
  { deep: true, immediate: true },
)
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
  font-size: 15px;
  font-weight: 600;
  line-height: 1.2;
}

.section-subtitle {
  margin-top: 2px;
  font-size: 12px;
  color: var(--el-text-color-secondary);
}

.volume-card {
  border: 1px solid var(--el-border-color-lighter);
  border-radius: 8px;
}

.drawer-footer {
  display: flex;
  justify-content: flex-end;
  gap: 12px;
  padding: 10px 24px;
  border-top: 1px solid var(--el-border-color-lighter);
}

.limit-entries {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 8px;
}

.limit-row {
  display: inline-flex;
  align-items: center;
  gap: 4px;
}

.limit-input {
  width: 100px;
}

.limit-unit {
  font-size: 12px;
  color: var(--el-text-color-secondary);
}
</style>
