<template>
  <el-dialog
    :model-value="visible"
    :title="$t('clusters.pages_clusters_components_importdialog.kubernetes_dd416d54')"
    width="780"
    :close-on-click-modal="false"
    destroy-on-close
    @close="close"
    @open="loadOptions"
  >
    <el-alert
      :title="$t('clusters.pages_clusters_components_importdialog.workspace_kubespray_bc010a49')"
      type="success"
      :closable="false"
      class="mb-4"
    />

    <el-form ref="formRef" :model="form" :rules="rules" label-width="180px">
      <el-form-item :label="$t('clusters.pages_clusters_components_importdialog.id_3c91b33e')" prop="name">
        <el-input v-model="form.name" :placeholder="$t('clusters.pages_clusters_components_importdialog.validation_7bb1f7d8')" />
      </el-form-item>
      <el-form-item :label="$t('native_zh.412f54dc38')">
        <el-input v-model="form.description" type="textarea" :rows="2" />
      </el-form-item>
      <el-form-item :label="$t('native_zh.365dfc2878')">
        <el-radio-group v-model="source" @change="resetValidation">
          <el-radio-button value="upload">{{ $t('clusters.pages_clusters_components_importdialog.kubeconfig_f1646fff') }}</el-radio-button>
          <el-radio-button value="secret">{{ $t('clusters.pages_clusters_components_importdialog.secret_8d4b02e0') }}</el-radio-button>
        </el-radio-group>
      </el-form-item>
      <el-form-item v-if="source === 'upload'" :label="$t('clusters.pages_clusters_components_importdialog.kubeconfig_6925612f')" required>
        <input type="file" accept=".yaml,.yml,.conf" @change="readKubeconfig" />
        <div class="w-full textx-12 text-gray-500 mt-1"> {{ $t('clusters.pages_clusters_components_importdialog.1_mib_primus_safe_secret_6a320fd2') }} </div>
      </el-form-item>
      <el-form-item v-else :label="$t('clusters.pages_clusters_components_importdialog.kubeconfig_secret_9724ed0b')" required>
        <el-select
          v-model="form.secretName"
          filterable
          :placeholder="$t('clusters.pages_clusters_components_importdialog.config_secret_4bc13df5')"
          @change="resetValidation"
        >
          <el-option v-for="name in secretOptions" :key="name" :label="name" :value="name" />
        </el-select>
        <div v-if="!loadingOptions && secretOptions.length === 0" class="w-full textx-12 text-orange-500"> {{ $t('clusters.pages_clusters_components_importdialog.secret_kubeconfig_f8461d00') }} </div>
      </el-form-item>
      <el-form-item :label="$t('native_zh.855623497e')">
        <el-switch v-model="form.isProtected" active-text="默认开启" />
      </el-form-item>
      <el-form-item :label="$t('native_zh.749bf4abf3')">
        <el-switch v-model="form.autoDiscoverNodes" active-text="导入后创建 SaFE Node 资源清单" />
      </el-form-item>
      <el-form-item v-if="form.autoDiscoverNodes" :label="$t('native_zh.d12478feeb')" prop="nodeFlavor">
        <el-select v-model="form.nodeFlavor" filterable :placeholder="$t('clusters.pages_clusters_components_importdialog.nodeflavor_bc0b2b16')">
          <el-option v-for="name in flavorOptions" :key="name" :label="name" :value="name" />
        </el-select>
        <div v-if="!loadingOptions && flavorOptions.length === 0" class="w-full textx-12 text-red-500"> {{ $t('clusters.pages_clusters_components_importdialog.nodeflavor_c15de288') }} </div>
      </el-form-item>
      <el-form-item v-if="form.autoDiscoverNodes" :label="$t('native_zh.8e6ca36c13')" prop="nodeTemplate">
        <el-select v-model="form.nodeTemplate" filterable :placeholder="$t('native_zh.3a1bbd364c')">
          <el-option v-for="name in templateOptions" :key="name" :label="name" :value="name" />
        </el-select>
        <div class="w-full textx-12 text-gray-500"> {{ $t('clusters.pages_clusters_components_importdialog.existing_cluster_noop_2f0b51ab') }} </div>
      </el-form-item>
      <el-form-item :label="$t('native_zh.d618ebbd20')">
        <el-switch v-model="form.labelNodes" active-text="写入两个 primus-safe.* 映射标签" />
        <div class="w-full textx-12 text-gray-500"> {{ $t('clusters.pages_clusters_components_importdialog.kubernetes_node_safe_node_7ac50404') }} </div>
      </el-form-item>
      <el-form-item :label="$t('native_zh.7b42438cce')">
        <el-tag type="success">{{ $t('native_zh.d8cac29e61') }}</el-tag>
        <div class="w-full textx-12 text-gray-500 mt-1"> {{ $t('clusters.pages_clusters_components_importdialog.safe_workspace_kubernetes_cni_c1d591ce') }} </div>
      </el-form-item>
    </el-form>

    <div class="flex justify-end mb-3">
      <el-button :loading="validating" :disabled="loadingOptions" @click="validateConnection"> {{ $t('native_zh.10b7d8eccc') }} </el-button>
    </div>

    <el-descriptions v-if="validation" :column="2" border class="mb-3">
      <el-descriptions-item :label="$t('clusters.pages_clusters_components_importdialog.api_acd8a504')">{{ validation.endpoint }}</el-descriptions-item>
      <el-descriptions-item :label="$t('clusters.pages_clusters_components_importdialog.kubernetes_b18252a6')">{{ validation.kubernetesVersion }}</el-descriptions-item>
      <el-descriptions-item :label="$t('clusters.pages_clusters_components_importdialog.context_cc11b3a2')">{{ validation.currentContext || '-' }}</el-descriptions-item>
      <el-descriptions-item :label="$t('native_zh.4b3f216ba1')">{{ validation.nodes.length }}</el-descriptions-item>
    </el-descriptions>
    <el-table v-if="validation" :data="validation.nodes" max-height="240" size="small">
      <el-table-column prop="name" :label="$t('native_zh.e840cd6f1e')" />
      <el-table-column prop="internalIP" :label="$t('clusters.pages_clusters_components_importdialog.ip_5b8d0ce3')" />
      <el-table-column :label="$t('native_zh.62e951a692')">
        <template #default="{ row }">
          <el-tag :type="row.ready ? 'success' : 'danger'">
            {{ row.ready ? $uiText("Ready") : $uiText("NotReady") }}
          </el-tag>
        </template>
      </el-table-column>
      <el-table-column prop="cpu" label="CPU" />
      <el-table-column prop="memory" :label="$t('native_zh.d014ab7703')" />
      <el-table-column prop="hcu" label="HCU" />
    </el-table>

    <template #footer>
      <el-button :disabled="submitting" @click="close">{{ $t('native_zh.4d0b4688c7') }}</el-button>
      <el-button
        type="primary"
        :loading="submitting"
        :disabled="!validation"
        @click="submitImport"
      > {{ $t('native_zh.de6433b70d') }} </el-button>
    </template>
  </el-dialog>
