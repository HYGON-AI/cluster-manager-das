<template>
  <el-dialog
    v-model="visible"
    :title="$t('modelsquare.pages_modelsquare_components_createsftdialog.create_sft_job_f5b5c5ac')"
    :close-on-click-modal="false"
    width="860"
    destroy-on-close
    @close="handleClose"
    class="sft-dialog"
  >
    <el-form
      ref="formRef"
      :model="form"
      :rules="formRules"
      label-width="auto"
      class="p-y-3 p-x-5"
      :disabled="configLoading"
    >
      <!-- Section 1: Base Model (read-only) -->
      <div class="flex items-center m-b-4">
        <div class="w-1 hx-16 bg-[var(--safe-primary)] mr-2 rounded-sm"></div>
        <span class="fs-subtitle font-medium">{{ $t('modelsquare.pages_modelsquare_components_createsftdialog.base_model_234a18cf') }}</span>
      </div>

      <div class="model-info-card m-b-4">
        <div class="flex items-center gap-3">
          <div v-if="props.model?.icon" class="model-icon">
            <img :src="props.model.icon" alt="" class="w-10 h-10 rounded" />
          </div>
          <div>
            <div class="font-medium">{{ props.model?.displayName || props.model?.id }}</div>
            <div class="text-xs text-gray-500 mt-1">
              <el-tag size="small" type="success">{{ props.model?.phase }}</el-tag>
              <el-tag size="small" type="primary" class="ml-1">{{ props.model?.accessMode }}</el-tag>
            </div>
          </div>
        </div>
      </div>

      <!-- Unsupported warning -->
      <el-alert
        v-if="sftConfig && !sftConfig.supported"
        :title="sftConfig.reason || 'This model is not supported for SFT'"
        type="warning"
        show-icon
        :closable="false"
        class="m-b-4"
      />

      <!-- Config loading -->
      <div v-if="configLoading" class="text-center p-y-8">
        <el-icon class="is-loading" :size="24"><Loading /></el-icon>
        <div class="text-gray-500 mt-2">{{ $t('modelsquare.pages_modelsquare_components_createsftdialog.loading_configuration_16a13fe0') }}</div>
      </div>

      <template v-if="sftConfig?.supported && !configLoading">
        <!-- Section 2: Dataset -->
        <div class="flex items-center m-b-4 m-t-6">
          <div class="w-1 hx-16 bg-[var(--safe-primary)] mr-2 rounded-sm"></div>
          <span class="fs-subtitle font-medium">{{ $t('modelsquare.pages_modelsquare_components_createsftdialog.dataset_10526894') }}</span>
        </div>

        <el-row :gutter="20">
          <el-col :span="12">
            <el-form-item :label="$t('modelsquare.pages_modelsquare_components_createsftdialog.job_name_1084122f')" prop="displayName">
              <el-input v-model="form.displayName" :placeholder="$t('modelsquare.pages_modelsquare_components_createsftdialog.e_g_sft_qwen3_8b_alpaca_09c8c03a')" />
            </el-form-item>
          </el-col>
          <el-col :span="12">
            <el-form-item :label="$t('modelsquare.pages_modelsquare_components_createsftdialog.dataset_10526894')" prop="datasetId">
              <el-select
                v-model="form.datasetId"
                :placeholder="$t('modelsquare.pages_modelsquare_components_createsftdialog.select_sft_dataset_44cf5177')"
                filterable
                class="w-full"
                :loading="datasetsLoading"
              >
                <el-option
                  v-for="ds in datasets"
                  :key="ds.datasetId"
                  :label="ds.displayName"
                  :value="ds.datasetId"
                >
                  <div class="flex justify-between items-center">
                    <span>{{ ds.displayName }}</span>
                    <span class="text-xs text-gray-400">{{ ds.totalSizeStr || '' }}</span>
                  </div>
                </el-option>
              </el-select>
            </el-form-item>
          </el-col>
        </el-row>

        <!-- Section 3: Training Configuration -->
        <div class="flex items-center m-b-4 m-t-6">
          <div class="w-1 hx-16 bg-[var(--safe-primary)] mr-2 rounded-sm"></div>
          <span class="fs-subtitle font-medium">{{ $t('modelsquare.pages_modelsquare_components_createsftdialog.training_configuration_eb3f1bf4') }}</span>
        </div>

        <el-row :gutter="20">
          <el-col :span="12">
            <el-form-item label="PEFT" prop="trainConfig.peft">
              <el-select v-model="form.trainConfig.peft" class="w-full">
                <el-option
                  v-for="opt in sftConfig.options.peftOptions"
                  :key="opt"
                  :label="opt"
                  :value="opt"
                />
              </el-select>
            </el-form-item>
          </el-col>
          <el-col :span="12">
            <el-form-item :label="$t('modelsquare.pages_modelsquare_components_createsftdialog.dataset_format_e7d4887d')" prop="trainConfig.datasetFormat">
              <el-select v-model="form.trainConfig.datasetFormat" class="w-full">
                <el-option
                  v-for="opt in sftConfig.options.datasetFormatOptions"
                  :key="opt"
                  :label="opt"
                  :value="opt"
                />
              </el-select>
            </el-form-item>
          </el-col>
        </el-row>

        <el-row :gutter="20">
          <el-col :span="12">
            <el-form-item :label="$t('modelsquare.pages_modelsquare_components_createsftdialog.train_iters_233ceb37')" prop="trainConfig.trainIters">
              <el-input-number
                v-model="form.trainConfig.trainIters"
                :min="1"
                controls-position="right"
              />
            </el-form-item>
          </el-col>
          <el-col :span="12">
            <el-form-item :label="$t('modelsquare.pages_modelsquare_components_createsftdialog.global_batch_size_eb09569f')" prop="trainConfig.globalBatchSize">
              <el-input-number
                v-model="form.trainConfig.globalBatchSize"
                :min="1"
                controls-position="right"
              />
            </el-form-item>
          </el-col>
        </el-row>

        <el-row :gutter="20">
          <el-col :span="12">
            <el-form-item :label="$t('modelsquare.pages_modelsquare_components_createsftdialog.micro_batch_size_1921686a')" prop="trainConfig.microBatchSize">
              <el-input-number
                v-model="form.trainConfig.microBatchSize"
                :min="1"
                controls-position="right"
              />
            </el-form-item>
          </el-col>
          <el-col :span="12">
            <el-form-item :label="$t('modelsquare.pages_modelsquare_components_createsftdialog.seq_length_a6508fa1')" prop="trainConfig.seqLength">
              <el-input-number
                v-model="form.trainConfig.seqLength"
                :min="1"
                :step="256"
                controls-position="right"
              />
            </el-form-item>
          </el-col>
        </el-row>

        <el-row :gutter="20">
          <el-col :span="12">
            <el-form-item :label="$t('modelsquare.pages_modelsquare_components_createsftdialog.learning_rate_d06fa7ce')" prop="trainConfig.finetuneLr">
              <el-input-number
                v-model="form.trainConfig.finetuneLr"
                :min="0"
                :step="0.00001"
                :precision="6"
                controls-position="right"
              />
            </el-form-item>
          </el-col>
        </el-row>

        <!-- Advanced Training Settings (collapsed) -->
        <el-collapse class="m-b-4">
          <el-collapse-item :title="$t('modelsquare.pages_modelsquare_components_createsftdialog.advanced_training_settings_ded11815')" name="advanced-train">
            <el-row :gutter="20">
              <el-col :span="12">
                <el-form-item :label="$t('modelsquare.pages_modelsquare_components_createsftdialog.min_lr_48d4fcb6')">
                  <el-input-number
                    v-model="form.trainConfig.minLr"
                    :min="0"
                    :step="0.00001"
                    :precision="6"
                    controls-position="right"
                  />
                </el-form-item>
              </el-col>
              <el-col :span="12">
                <el-form-item :label="$t('modelsquare.pages_modelsquare_components_createsftdialog.lr_warmup_iters_ec8798fb')">
                  <el-input-number
                    v-model="form.trainConfig.lrWarmupIters"
                    :min="0"
                    controls-position="right"
                  />
                </el-form-item>
              </el-col>
            </el-row>

            <el-row :gutter="20">
              <el-col :span="12">
                <el-form-item :label="$t('modelsquare.pages_modelsquare_components_createsftdialog.eval_interval_c37bdda6')">
                  <el-input-number
                    v-model="form.trainConfig.evalInterval"
                    :min="1"
                    controls-position="right"
                  />
                </el-form-item>
              </el-col>
              <el-col :span="12">
                <el-form-item :label="$t('modelsquare.pages_modelsquare_components_createsftdialog.save_interval_eb90b3be')">
                  <el-input-number
                    v-model="form.trainConfig.saveInterval"
                    :min="1"
                    controls-position="right"
                  />
                </el-form-item>
              </el-col>
            </el-row>

            <el-row :gutter="20">
              <el-col :span="12">
                <el-form-item :label="$t('modelsquare.pages_modelsquare_components_createsftdialog.precision_3dd4db5c')">
                  <el-input v-model="form.trainConfig.precisionConfig" />
                </el-form-item>
              </el-col>
              <el-col :span="12">
                <el-form-item :label="$t('modelsquare.pages_modelsquare_components_createsftdialog.packed_sequence_146b1d8b')">
                  <el-switch v-model="form.trainConfig.packedSequence" />
                </el-form-item>
              </el-col>
            </el-row>

            <el-row :gutter="20">
              <el-col :span="12">
                <el-form-item :label="$t('modelsquare.pages_modelsquare_components_createsftdialog.tp_size_dc1cf57f')">
                  <el-input-number
                    v-model="form.trainConfig.tensorModelParallelSize"
                    :min="1"
                    controls-position="right"
                  />
                </el-form-item>
              </el-col>
              <el-col :span="12">
                <el-form-item :label="$t('modelsquare.pages_modelsquare_components_createsftdialog.pp_size_16a440d5')">
                  <el-input-number
                    v-model="form.trainConfig.pipelineModelParallelSize"
                    :min="1"
                    controls-position="right"
                  />
                </el-form-item>
              </el-col>
            </el-row>

            <el-row :gutter="20">
              <el-col :span="12">
                <el-form-item :label="$t('modelsquare.pages_modelsquare_components_createsftdialog.cp_size_d40bee9a')">
                  <el-input-number
                    v-model="form.trainConfig.contextParallelSize"
                    :min="1"
                    controls-position="right"
                  />
                </el-form-item>
              </el-col>
              <el-col :span="12">
                <el-form-item :label="$t('modelsquare.pages_modelsquare_components_createsftdialog.sequence_parallel_5f90a1a4')">
                  <el-switch v-model="form.trainConfig.sequenceParallel" />
                </el-form-item>
              </el-col>
            </el-row>

            <el-row :gutter="20" v-if="form.trainConfig.peft === 'lora'">
              <el-col :span="12">
                <el-form-item :label="$t('modelsquare.pages_modelsquare_components_createsftdialog.lora_dim_55354a2c')">
                  <el-input-number
                    v-model="form.trainConfig.peftDim"
                    :min="0"
                    controls-position="right"
                  />
                </el-form-item>
              </el-col>
              <el-col :span="12">
                <el-form-item :label="$t('modelsquare.pages_modelsquare_components_createsftdialog.lora_alpha_c139485c')">
                  <el-input-number
                    v-model="form.trainConfig.peftAlpha"
                    :min="0"
                    controls-position="right"
                  />
                </el-form-item>
              </el-col>
            </el-row>
          </el-collapse-item>
        </el-collapse>

        <!-- Section 4: Resource Configuration -->
        <div class="flex items-center m-b-4 m-t-6">
          <div class="w-1 hx-16 bg-[var(--safe-primary)] mr-2 rounded-sm"></div>
          <span class="fs-subtitle font-medium">{{ $t('modelsquare.pages_modelsquare_components_createsftdialog.resource_configuration_96d69044') }}</span>
        </div>

        <el-row :gutter="20">
          <el-col :span="12">
            <el-form-item :label="$t('modelsquare.pages_modelsquare_components_createsftdialog.image_50e19fda')" prop="image">
              <el-input v-model="form.image" :placeholder="$t('modelsquare.pages_modelsquare_components_createsftdialog.training_image_c7a0f1b7')" />
            </el-form-item>
          </el-col>
          <el-col :span="12">
            <el-form-item :label="$t('modelsquare.pages_modelsquare_components_createsftdialog.priority_886cbff9')" prop="priority">
              <el-select v-model="form.priority" class="w-full">
                <el-option
                  v-for="opt in sftConfig.options.priorityOptions"
                  :key="opt.value"
                  :label="opt.label"
                  :value="opt.value"
                />
              </el-select>
            </el-form-item>
          </el-col>
        </el-row>

        <el-row :gutter="20">
          <el-col :span="12">
            <el-form-item :label="$t('modelsquare.pages_modelsquare_components_createsftdialog.nodes_9e325452')" prop="nodeCount">
              <el-input-number
                v-model="form.nodeCount"
                :min="1"
                controls-position="right"
              />
            </el-form-item>
          </el-col>
          <el-col :span="12">
            <el-form-item :label="$t('modelsquare.pages_modelsquare_components_createsftdialog.gpus_a76783e1')" prop="gpuCount">
              <el-input-number
                v-model="form.gpuCount"
                :min="1"
                controls-position="right"
              />
            </el-form-item>
          </el-col>
        </el-row>

        <el-row :gutter="20">
          <el-col :span="12">
            <el-form-item label="CPU" prop="cpu">
              <el-input v-model="form.cpu" :placeholder="$t('modelsquare.pages_modelsquare_components_createsftdialog.e_g_128_46234a7c')" />
            </el-form-item>
          </el-col>
          <el-col :span="12">
            <el-form-item :label="$t('modelsquare.pages_modelsquare_components_createsftdialog.memory_89c8a285')" prop="memory">
              <el-input v-model="form.memory" :placeholder="$t('modelsquare.pages_modelsquare_components_createsftdialog.e_g_1024_588bb192')">
                <template #append>{{ $t('modelsquare.pages_modelsquare_components_createsftdialog.gi_20c7b482') }}</template>
              </el-input>
            </el-form-item>
          </el-col>
        </el-row>

        <el-row :gutter="20">
          <el-col :span="12">
            <el-form-item :label="$t('modelsquare.pages_modelsquare_components_createsftdialog.ephemeral_storage_666e7705')">
              <el-input v-model="form.ephemeralStorage" :placeholder="$t('modelsquare.pages_modelsquare_components_createsftdialog.e_g_300_24010f1b')">
                <template #append>{{ $t('modelsquare.pages_modelsquare_components_createsftdialog.gi_20c7b482') }}</template>
              </el-input>
            </el-form-item>
          </el-col>
        </el-row>

        <!-- Section 5: Output / Export -->
        <div class="flex items-center m-b-4 m-t-6">
          <div class="w-1 hx-16 bg-[var(--safe-primary)] mr-2 rounded-sm"></div>
          <span class="fs-subtitle font-medium">{{ $t('modelsquare.pages_modelsquare_components_createsftdialog.output_export_a112f16f') }}</span>
        </div>

        <el-row :gutter="20">
          <el-col :span="12">
            <el-form-item :label="$t('modelsquare.pages_modelsquare_components_createsftdialog.export_model_after_training_bd40113b')">
              <el-switch v-model="form.exportModel" />
            </el-form-item>
          </el-col>
        </el-row>
        <div class="text-xs text-gray-400 m-b-4" style="padding-left: 2px;"> {{ $t('modelsquare.pages_modelsquare_components_createsftdialog.when_enabled_training_output_will_be_exported_to_aea5be4f') }} </div>

        <!-- Section 6: Advanced Settings (collapsed) -->
        <el-collapse class="m-b-4">
          <el-collapse-item :title="$t('modelsquare.pages_modelsquare_components_createsftdialog.advanced_settings_c8fef35b')" name="advanced">
            <el-row :gutter="20">
              <el-col :span="12">
                <el-form-item :label="$t('modelsquare.pages_modelsquare_components_createsftdialog.timeout_seconds_e4ea9824')">
                  <el-input-number
                    v-model="form.timeout"
                    :min="0"
                    controls-position="right"
                  />
                </el-form-item>
              </el-col>
              <el-col :span="12">
                <el-form-item :label="$t('modelsquare.pages_modelsquare_components_createsftdialog.force_host_network_b1dd8a17')">
                  <el-switch v-model="form.forceHostNetwork" />
                </el-form-item>
              </el-col>
            </el-row>
          </el-collapse-item>
        </el-collapse>
      </template>
    </el-form>

    <template #footer>
      <el-button @click="handleClose">{{ $t('modelsquare.pages_modelsquare_components_createsftdialog.cancel_77dfd213') }}</el-button>
      <el-button
        type="primary"
        @click="handleSubmit"
        :loading="submitting"
        :disabled="configLoading || !sftConfig?.supported"
      > {{ $t('modelsquare.pages_modelsquare_components_createsftdialog.create_job_abccebe3') }} </el-button>
    </template>
  </el-dialog>
