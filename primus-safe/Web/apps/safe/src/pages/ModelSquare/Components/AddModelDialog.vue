<template>
  <el-dialog
    v-model="visible"
    :title="$t('modelsquare.pages_modelsquare_components_addmodeldialog.create_model_c36fd3ed')"
    :close-on-click-modal="false"
    width="820"
    destroy-on-close
    @close="handleClose"
  >
    <el-form
      ref="formRef"
      :model="form"
      :rules="currentRules"
      label-width="auto"
      style="max-width: 800px"
      class="p-y-3 p-x-5"
    >
      <!-- Access Mode Tabs -->
      <el-segmented
        v-model="form.accessMode"
        :options="accessModeOptions"
        class="m-b-6 form-seg"
        @change="handleAccessModeChange"
      />

      <!-- ═══ Hugging Face ═══ -->
      <template v-if="form.accessMode === 'local'">
        <el-form-item :label="$t('modelsquare.pages_modelsquare_components_addmodeldialog.hugging_face_url_2f996abe')" prop="sourceUrl">
          <el-input
            v-model="form.sourceUrl"
            :placeholder="$t('modelsquare.pages_modelsquare_components_addmodeldialog.e_g_https_huggingface_co_qwen_qwen2_5_6862ff28')"
          />
        </el-form-item>

        <el-form-item :label="$t('modelsquare.pages_modelsquare_components_addmodeldialog.workspace_4ca0a75c')" prop="workspace">
          <el-select v-model="form.workspace" :placeholder="$t('modelsquare.pages_modelsquare_components_addmodeldialog.select_workspace_optional_e73ca688')" clearable class="w-full">
            <el-option
              v-for="ws in workspaceStore.items"
              :key="ws.workspaceId"
              :label="ws.workspaceName"
              :value="ws.workspaceId"
            />
          </el-select>
        </el-form-item>

        <VolumeSelector
          v-if="form.workspace"
          v-model="form.targetVolume"
          :volumes="currentVolumes"
        />

        <el-form-item :label="$t('modelsquare.pages_modelsquare_components_addmodeldialog.token_a1141eb9')">
          <el-input
            v-model="form.sourceToken"
            type="password"
            :placeholder="$t('modelsquare.pages_modelsquare_components_addmodeldialog.hf_token_for_private_models_4580e95b')"
            show-password
          />
        </el-form-item>
      </template>

      <!-- ═══ Remote API ═══ -->
      <template v-if="form.accessMode === 'remote_api'">
        <el-form-item :label="$t('modelsquare.pages_modelsquare_components_addmodeldialog.api_endpoint_e4c109a8')" prop="sourceUrl">
          <el-input v-model="form.sourceUrl" :placeholder="$t('modelsquare.pages_modelsquare_components_addmodeldialog.e_g_https_api_deepseek_com_v1_c46844b8')" />
        </el-form-item>

        <el-form-item :label="$t('modelsquare.pages_modelsquare_components_addmodeldialog.display_name_8d6b3481')" prop="displayName">
          <el-input v-model="form.displayName" :placeholder="$t('modelsquare.pages_modelsquare_components_addmodeldialog.e_g_deepseek_chat_5cb3e21d')" />
        </el-form-item>

        <el-form-item :label="$t('modelsquare.pages_modelsquare_components_addmodeldialog.description_55f8ebc8')">
          <el-input v-model="form.description" type="textarea" :rows="2" :placeholder="$t('modelsquare.pages_modelsquare_components_addmodeldialog.model_description_3d515a9a')" />
        </el-form-item>

        <el-form-item :label="$t('modelsquare.pages_modelsquare_components_addmodeldialog.icon_url_ec6361f2')">
          <el-input v-model="form.icon" :placeholder="$t('modelsquare.pages_modelsquare_components_addmodeldialog.e_g_https_example_com_icon_png_f777010c')" />
        </el-form-item>

        <el-form-item :label="$t('modelsquare.pages_modelsquare_components_addmodeldialog.label_74341e3c')">
          <el-input v-model="form.label" :placeholder="$t('modelsquare.pages_modelsquare_components_addmodeldialog.e_g_deepseek_1457cb18')" />
        </el-form-item>

        <TagsInput v-model="form.tags" />

        <div class="section-divider">
          <div class="section-bar" />
          <span class="section-title">{{ $t('modelsquare.pages_modelsquare_components_addmodeldialog.remote_api_configuration_b325faee') }}</span>
        </div>

        <el-form-item :label="$t('modelsquare.pages_modelsquare_components_addmodeldialog.model_68c2cc7f')" prop="modelName">
          <el-input v-model="form.modelName" :placeholder="$t('modelsquare.pages_modelsquare_components_addmodeldialog.enter_model_name_d8209716')" />
        </el-form-item>

        <el-form-item :label="$t('modelsquare.pages_modelsquare_components_addmodeldialog.api_key_47acd202')" prop="apiKey">
          <el-input v-model="form.apiKey" :placeholder="$t('modelsquare.pages_modelsquare_components_addmodeldialog.enter_api_key_d5c2f94e')" type="password" show-password />
        </el-form-item>
      </template>

      <!-- ═══ Existing Path (local_path) ═══ -->
      <template v-if="form.accessMode === 'local_path'">
        <el-form-item :label="$t('modelsquare.pages_modelsquare_components_addmodeldialog.display_name_8d6b3481')" prop="displayName">
          <el-input v-model="form.displayName" :placeholder="$t('modelsquare.pages_modelsquare_components_addmodeldialog.e_g_my_custom_llm_lowercase_no_spaces_b0636195')" />
          <div class="el-form-item__tip">{{ $t('modelsquare.pages_modelsquare_components_addmodeldialog.used_as_k8s_resource_name_prefix_only_lowercase_ea4ed834') }}</div>
        </el-form-item>

        <el-form-item :label="$t('modelsquare.pages_modelsquare_components_addmodeldialog.local_path_efbba572')" prop="localPath">
          <el-input v-model="form.localPath" :placeholder="$t('modelsquare.pages_modelsquare_components_addmodeldialog.e_g_shared_aig_models_my_custom_llm_6b4dd8c1')" />
        </el-form-item>

        <el-form-item :label="$t('modelsquare.pages_modelsquare_components_addmodeldialog.workspace_4ca0a75c')">
          <el-select v-model="form.workspace" :placeholder="$t('modelsquare.pages_modelsquare_components_addmodeldialog.public_all_workspaces_3d166d17')" clearable class="w-full">
            <el-option
              v-for="ws in workspaceStore.items"
              :key="ws.workspaceId"
              :label="ws.workspaceName"
              :value="ws.workspaceId"
            />
          </el-select>
        </el-form-item>

        <el-collapse v-model="showOptionalFields" class="m-t-2 m-b-4">
          <el-collapse-item :title="$t('modelsquare.pages_modelsquare_components_addmodeldialog.optional_metadata_19e770b9')" name="optional">
            <el-form-item :label="$t('modelsquare.pages_modelsquare_components_addmodeldialog.model_name_78a99e3c')">
              <el-input v-model="form.modelName" :placeholder="$t('modelsquare.pages_modelsquare_components_addmodeldialog.e_g_my_team_my_custom_llm_0d201508')" />
            </el-form-item>

            <el-form-item :label="$t('modelsquare.pages_modelsquare_components_addmodeldialog.source_url_601856b5')">
              <el-input v-model="form.sourceUrl" :placeholder="$t('modelsquare.pages_modelsquare_components_addmodeldialog.e_g_https_huggingface_co_org_model_for_5f9280c4')" />
            </el-form-item>

            <el-form-item :label="$t('modelsquare.pages_modelsquare_components_addmodeldialog.icon_url_ec6361f2')">
              <el-input v-model="form.icon" :placeholder="$t('modelsquare.pages_modelsquare_components_addmodeldialog.e_g_https_example_com_icon_png_f777010c')" />
            </el-form-item>

            <el-form-item :label="$t('modelsquare.pages_modelsquare_components_addmodeldialog.label_74341e3c')">
              <el-input v-model="form.label" :placeholder="$t('modelsquare.pages_modelsquare_components_addmodeldialog.e_g_my_team_228d9478')" />
            </el-form-item>

            <TagsInput v-model="form.tags" />

            <el-form-item :label="$t('modelsquare.pages_modelsquare_components_addmodeldialog.max_tokens_0176faf6')">
              <el-input-number v-model="form.maxTokens" :min="1" :max="1048576" style="width: 200px" />
            </el-form-item>
          </el-collapse-item>
        </el-collapse>
      </template>

      <!-- ═══ Import from S3 (s3_sync) ═══ -->
      <template v-if="form.accessMode === 's3_sync'">
        <el-form-item :label="$t('modelsquare.pages_modelsquare_components_addmodeldialog.display_name_8d6b3481')" prop="displayName">
          <el-input v-model="form.displayName" :placeholder="$t('modelsquare.pages_modelsquare_components_addmodeldialog.e_g_imported_model_lowercase_no_spaces_ca25d1e9')" />
          <div class="el-form-item__tip">{{ $t('modelsquare.pages_modelsquare_components_addmodeldialog.used_as_k8s_resource_name_prefix_only_lowercase_ea4ed834') }}</div>
        </el-form-item>

        <el-form-item :label="$t('modelsquare.pages_modelsquare_components_addmodeldialog.s3_uri_0b025335')" prop="s3Uri">
          <el-input v-model="form.s3Uri" :placeholder="$t('modelsquare.pages_modelsquare_components_addmodeldialog.s3_my_bucket_models_llm_prefix_109be5b1')" />
          <div class="el-form-item__tip">{{ $t('modelsquare.pages_modelsquare_components_addmodeldialog.data_will_be_downloaded_directly_from_your_s3_77d10115') }}</div>
        </el-form-item>

        <el-form-item :label="$t('modelsquare.pages_modelsquare_components_addmodeldialog.workspace_4ca0a75c')" prop="workspace">
          <el-select v-model="form.workspace" :placeholder="$t('modelsquare.pages_modelsquare_components_addmodeldialog.select_workspace_9407e7ec')" clearable class="w-full" @change="handleWorkspaceChange">
            <el-option
              v-for="ws in workspaceStore.items"
              :key="ws.workspaceId"
              :label="ws.workspaceName"
              :value="ws.workspaceId"
            />
          </el-select>
        </el-form-item>

        <VolumeSelector
          v-if="form.workspace"
          v-model="form.targetVolume"
          :volumes="currentVolumes"
        />

        <el-form-item :label="$t('modelsquare.pages_modelsquare_components_addmodeldialog.subpath_dde0e20a')">
          <el-input v-model="form.targetSubpath" :placeholder="$t('modelsquare.pages_modelsquare_components_addmodeldialog.e_g_external_2026_optional_2996703b')" />
          <div class="el-form-item__tip">{{ $t('modelsquare.pages_modelsquare_components_addmodeldialog.final_path_volume_subpath_models_name_only_a_c84f8aa4') }}</div>
        </el-form-item>

        <el-collapse v-model="showS3Credentials" class="m-t-2 m-b-4">
          <el-collapse-item :title="$t('modelsquare.pages_modelsquare_components_addmodeldialog.s3_credentials_optional_43980129')" name="s3cred">
            <div class="el-form-item__tip m-b-4">{{ $t('modelsquare.pages_modelsquare_components_addmodeldialog.leave_empty_to_use_platform_s3_credentials_for_5ea56df4') }}</div>

            <el-row :gutter="16">
              <el-col :span="12">
                <el-form-item :label="$t('modelsquare.pages_modelsquare_components_addmodeldialog.access_key_id_5d850756')">
                  <el-input v-model="form.s3AccessKeyId" placeholder="AKIA..." />
                </el-form-item>
              </el-col>
              <el-col :span="12">
                <el-form-item :label="$t('modelsquare.pages_modelsquare_components_addmodeldialog.secret_access_key_c67584c2')">
                  <el-input v-model="form.s3SecretAccessKey" type="password" show-password :placeholder="$t('modelsquare.pages_modelsquare_components_addmodeldialog.secret_829ffb1a')" />
                </el-form-item>
              </el-col>
            </el-row>

            <el-row :gutter="16">
              <el-col :span="12">
                <el-form-item :label="$t('modelsquare.pages_modelsquare_components_addmodeldialog.region_0f217179')">
                  <el-input v-model="form.s3Region" :placeholder="$t('modelsquare.pages_modelsquare_components_addmodeldialog.e_g_us_west_2_a723b3da')" />
                </el-form-item>
              </el-col>
              <el-col :span="12">
                <el-form-item :label="s3EndpointRequired ? 'Endpoint *' : 'Endpoint'" prop="s3Endpoint">
                  <el-input v-model="form.s3Endpoint" :placeholder="$t('modelsquare.pages_modelsquare_components_addmodeldialog.e_g_https_s3_us_west_2_amazonaws_340ff788')" />
                </el-form-item>
              </el-col>
            </el-row>
          </el-collapse-item>
        </el-collapse>

        <el-collapse v-model="showOptionalFields" class="m-t-2 m-b-4">
          <el-collapse-item :title="$t('modelsquare.pages_modelsquare_components_addmodeldialog.optional_metadata_19e770b9')" name="optional">
            <el-form-item :label="$t('modelsquare.pages_modelsquare_components_addmodeldialog.icon_url_ec6361f2')">
              <el-input v-model="form.icon" :placeholder="$t('modelsquare.pages_modelsquare_components_addmodeldialog.e_g_https_example_com_icon_png_f777010c')" />
            </el-form-item>

            <el-form-item :label="$t('modelsquare.pages_modelsquare_components_addmodeldialog.label_74341e3c')">
              <el-input v-model="form.label" :placeholder="$t('modelsquare.pages_modelsquare_components_addmodeldialog.e_g_data_team_1ce322c2')" />
            </el-form-item>

            <TagsInput v-model="form.tags" />
          </el-collapse-item>
        </el-collapse>
      </template>
    </el-form>

    <template #footer>
      <el-button @click="handleClose">{{ $t('modelsquare.pages_modelsquare_components_addmodeldialog.cancel_77dfd213') }}</el-button>
      <el-button type="primary" @click="handleSubmit" :loading="submitting">{{ $t('modelsquare.pages_modelsquare_components_addmodeldialog.create_6e157c5d') }}</el-button>
    </template>
  </el-dialog>