</template>

<script setup lang="ts">import { uiText as localizeUiText } from '@/i18n/locale'

import { reactive, ref } from 'vue'
import { ElMessage, type FormInstance, type FormRules } from 'element-plus'
import { getNodeFlavors, getNodeTemps, getSecrets } from '@/services'
import { importCluster, validateImportedCluster } from '@/services/nodes'
import type { ValidateImportedClusterResponse } from '@/services/nodes/type'

defineProps<{ visible: boolean }>()
const emit = defineEmits<{
  (e: 'update:visible', value: boolean): void
  (e: 'success'): void
}>()

const formRef = ref<FormInstance>()
const source = ref<'upload' | 'secret'>('upload')
const kubeconfig = ref('')
const secretOptions = ref<string[]>([])
const flavorOptions = ref<string[]>([])
const templateOptions = ref<string[]>([])
const validation = ref<ValidateImportedClusterResponse>()
const loadingOptions = ref(false)
const validating = ref(false)
const submitting = ref(false)

const form = reactive({
  name: '',
  description: '',
  secretName: '',
  isProtected: true,
  autoDiscoverNodes: true,
  labelNodes: true,
  nodeFlavor: '',
  nodeTemplate: 'existing-cluster-noop',
})

const rules: FormRules = {
  name: [
    { required: true, message: '请输入集群 ID', trigger: 'blur' },
    {
      pattern: /^[a-z0-9]([-a-z0-9]*[a-z0-9])?$/,
      message: '仅支持小写字母、数字和中划线',
      trigger: 'blur',
    },
  ],
  nodeFlavor: [
    { required: true, message: '自动发现节点时必须选择节点规格', trigger: 'change' },
  ],
  nodeTemplate: [
    { required: true, message: '自动发现节点时必须选择节点模板', trigger: 'change' },
  ],
}