</template>

<script setup lang="ts">import { uiText as localizeUiText } from '@/i18n/locale'

import { ref, reactive, computed, watch } from 'vue'
import { ElMessage } from 'element-plus'
import { Loading } from '@element-plus/icons-vue'
import type { FormInstance, FormRules } from 'element-plus'
import { getSftConfig, createSftJob } from '@/services/sft'
import type { SftConfigResponse, SftTrainConfig } from '@/services/sft'
import { getDatasets } from '@/services/dataset'
import type { DatasetItem } from '@/services/dataset/type'
import type { PlaygroundModel } from '@/services/playground'
import { useWorkspaceStore } from '@/stores/workspace'

const props = defineProps<{
  visible: boolean
  model: PlaygroundModel | null
}>()

const emit = defineEmits<{
  'update:visible': [value: boolean]
  success: [workloadId: string]
}>()

const wsStore = useWorkspaceStore()

const dialogVisible = computed({
  get: () => props.visible,
  set: (val: boolean) => emit('update:visible', val),
})

// eslint-disable-next-line vue/no-dupe-keys
const visible = dialogVisible

const formRef = ref<FormInstance>()
const configLoading = ref(false)
const datasetsLoading = ref(false)
const submitting = ref(false)
const sftConfig = ref<SftConfigResponse | null>(null)
const datasets = ref<DatasetItem[]>([])

