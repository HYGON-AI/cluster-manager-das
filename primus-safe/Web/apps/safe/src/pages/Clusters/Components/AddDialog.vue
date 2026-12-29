<template>
  <el-dialog
    :model-value="visible"
    :title="$t('clusters.pages_clusters_components_adddialog.create_cluster_81e3d723')"
    width="720"
    :close-on-click-modal="false"
    @close="emit('update:visible', false)"
    @open="
      () => {
        fetchSecretsOnce()
        fetchNodes()
      }
    "
  >
    <el-form
      ref="formRef"
      :model="form"
      :rules="rules"
      label-width="auto"
      class="p-y-3 p-x-5"
      style="max-width: 720px"
    >
      <!-- Basic Information -->
      <div class="flex items-center m-b-4">
        <div class="w-1 hx-16 bg-[var(--safe-primary)] mr-2 rounded-sm"></div>
        <span class="fs-subtitle font-medium">{{ $t('clusters.pages_clusters_components_adddialog.basic_information_b0d5be39') }}</span>
      </div>

      <el-form-item :label="$t('clusters.pages_clusters_components_adddialog.name_709a2322')" prop="name">
        <el-input v-model="form.name" />
      </el-form-item>

      <el-form-item :label="$t('clusters.pages_clusters_components_adddialog.description_55f8ebc8')">
        <el-input v-model="form.description" :rows="2" type="textarea" />
      </el-form-item>

      <el-form-item :label="$t('clusters.pages_clusters_components_adddialog.ssh_secret_811c06af')" prop="sshSecretId">
        <el-select v-model="form.sshSecretId" :placeholder="$t('clusters.pages_clusters_components_adddialog.please_select_ssh_secret_2a2d5f6b')">
          <el-option v-for="item in state.secretOptions" :key="item" :label="item" :value="item" />
        </el-select>
      </el-form-item>

      <el-form-item :label="$t('clusters.pages_clusters_components_adddialog.image_secret_7d83112a')" prop="imageSecretId">
        <el-select v-model="form.imageSecretId" :placeholder="$t('clusters.pages_clusters_components_adddialog.please_select_image_secret_3c97df29')">
          <el-option
            v-for="item in state.imageSecretOptions"
            :key="item"
            :label="item"
            :value="item"
          />
        </el-select>
      </el-form-item>

      <el-form-item :label="$t('clusters.pages_clusters_components_adddialog.protected_28531336')">
        <el-switch v-model="form.isProtected" />
      </el-form-item>

      <el-form-item :label="$t('clusters.pages_clusters_components_adddialog.managed_cluster_d3880feb')">
        <el-switch v-model="form.isManagedCluster" />
      </el-form-item>

      <el-form-item :label="$t('clusters.pages_clusters_components_adddialog.kube_network_plugin_7ecab6f0')" prop="kubeNetworkPlugin">
        <el-select v-model="form.kubeNetworkPlugin">
          <el-option v-for="p in state.pluginOptions" :key="p" :label="p" :value="p" />
        </el-select>
      </el-form-item>

      <el-form-item :label="$t('clusters.pages_clusters_components_adddialog.nodes_9e325452')" prop="nodes">
        <el-select
          v-model="form.nodes"
          multiple
          filterable
          collapse-tags
          collapse-tags-tooltip
          :max-collapse-tags="5"
          :placeholder="$t('clusters.pages_clusters_components_adddialog.select_one_or_more_nodes_required_d87dd5a9')"
        >
          <el-option
            v-for="n in state.nodeOptions"
            :key="n.value"
            :label="n.label"
            :value="n.value"
          />
        </el-select>
      </el-form-item>

      <el-form-item :label="$t('clusters.pages_clusters_components_adddialog.kube_spray_image_3ec1570d')" prop="kubeSprayImage">
        <el-select v-model="form.kubeSprayImage">
          <el-option v-for="img in state.imageOptions" :key="img" :label="img" :value="img" />
        </el-select>
      </el-form-item>

      <el-form-item :label="$t('clusters.pages_clusters_components_adddialog.kubernetes_version_3b0f45fa')" prop="kubernetesVersion">
        <el-segmented class="form-seg" v-model="form.kubernetesVersion" :options="segVersionOptions" size="small" />
      </el-form-item>

      <el-form-item :label="$t('clusters.pages_clusters_components_adddialog.kube_apiserver_args_7e8debac')">
        <KeyValueList
          v-model="form.kubeApiServerArgsList"
          keyMode="input"
          :max="50"
          info="Add API server args"
        />
      </el-form-item>

      <!-- Network Settings -->
      <div class="flex items-center m-b-4 mt-4">
        <div class="w-1 hx-16 bg-[var(--safe-primary)] mr-2 rounded-sm"></div>
        <span class="fs-subtitle font-medium">{{ $t('clusters.pages_clusters_components_adddialog.network_settings_381e408a') }}</span>
      </div>

      <el-form-item :label="$t('clusters.pages_clusters_components_adddialog.kube_pods_subnet_66797a83')" prop="kubePodsSubnet">
        <CidrPicker v-model="form.kubePodsSubnet" />
      </el-form-item>
      <el-form-item :label="$t('clusters.pages_clusters_components_adddialog.kube_service_address_f6ce596d')" prop="kubeServiceAddress">
        <CidrPicker v-model="form.kubeServiceAddress" />
      </el-form-item>
    </el-form>

    <template #footer>
      <div class="dialog-footer">
        <el-button :disabled="loading" @click="emit('update:visible', false)">{{ $t('clusters.pages_clusters_components_adddialog.cancel_77dfd213') }}</el-button>
        <el-button type="primary" :loading="loading" @click="onSubmit(formRef)">{{ $t('clusters.pages_clusters_components_adddialog.create_6e157c5d') }}</el-button>
      </div>
    </template>
  </el-dialog>