</template>

<script setup lang="ts">import { uiText as localizeUiText } from '@/i18n/locale'

import { ref, reactive, computed, watch } from 'vue'
import { ElMessage } from 'element-plus'
import type { FormInstance, FormRules } from 'element-plus'
import { createModel } from '@/services/playground'
import type { CreateModelPayload } from '@/services/playground'
import { useWorkspaceStore } from '@/stores/workspace'
import type { WorkspaceVolume } from '@/services/base/type'
import TagsInput from './TagsInput.vue'
import VolumeSelector from './VolumeSelector.vue'

const props = defineProps<{ visible: boolean }>()
const emit = defineEmits(['update:visible', 'success'])

const formRef = ref<FormInstance>()
const submitting = ref(false)
const workspaceStore = useWorkspaceStore()
const showOptionalFields = ref<string[]>([])
const showS3Credentials = ref<string[]>([])

const visible = computed({
  get: () => props.visible,
  set: (val) => emit('update:visible', val),
})

const accessModeOptions = [
  { label: 'Hugging Face', value: 'local' },
  { label: 'Remote API', value: 'remote_api' },
  { label: 'Existing Path', value: 'local_path' },
  { label: 'Import from S3', value: 's3_sync' },
]

const initialForm = () => ({
  accessMode: 'local' as string,
  sourceUrl: '',
  sourceToken: '',
  workspace: '',
  displayName: '',
  description: '',
  icon: '',
  label: '',
  tags: [] as string[],
  modelName: '',
  apiKey: '',
  localPath: '',
  maxTokens: undefined as number | undefined,
  // S3 fields
  s3Uri: '',
  s3AccessKeyId: '',
  s3SecretAccessKey: '',
  s3Region: '',
  s3Endpoint: '',
  // Target volume
  targetVolume: '',
  targetSubpath: '',
})