const defaultTrainConfig: SftTrainConfig = {
  peft: 'none',
  datasetFormat: 'alpaca',
  trainIters: 1000,
  globalBatchSize: 128,
  microBatchSize: 1,
  seqLength: 2048,
  finetuneLr: 0.0001,
  minLr: 0,
  lrWarmupIters: 50,
  evalInterval: 30,
  saveInterval: 50,
  precisionConfig: 'bf16_mixed',
  tensorModelParallelSize: 1,
  pipelineModelParallelSize: 1,
  contextParallelSize: 1,
  sequenceParallel: false,
  peftDim: 0,
  peftAlpha: 0,
  packedSequence: false,
}

const form = reactive({
  displayName: '',
  datasetId: '',
  exportModel: true,
  image: '',
  nodeCount: 1,
  gpuCount: 8,
  cpu: '128',
  memory: '1024',
  ephemeralStorage: '300',
  priority: 1,
  trainConfig: { ...defaultTrainConfig },
  timeout: 0,
  forceHostNetwork: false,
})

const formRules: FormRules = {
  displayName: [{ required: true, message: 'Please enter a job name', trigger: 'blur' }],
  datasetId: [{ required: true, message: 'Please select a dataset', trigger: 'change' }],
  image: [{ required: true, message: 'Image is required', trigger: 'blur' }],
  nodeCount: [{ required: true, message: 'Required', trigger: 'change' }],
  gpuCount: [{ required: true, message: 'Required', trigger: 'change' }],
  cpu: [{ required: true, message: 'Required', trigger: 'blur' }],
  memory: [{ required: true, message: 'Required', trigger: 'blur' }],
}