</template>

<script setup lang="ts">import { uiText as localizeUiText } from '@/i18n/locale'

import { reactive, ref, computed } from 'vue'
import { ElMessage, type FormInstance, type FormRules } from 'element-plus'
import KeyValueList from '@/components/Base/KeyValueList.vue'
import { getSecrets, getNodesList, addCluster } from '@/services/nodes'
import CidrPicker from './CidrPicker.vue'

// ====== props & emits ======
defineProps<{ visible: boolean }>()
const emit = defineEmits<{
  (e: 'update:visible', v: boolean): void
  (e: 'success'): void
}>()

// ====== state ======
const state = reactive({
  secretOptions: [] as string[],
  imageSecretOptions: [] as string[],
  pluginOptions: ['cilium', 'flannel'],
  imageOptions: ['primussafe/kubespray:20200530'],
  versionOptions: ['1.32.5'],
  nodeOptions: [] as Array<{ label: string; value: string }>,
})
const segVersionOptions = computed(() =>
  (state.versionOptions ?? []).map((v) => ({ label: v, value: v })),
)

interface KV {
  key: string
  value: string
}
const form = reactive({
  // required
  name: '',
  sshSecretId: '',
  imageSecretId: '',
  kubeNetworkPlugin: 'cilium',
  nodes: [] as string[],
  kubeSprayImage: 'primussafe/kubespray:20200530',
  kubePodsSubnet: '',
  kubeServiceAddress: '',
  kubernetesVersion: '1.32.5',

  // optional
  description: '',
  isProtected: true,
  isManagedCluster: false,
  kubeApiServerArgsList: [
    { key: 'max-mutating-requests-inflight', value: '5000' },
    { key: 'max-requests-inflight', value: '10000' },
  ] as KV[],
})

const formRef = ref<FormInstance>()
const loading = ref(false)

// ====== validators ======
const isValidCIDR = (cidr: string) => {
  const m = /^(\d{1,3}(?:\.\d{1,3}){3})\/(\d{1,2})$/.exec(cidr || '')
  if (!m) return false
  const [ip, prefixStr] = [m[1], m[2]]
  const prefix = Number(prefixStr)
  if (prefix < 0 || prefix > 32) return false
  return ip.split('.').every((n) => {
    const v = Number(n)
    return v >= 0 && v <= 255
  })
}