const connectionPayload = () =>
  source.value === 'upload'
    ? { kubeconfig: kubeconfig.value }
    : { secretName: form.secretName }

const resetValidation = () => {
  validation.value = undefined
}

const readKubeconfig = async (event: Event) => {
  const input = event.target as HTMLInputElement
  const file = input.files?.[0]
  if (file && file.size > 1024 * 1024) {
    kubeconfig.value = ''
    input.value = ''
    ElMessage.error(localizeUiText("kubeconfig 不能超过 1 MiB"))
    return resetValidation()
  }
  kubeconfig.value = file ? await file.text() : ''
  resetValidation()
}

const loadOptions = async () => {
  loadingOptions.value = true
  try {
    const [secrets, flavors, templates] = await Promise.all([
      getSecrets({ type: 'general' }).catch(() => ({ items: [] })),
      getNodeFlavors().catch(() => ({ items: [], totalCount: 0 })),
      getNodeTemps().catch(() => ({ items: [] })),
    ])
    secretOptions.value = (secrets.items ?? []).map(
      (item: any) => item.secretId ?? item.name ?? item.id,
    )
    flavorOptions.value = (flavors.items ?? []).map((item: any) => item.flavorId)
    templateOptions.value = (templates.items ?? []).map((item: any) => item.templateId)
    if (!form.nodeFlavor) form.nodeFlavor = flavorOptions.value[0] ?? ''
    if (!templateOptions.value.includes(form.nodeTemplate)) {
      form.nodeTemplate = templateOptions.value.includes('existing-cluster-noop')
        ? 'existing-cluster-noop'
        : (templateOptions.value[0] ?? '')
    }
  } finally {
    loadingOptions.value = false
  }
}

const validateConnection = async () => {
  if (source.value === 'upload' && !kubeconfig.value) {
    return ElMessage.warning(localizeUiText("请选择 kubeconfig 文件"))
  }
  if (source.value === 'secret' && !form.secretName) {
    return ElMessage.warning(localizeUiText("请选择 kubeconfig Secret"))
  }
  validating.value = true
  try {
    validation.value = await validateImportedCluster(connectionPayload())
    ElMessage.success(localizeUiText("Kubernetes 连接验证通过"))
  } finally {
    validating.value = false
  }
}

const submitImport = async () => {
  if (!validation.value) return
  if (!(await formRef.value?.validate().catch(() => false))) return
  submitting.value = true
  try {
    await importCluster({
      ...connectionPayload(),
      name: form.name,
      description: form.description || undefined,
      isProtected: form.isProtected,
      autoDiscoverNodes: form.autoDiscoverNodes,
      labelNodes: form.labelNodes,
      manageAddons: false,
      allowClusterResourceMutation: true,
      nodeFlavor: form.nodeFlavor,
      nodeTemplate: form.nodeTemplate,
    })
    ElMessage.success(localizeUiText("导入对象已创建，正在等待 Resource Manager 完成纳管"))
    emit('success')
    close()
  } finally {
    submitting.value = false
  }
}

const close = () => emit('update:visible', false)
</script>