const loadConfig = async () => {
  if (!props.model?.id) return

  configLoading.value = true
  try {
    const res = await getSftConfig(props.model.id, wsStore.currentWorkspaceId || '')
    sftConfig.value = res as unknown as SftConfigResponse

    if (sftConfig.value.supported) {
      const d = sftConfig.value.defaults
      form.exportModel = d.exportModel
      form.image = d.image
      form.nodeCount = d.nodeCount
      form.gpuCount = d.gpuCount
      form.cpu = d.cpu
      form.memory = d.memory.replace(/Gi$/i, '')
      form.ephemeralStorage = d.ephemeralStorage.replace(/Gi$/i, '')
      form.priority = d.priority
      form.trainConfig = { ...d.trainConfig }
    }
  } catch (error) {
    ElMessage.error(localizeUiText("Failed to load SFT configuration"))
    console.error('Failed to load SFT config:', error)
  } finally {
    configLoading.value = false
  }
}

const loadDatasets = async () => {
  if (!sftConfig.value?.supported) return

  datasetsLoading.value = true
  try {
    const filter = sftConfig.value.datasetFilter
    const res = await getDatasets({
      datasetType: filter.datasetType,
      workspace: filter.workspace || wsStore.currentWorkspaceId,
    })
    datasets.value = (res as unknown as { items: DatasetItem[] }).items?.filter(
      (d) => d.status === 'Ready',
    ) || []
  } catch (error) {
    console.error('Failed to load datasets:', error)
    ElMessage.error(localizeUiText("Failed to load datasets"))
  } finally {
    datasetsLoading.value = false
  }
}