const rules: FormRules = {
  name: [{ required: true, message: 'Please input name', trigger: 'blur' }],
  sshSecretId: [{ required: true, message: 'Please select SSH secret', trigger: 'change' }],
  imageSecretId: [{ required: true, message: 'Please select Image secret', trigger: 'change' }],
  kubeNetworkPlugin: [
    { required: true, message: 'Please select network plugin', trigger: 'change' },
  ],
  nodes: [
    {
      type: 'array',
      required: true,
      message: 'Please select at least one node',
      trigger: 'change',
    },
  ],
  kubeSprayImage: [{ required: true, message: 'Please select image', trigger: 'change' }],
  kubernetesVersion: [{ required: true, message: 'Please select version', trigger: 'change' }],
  kubePodsSubnet: [
    { required: true, message: 'Please input Pod CIDR', trigger: 'blur' },
    {
      validator: (_r, v, cb) => cb(isValidCIDR(v) ? undefined : new Error('Invalid CIDR')),
      trigger: 'blur',
    },
  ],
  kubeServiceAddress: [
    { required: true, message: 'Please input Service CIDR', trigger: 'blur' },
    {
      validator: (_r, v, cb) => cb(isValidCIDR(v) ? undefined : new Error('Invalid CIDR')),
      trigger: 'blur',
    },
  ],
}

// ====== lifecycle ======
const fetchNodes = async () => {
  const nodes = await getNodesList({ clusterId: '', limit: -1, brief: true }).catch(() => ({
    items: [],
  }))
  state.nodeOptions = (nodes?.items ?? []).map((n: any) => ({
    label: n.hostname ?? n.nodeName ?? n.nodeId ?? n.name,
    value: n.nodeId ?? n.name ?? n.hostname,
  }))
}
const fetchSecretsOnce = async () => {
  const secrets = await getSecrets({ type: 'ssh' }).catch(() => ({ items: [] }))
  state.secretOptions = (secrets?.items ?? []).map((s: any) => s.secretId ?? s.name ?? s.id)
  form.sshSecretId ||= state.secretOptions[0] || ''

  const imageSecrets = await getSecrets({ type: 'image' }).catch(() => ({ items: [] }))
  state.imageSecretOptions = (imageSecrets?.items ?? []).map(
    (s: any) => s.secretId ?? s.name ?? s.id,
  )
  form.imageSecretId ||= state.imageSecretOptions[0] || ''
}

// ====== submit ======
const onSubmit = async (el?: FormInstance) => {
  if (!el) return
  try {
    await el.validate()
    loading.value = true

    // list → object
    const kubeApiServerArgs = Object.fromEntries(
      (form.kubeApiServerArgsList || []).filter((kv) => kv.key).map((kv) => [kv.key, kv.value]),
    )

    // Assemble payload
    const payload = {
      name: form.name,
      description: form.description || undefined,
      sshSecretId: form.sshSecretId,
      imageSecretId: form.imageSecretId,
      isProtected: form.isProtected,
      kubeNetworkPlugin: form.kubeNetworkPlugin,
      nodes: form.nodes,
      kubeSprayImage: form.kubeSprayImage,
      kubePodsSubnet: form.kubePodsSubnet,
      kubeServiceAddress: form.kubeServiceAddress,
      kubernetesVersion: form.kubernetesVersion,
      kubeApiServerArgs: Object.keys(kubeApiServerArgs).length ? kubeApiServerArgs : undefined,
      ...(form.isManagedCluster ? { labels: { 'primus-safe.cluster.control-plane': '' } } : {}),
    }

    await addCluster(payload)
    ElMessage.success(localizeUiText("Cluster created"))
    emit('update:visible', false)
    emit('success')
  } catch (e: any) {
    ElMessage.error(e?.message ?? localizeUiText("Create failed"))
  } finally {
    loading.value = false
  }
}
</script>
