<template>
  <el-dialog
    :model-value="visible"
    :title="`${props.action} Addon`"
    width="800"
    :close-on-click-modal="false"
    destroy-on-close
    @close="emit('update:visible', false)"
    @open="onOpen"
  >
    <el-alert v-if="isBuiltin" type="info" :closable="false" show-icon
      title="平台单实例组件：已安装时只关联现有 Release、保留配置，不重复安装或自动升级。删除此部署记录不会卸载组件。新安装需允许目标集群资源变更；点击部署只授权所选组件，不开启默认插件自动接管。" />
    <el-form
      ref="ruleFormRef"
      :model="form"
      :rules="rules"
      label-width="auto"
      class="p-5"
      style="max-width: 800px"
    >
      <!-- Section: Basic Information -->
      <div class="flex items-center m-b-4">
        <div class="w-1 hx-16 bg-[var(--safe-primary)] mr-2 rounded-sm"></div>
        <span class="fs-subtitle font-medium">{{ $t('addontemp.pages_addontemp_components_deploydialog.basic_information_b0d5be39') }}</span>
      </div>

      <el-form-item :label="$t('addontemp.pages_addontemp_components_deploydialog.addon_template_0704666c')" v-if="props.id">
        <div class="flex items-center gap-2">
          <el-tag type="info">{{ addonTemplateDisplayName(form.template) || '-' }}</el-tag>
          <el-tag v-if="detail?.version" type="success">{{ $t('addontemp.pages_addontemp_components_deploydialog.v_7a38d8cb') }}{{ detail?.version }}</el-tag>
        </div>
      </el-form-item>

      <el-form-item :label="$t('addontemp.pages_addontemp_components_deploydialog.cluster_d75dc68b')">
        <el-text type="primary">
          {{ isEdit ? curCluster || '-' : clusterStore.currentClusterId || '-' }}
        </el-text>
      </el-form-item>

      <el-form-item :label="$t('addontemp.pages_addontemp_components_deploydialog.template_3ec1ae06')" prop="template" v-if="canSelectTemplate">
        <el-select v-model="form.template" @change="onTemplateChange">
          <el-option v-for="v in tempOptions" :key="v" :label="addonTemplateDisplayName(v)" :value="v" />
        </el-select>
      </el-form-item>

      <el-form-item :label="$t('addontemp.pages_addontemp_components_deploydialog.release_name_838524d9')" prop="releaseName">
        <el-input
          v-model="form.releaseName"
          :disabled="isEdit || isBuiltin"
          :placeholder="$t('addontemp.pages_addontemp_components_deploydialog.e_g_gpu_driver_06ea08c0')"
          clearable
        />
      </el-form-item>

      <el-form-item :label="$t('addontemp.pages_addontemp_components_deploydialog.namespace_0449e100')">
        <el-input
          v-model="form.namespace"
          :disabled="isEdit || isBuiltin"
          :placeholder="$t('addontemp.pages_addontemp_components_deploydialog.input_a_namespace_c756aad3')"
          clearable
        />
      </el-form-item>

      <el-form-item :label="$t('addontemp.pages_addontemp_components_deploydialog.description_55f8ebc8')">
        <el-input v-model="form.description" :rows="2" type="textarea" clearable />
      </el-form-item>

      <!-- Section: values.yaml -->
      <div class="flex items-center m-b-4">
        <div class="w-1 hx-16 bg-[var(--safe-primary)] mr-2 rounded-sm"></div>
        <span class="fs-subtitle font-medium">YAML</span>
      </div>

      <el-form-item :label="$t('addontemp.pages_addontemp_components_deploydialog.values_048b0cb1')">
        <div class="w-full" v-loading="valuesLoading" element-loading-text="Loading values...">
          <div class="flex items-center justify-between mb-2">
            <el-text type="info"> {{ $t('addontemp.pages_addontemp_components_deploydialog.helm_values_yaml_values_replace_template_defaults_instead_43b3b978') }} </el-text>
            <div class="flex gap-2">
              <el-button link type="primary" :disabled="valuesLoading" @click="resetValues"> {{ $t('addontemp.pages_addontemp_components_deploydialog.reset_44c57abd') }} </el-button>
            </div>
          </div>
          <el-input
            v-model="form.values"
            type="textarea"
            :rows="20"
            :disabled="valuesLoading"
            placeholder="# key: value"
          />
        </div>
      </el-form-item>
    </el-form>

    <template #footer>
      <div class="dialog-footer">
        <el-button @click="emit('update:visible', false)">{{ $t('addontemp.pages_addontemp_components_deploydialog.cancel_77dfd213') }}</el-button>
        <el-button type="primary" :loading="submitting" @click="onSubmit(ruleFormRef)"> {{ $t('addontemp.pages_addontemp_components_deploydialog.confirm_04a21221') }} </el-button>
      </div>
    </template>
  </el-dialog>