const handleSubmit = async () => {
  if (!formRef.value || !props.model) return

  await formRef.value.validate(async (valid) => {
    if (!valid) return

    submitting.value = true
    try {
      const res = await createSftJob({
        displayName: form.displayName,
        modelId: props.model!.id,
        datasetId: form.datasetId,
        workspace: wsStore.currentWorkspaceId || '',
        exportModel: form.exportModel,
        image: form.image,
        nodeCount: form.nodeCount,
        gpuCount: form.gpuCount,
        cpu: form.cpu,
        memory: `${form.memory}Gi`,
        ephemeralStorage: `${form.ephemeralStorage}Gi`,
        priority: form.priority,
        trainConfig: { ...form.trainConfig },
        timeout: form.timeout || undefined,
        forceHostNetwork: form.forceHostNetwork || undefined,
      })

      const result = res as unknown as { workloadId: string }
      ElMessage.success(localizeUiText("SFT job created successfully"))
      emit('success', result.workloadId)
      handleClose()
    } catch (error) {
      console.error('Failed to create SFT job:', error)
      ElMessage.error((error as Error).message || localizeUiText("Failed to create SFT job"))
    } finally {
      submitting.value = false
    }
  })
}

const handleClose = () => {
  formRef.value?.resetFields()
  sftConfig.value = null
  datasets.value = []
  form.displayName = ''
  form.datasetId = ''
  emit('update:visible', false)
}

watch(
  () => props.visible,
  async (val) => {
    if (val && props.model) {
      await loadConfig()
      if (sftConfig.value?.supported) {
        await loadDatasets()
      }
    }
  },
)
</script>

<style scoped lang="scss">
.model-info-card {
  padding: 12px 16px;
  background: var(--el-fill-color-light);
  border-radius: 8px;
  border: 1px solid var(--el-border-color-lighter);
}

.sft-dialog :deep(.el-dialog__body) {
  max-height: 65vh;
  overflow-y: auto;
}

:deep(.el-input-number) {
  width: 100%;
}

:deep(.el-form-item) {
  margin-bottom: 18px;
}
</style>