const form = reactive(initialForm())

// Whether S3 endpoint is required (when AK/SK is provided)
const s3EndpointRequired = computed(() =>
  !!(form.s3AccessKeyId || form.s3SecretAccessKey),
)

// Get volumes for selected workspace
const currentVolumes = computed<WorkspaceVolume[]>(() => {
  if (!form.workspace) return []
  const ws = workspaceStore.items.find((i) => i.workspaceId === form.workspace)
  return ws?.volumes || []
})

// ── Validation rules per mode ──

const k8sNamePattern = /^[a-z0-9][a-z0-9._-]*$/
const s3UriPattern = /^s3:\/\/[a-zA-Z0-9][a-zA-Z0-9._\-/]*$/
const subpathPattern = /^[A-Za-z0-9._\-/]*$/

const baseRules: FormRules = {}

const localRules: FormRules = {
  sourceUrl: [{ required: true, message: 'Please enter Hugging Face URL', trigger: 'blur' }],
}

const remoteApiRules: FormRules = {
  sourceUrl: [{ required: true, message: 'Please enter API endpoint', trigger: 'blur' }],
  displayName: [{ required: true, message: 'Please enter display name', trigger: 'blur' }],
  modelName: [{ required: true, message: 'Please enter model name', trigger: 'blur' }],
  apiKey: [{ required: true, message: 'Please enter API key', trigger: 'blur' }],
}