</template>

<script lang="ts" setup>import { uiText as localizeUiText } from '@/i18n/locale'
import { addonTemplateDisplayName } from '@/utils/addonTemplateDisplay'

import { defineProps, defineEmits, reactive, ref, nextTick, computed } from 'vue'
import { ElMessage, ElMessageBox, type FormInstance, type FormRules } from 'element-plus'
import { useClusterStore } from '@/stores/cluster'
import {
  createAddon,
  getAddontempDetail,
  type AddonTemplateDetail,
  getAddonDetail,
  type AddonDetailData,
  getAddontemps,
  type AddonTemp,
  editAddon,
} from '@/services'

const clusterStore = useClusterStore()

const props = defineProps<{
  visible: boolean
  id?: string
  name?: string
  action: string
}>()

const isEdit = computed(() => props.action === 'Edit')
const canSelectTemplate = computed(() => !props.id)
const detail = ref<AddonTemplateDetail | null>(null)
const builtinComponents: Record<string, { release: string; namespace: string }> = {
  'builtin://node-agent': { release: 'node-agent', namespace: 'primus-safe' },
  'builtin://training-analysis': { release: 'training-analysis', namespace: 'primus-safe' },
  'builtin://training-notification': { release: 'training-notification', namespace: 'training-notification-system' },
}
const builtinComponent = computed(() => builtinComponents[detail.value?.url || ''])
const isBuiltin = computed(() => !!builtinComponent.value)
const tempOptions = ref([] as string[])
const curCluster = ref('')

const emit = defineEmits(['update:visible', 'success'])

/** Form */
const form = reactive({
  releaseName: '',
  template: '',
  namespace: 'default',
  values: '',
  description: '',
})

/** Validation */
// const nameRegex = /^[a-z0-9]([-a-z0-9]*[a-z0-9])?$/
const rules: FormRules = {
  releaseName: [{ required: !isEdit.value, message: 'Please input release name', trigger: 'blur' }],
  template: [
    {
      required: true,
      message: 'Please select template',
      trigger: 'change',
    },
  ],
}

const ruleFormRef = ref<FormInstance>()
const submitting = ref(false)
const valuesLoading = ref(false)
let valuesLoadingCount = 0

const startValuesLoading = () => {
  valuesLoadingCount += 1
  valuesLoading.value = true
}

const stopValuesLoading = () => {
  valuesLoadingCount = Math.max(0, valuesLoadingCount - 1)
  valuesLoading.value = valuesLoadingCount > 0
}

function resetValues() {
  form.values = detail.value ? getTemplateDefaultValues(detail.value) : ''
  ElMessage.success(localizeUiText("Reset to default values"))
}

const fetchTemps = async () => {
  const res = await getAddontemps({}).catch(() => ({ items: [] }))
  tempOptions.value = (res?.items ?? []).map((n: AddonTemp) => n.addonTemplateId)
}

const getTemplateDefaultValues = (templateDetail: AddonTemplateDetail) => {
  const statusValues =
    typeof templateDetail.helmStatus?.values === 'string'
      ? templateDetail.helmStatus.values
      : undefined
  return templateDetail.helmStatus?.valuesYaml ?? statusValues ?? templateDetail.helmDefaultValues ?? ''
}

const getAddonDetailValues = (addon: AddonDetailData) => {
  const statusValues =
    typeof addon.status?.values === 'string' ? addon.status.values : undefined
  return addon.values || statusValues || ''
}

const applyTemplateDefaults = async (templateId: string, overwriteValues = true) => {
  if (!templateId) return null

  startValuesLoading()
  try {
    const res = (await getAddontempDetail(templateId)) as AddonTemplateDetail
    detail.value = res
    form.template = res.addonTemplateId || templateId
    if (!isEdit.value) {
      form.namespace = res.helmDefaultNamespace || 'default'
      const builtin = builtinComponents[res.url || '']
      if (builtin) { form.releaseName = builtin.release; form.namespace = builtin.namespace }
    }
    if (overwriteValues) {
      form.values = getTemplateDefaultValues(res)
    }
    return res
  } catch (e) {
    ElMessage.error((e as Error).message || localizeUiText("Failed to load template detail"))
    return null
  } finally {
    stopValuesLoading()
  }
}

const onTemplateChange = (templateId: string) => {
  void applyTemplateDefaults(templateId, true)
}

const confirmValuesReplacement = async () => {
  try {
    await ElMessageBox.confirm(
      localizeUiText("These values replace the template defaults instead of merging with them. Please confirm this is the complete values YAML before continuing."),
      localizeUiText("Confirm addon values"),
      {
        confirmButtonText: localizeUiText("Confirm"),
        cancelButtonText: localizeUiText("Cancel"),
        type: 'warning',
      },
    )
    return true
  } catch {
    return false
  }
}

const onOpen = async () => {
  // Reset form
  ruleFormRef.value?.resetFields?.()
  form.releaseName = ''
  form.template = ''
  form.namespace = 'default'
  form.values = ''
  form.description = ''

  if (props.name && isEdit.value) {
    // Edit
    await fetchTemps()
    startValuesLoading()
    try {
      const res = (await getAddonDetail(
        clusterStore.currentClusterId ?? '',
        props.name,
      )) as AddonDetailData

      form.template = res.template
      form.namespace = res.namespace ?? 'default'
      form.values = getAddonDetailValues(res)
      form.releaseName = res.releaseName ?? ''
      form.description = res.description ?? ''
      curCluster.value = res.cluster
      const templateDetail = await applyTemplateDefaults(res.template, false)
      if (!form.values && templateDetail) {
        form.values = getTemplateDefaultValues(templateDetail)
      }
    } catch (e) {
      ElMessage.error((e as Error).message || localizeUiText("Failed to load addon detail"))
    } finally {
      stopValuesLoading()
    }
  } else if (props.id) {
    // Create from template
    await applyTemplateDefaults(props.id, true)
  } else {
    await fetchTemps()
  }

  await nextTick()
}

const onSubmit = async (formEl: FormInstance | undefined) => {
  if (!formEl) return

  try {
    await formEl.validate()
    const confirmed = await confirmValuesReplacement()
    if (!confirmed) return

    submitting.value = true

    const BasePayload = {
      template: form.template,
      values: form.values || undefined,
      description: form.description || undefined,
    }
    if (!isEdit.value) {
      await createAddon(clusterStore.currentClusterId ?? '', {
        ...BasePayload,
        releaseName: form.releaseName,
        namespace: form.namespace || undefined,
      })
      ElMessage.success(localizeUiText("Addon created"))
    } else {
      await editAddon(curCluster.value, props.name!, BasePayload)
      ElMessage.success(localizeUiText("Addon edited"))
    }

    emit('update:visible', false)
    emit('success')
  } catch (err: any) {
    const msg = err?.response?.data?.message || err?.message || 'Failed to deploy'
    ElMessage.error(msg)
  } finally {
    submitting.value = false
  }
}
</script>

<style scoped>
.dialog-footer {
  display: flex;
  justify-content: flex-end;
  gap: 8px;
}
</style>