const localPathRules: FormRules = {
  displayName: [
    { required: true, message: 'Please enter display name', trigger: 'blur' },
    { pattern: k8sNamePattern, message: 'Only lowercase letters, numbers, -, _, . allowed (must start with letter/number)', trigger: 'blur' },
  ],
  localPath: [{ required: true, message: 'Please enter local path', trigger: 'blur' }],
}

const s3SyncRules: FormRules = {
  displayName: [
    { required: true, message: 'Please enter display name', trigger: 'blur' },
    { pattern: k8sNamePattern, message: 'Only lowercase letters, numbers, -, _, . allowed (must start with letter/number)', trigger: 'blur' },
  ],
  s3Uri: [
    { required: true, message: 'Please enter S3 URI', trigger: 'blur' },
    { pattern: s3UriPattern, message: 'Must start with s3:// and contain valid characters only', trigger: 'blur' },
  ],
  s3Endpoint: [
    {
      validator: (_rule, _value, callback) => {
        if (s3EndpointRequired.value && !form.s3Endpoint) {
          callback(new Error('Endpoint is required when AK/SK is provided'))
        } else {
          callback()
        }
      },
      trigger: 'blur',
    },
  ],
}

const currentRules = computed<FormRules>(() => {
  switch (form.accessMode) {
    case 'local': return localRules
    case 'remote_api': return remoteApiRules
    case 'local_path': return localPathRules
    case 's3_sync': return s3SyncRules
    default: return baseRules
  }
})

const handleAccessModeChange = () => {
  formRef.value?.clearValidate()
}

const handleWorkspaceChange = () => {
  form.targetVolume = ''
}

// ── Build payload per mode ──

function buildPayload(): CreateModelPayload {
  switch (form.accessMode) {
    case 'local':
      return {
        source: {
          accessMode: 'local',
          url: form.sourceUrl,
          ...(form.sourceToken ? { token: form.sourceToken } : {}),
        },
        ...(form.workspace ? { workspace: form.workspace } : {}),
        ...(form.targetVolume ? { target: { volume: form.targetVolume } } : {}),
      }

    case 'remote_api':
      return {
        displayName: form.displayName,
        description: form.description || undefined,
        icon: form.icon || undefined,
        label: form.label || undefined,
        tags: form.tags.length ? form.tags : undefined,
        source: {
          accessMode: 'remote_api',
          url: form.sourceUrl,
          modelName: form.modelName,
          apiKey: form.apiKey,
        },
      }

    case 'local_path':
      return {
        displayName: form.displayName,
        description: form.description || undefined,
        icon: form.icon || undefined,
        label: form.label || undefined,
        tags: form.tags.length ? form.tags : undefined,
        maxTokens: form.maxTokens || undefined,
        origin: 'external',
        ...(form.workspace ? { workspace: form.workspace } : {}),
        source: {
          accessMode: 'local_path',
          localPath: form.localPath,
          modelName: form.modelName || undefined,
          url: form.sourceUrl || undefined,
        },
      }

    case 's3_sync': {
      const hasCredentials = !!(form.s3AccessKeyId && form.s3SecretAccessKey)
      const payload: CreateModelPayload = {
        displayName: form.displayName,
        icon: form.icon || undefined,
        label: form.label || undefined,
        tags: form.tags.length ? form.tags : undefined,
        origin: 'external',
        ...(form.workspace ? { workspace: form.workspace } : {}),
        source: {
          accessMode: 's3_sync',
          modelName: form.displayName,
        },
        s3Source: {
          uri: form.s3Uri,
          ...(hasCredentials
            ? {
                accessKeyId: form.s3AccessKeyId,
                secretAccessKey: form.s3SecretAccessKey,
                endpoint: form.s3Endpoint,
              }
            : {}),
          ...(form.s3Region ? { region: form.s3Region } : {}),
        },
      }
      if (form.targetVolume || form.targetSubpath) {
        payload.target = {
          ...(form.targetVolume ? { volume: form.targetVolume } : {}),
          ...(form.targetSubpath ? { subpath: form.targetSubpath } : {}),
        }
      }
      return payload
    }

    default:
      throw new Error('Unknown access mode')
  }
}

const handleSubmit = async () => {
  try {
    await formRef.value?.validate()
  } catch {
    return
  }

  // Additional cross-field validation for S3
  if (form.accessMode === 's3_sync') {
    if ((form.s3AccessKeyId || form.s3SecretAccessKey) && !(form.s3AccessKeyId && form.s3SecretAccessKey)) {
      ElMessage.error(localizeUiText("Access Key ID and Secret Access Key must be provided together"))
      return
    }
    if (form.targetSubpath && !subpathPattern.test(form.targetSubpath)) {
      ElMessage.error(localizeUiText("Subpath can only contain A-Za-z0-9._-/ and must not include \"..\" segments"))
      return
    }
    if (form.targetSubpath?.includes('..')) {
      ElMessage.error(localizeUiText("Subpath must not include \"..\" segments"))
      return
    }
  }

  submitting.value = true
  try {
    const payload = buildPayload()
    await createModel(payload)
    ElMessage.success(localizeUiText("Model created successfully"))
    emit('success')
    handleClose()
  } catch (error: any) {
    ElMessage.error(error?.message || localizeUiText("Failed to create model"))
  } finally {
    submitting.value = false
  }
}

const handleClose = () => {
  visible.value = false
  Object.assign(form, initialForm())
  formRef.value?.resetFields()
  showOptionalFields.value = []
  showS3Credentials.value = []
}
</script>

<style scoped lang="scss">
.section-divider {
  display: flex;
  align-items: center;
  gap: 8px;
  margin: 20px 0 16px;
}
.section-bar {
  width: 3px;
  height: 16px;
  border-radius: 2px;
  background: var(--safe-primary, var(--el-color-primary));
}
.section-title {
  font-weight: 600;
  font-size: 14px;
}
.el-form-item__tip {
  font-size: 12px;
  color: var(--el-text-color-secondary);
  margin-top: 4px;
  line-height: 1.4;
}
.w-full {
  width: 100%;
}
.m-b-6 {
  margin-bottom: 24px;
}
.m-b-4 {
  margin-bottom: 16px;
}
.m-t-2 {
  margin-top: 8px;
}
.p-y-3 {
  padding-top: 12px;
  padding-bottom: 12px;
}
.p-x-5 {
  padding-left: 20px;
  padding-right: 20px;
}
</style>
