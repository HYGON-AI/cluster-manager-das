<template>
  <el-dialog
    :model-value="visible"
    :title="cloneTaskId ? 'Clone Evaluation Task' : 'Create Evaluation Task'"
    width="650"
    @close="handleClose"
    :close-on-click-modal="false"
    destroy-on-close
    @open="onOpen"
  >
    <el-form
      ref="ruleFormRef"
      :model="form"
      label-width="110px"
      class="p-x-2"
      :rules="rules"
      v-loading="loading"
    >
      <!-- Basic Information -->
      <div class="section-header">
        <div class="section-title">{{ $t('evaluation.pages_evaluation_components_createdialog.basic_information_b0d5be39') }}</div>
        <div class="section-subtitle">{{ $t('evaluation.pages_evaluation_components_createdialog.configure_task_name_and_inference_service_e3e8943c') }}</div>
      </div>

      <el-form-item :label="$t('evaluation.pages_evaluation_components_createdialog.name_709a2322')" prop="name">
        <el-input v-model="form.name" :placeholder="$t('evaluation.pages_evaluation_components_createdialog.enter_task_name_6dbf6b23')" />
      </el-form-item>

      <el-form-item :label="$t('evaluation.pages_evaluation_components_createdialog.service_329cb8b6')" prop="serviceId">
        <el-select
          v-model="form.serviceId"
          :placeholder="$t('evaluation.pages_evaluation_components_createdialog.select_inference_service_7ce9dc71')"
          filterable
          class="w-full"
          @change="onServiceChange"
        >
          <el-option
            v-for="item in services"
            :key="item.serviceId"
            :label="item.displayName"
            :value="item.serviceId"
          >
            <div class="flex flex-col">
              <span>{{ item.displayName }}</span>
              <span class="text-xs text-gray-400">{{ item.modelName }}</span>
            </div>
          </el-option>
        </el-select>
      </el-form-item>

      <!-- Benchmark Configuration -->
      <div class="section-header">
        <div class="section-title">{{ $t('evaluation.pages_evaluation_components_createdialog.benchmarks_4f46ac72') }}</div>
        <div class="section-subtitle">{{ $t('evaluation.pages_evaluation_components_createdialog.select_evaluation_datasets_and_sample_limits_f9766c9f') }}</div>
      </div>

      <el-form-item prop="benchmarks" required label-width="0">
        <div class="w-full">
          <div
            v-for="(benchmark, index) in form.benchmarks"
            :key="benchmark.uid"
            class="benchmark-item"
          >
            <div class="benchmark-header">
              <span class="benchmark-index">#{{ index + 1 }}</span>
              <el-button
                type="danger"
                link
                size="small"
                @click="removeBenchmark(index)"
                v-if="form.benchmarks.length > 1"
              > {{ $t('evaluation.pages_evaluation_components_createdialog.remove_e963907d') }} </el-button>
            </div>

            <el-form-item
              :prop="`benchmarks.${index}.datasetId`"
              :rules="[{ required: true, message: 'Dataset is required', trigger: 'change' }]"
              :label="$t('evaluation.pages_evaluation_components_createdialog.dataset_10526894')"
              label-width="110px"
              class="m-b-2"
            >
              <el-select
                v-model="benchmark.datasetId"
                :placeholder="$t('evaluation.pages_evaluation_components_createdialog.select_dataset_acbdec45')"
                filterable
                class="w-full"
              >
                <el-option
                  v-for="dataset in datasets"
                  :key="dataset.datasetId"
                  :label="dataset.displayName"
                  :value="dataset.datasetId"
                >
                  <div class="flex flex-col">
                    <span>{{ dataset.displayName }}</span>
                    <span class="text-xs text-gray-400">{{ dataset.description }}</span>
                  </div>
                </el-option>
              </el-select>
            </el-form-item>

            <el-form-item :label="$t('evaluation.pages_evaluation_components_createdialog.limit_24d948e4')" label-width="110px" class="m-b-0">
              <el-input-number
                v-model="benchmark.limit"
                :min="1"
                :max="10000"
                :placeholder="$t('evaluation.pages_evaluation_components_createdialog.optional_0c6c4102')"
                style="width: 160px"
              />
              <span class="text-xs text-gray-400 ml-2">{{ $t('evaluation.pages_evaluation_components_createdialog.leave_empty_to_use_all_samples_e4563e86') }}</span>
            </el-form-item>
          </div>

          <el-button @click="addBenchmark" class="w-full m-t-2" size="small"> {{ $t('evaluation.pages_evaluation_components_createdialog.add_dataset_c2952bba') }} </el-button>
        </div>
      </el-form-item>

      <!-- Judge Configuration (Optional) -->
      <div class="section-header">
        <div class="section-title"> {{ $t('evaluation.pages_evaluation_components_createdialog.judge_model_aaf0de17') }} <el-tag size="small" type="info" class="ml-2">{{ $t('evaluation.pages_evaluation_components_createdialog.optional_0c6c4102') }}</el-tag>
        </div>
        <div class="section-subtitle">{{ $t('evaluation.pages_evaluation_components_createdialog.configure_external_judge_model_for_evaluation_c631828e') }}</div>
      </div>

      <el-form-item label-width="0">
        <el-checkbox v-model="enableJudge">{{ $t('evaluation.pages_evaluation_components_createdialog.enable_judge_model_012e0838') }}</el-checkbox>
      </el-form-item>

      <template v-if="enableJudge">
        <el-form-item :label="$t('evaluation.pages_evaluation_components_createdialog.judge_service_df2814b3')" prop="judgeServiceId">
          <el-select
            v-model="form.judgeServiceId"
            :placeholder="$t('evaluation.pages_evaluation_components_createdialog.select_judge_service_1cf8a17a')"
            filterable
            class="w-full"
            @change="onJudgeServiceChange"
          >
            <el-option
              v-for="item in availableJudgeServices"
              :key="item.serviceId"
              :label="item.displayName"
              :value="item.serviceId"
            >
              <div class="flex flex-col">
                <span>{{ item.displayName }}</span>
                <span class="text-xs text-gray-400">{{ item.modelName }}</span>
              </div>
            </el-option>
          </el-select>
        </el-form-item>
      </template>

      <!-- Advanced Settings -->
      <div class="section-header">
        <div class="section-title">{{ $t('evaluation.pages_evaluation_components_createdialog.advanced_4d064726') }}</div>
        <div class="section-subtitle">{{ $t('evaluation.pages_evaluation_components_createdialog.timeout_concurrency_and_other_configurations_3433077d') }}</div>
      </div>

      <el-form-item :label="$t('evaluation.pages_evaluation_components_createdialog.timeout_d4c45de0')" prop="timeoutSecond">
        <el-input-number v-model="form.timeoutSecond" :min="60" :max="86400" style="width: 160px" />
        <span class="text-xs text-gray-400 ml-2">{{ $t('evaluation.pages_evaluation_components_createdialog.seconds_7febce03') }}</span>
      </el-form-item>

      <el-form-item :label="$t('evaluation.pages_evaluation_components_createdialog.concurrency_2ec390bf')" prop="concurrency">
        <el-input-number v-model="form.concurrency" :min="1" :max="128" style="width: 160px" />
        <span class="text-xs text-gray-400 ml-2">{{ $t('evaluation.pages_evaluation_components_createdialog.parallel_requests_5e47f4ff') }}</span>
      </el-form-item>
    </el-form>

    <template #footer>
      <div class="dialog-footer">
        <el-button @click="handleClose">{{ $t('evaluation.pages_evaluation_components_createdialog.cancel_77dfd213') }}</el-button>
        <el-button type="primary" @click="onSubmit" :loading="submitting">
          {{ cloneTaskId ? $uiText("Clone") : $uiText("Create") }}
        </el-button>
      </div>
    </template>
  </el-dialog>
</template>

<script lang="ts" setup>import { uiText as localizeUiText } from '@/i18n/locale'

import { ref, reactive, computed, watch } from 'vue'
import { ElMessage, type FormInstance, type FormRules } from 'element-plus'
import { useWorkspaceStore } from '@/stores/workspace'
import { getAvailableServices, getEvaluationTaskDetail } from '@/services/evaluations'
import { getDatasets } from '@/services/dataset'
import { addOpsjobs } from '@/services/opsjobs'
import type { AvailableService } from '@/services/evaluations/type'
import type { DatasetItem } from '@/services/dataset/type'

const props = defineProps<{
  visible: boolean
  cloneTaskId?: string
}>()

const emit = defineEmits(['update:visible', 'success', 'close'])

const workspaceStore = useWorkspaceStore()
const ruleFormRef = ref<FormInstance>()
const loading = ref(false)
const submitting = ref(false)
const services = ref<AvailableService[]>([])
const datasets = ref<DatasetItem[]>([])
const enableJudge = ref(false)

interface BenchmarkItem {
  uid: string
  datasetId: string
  limit?: number
}

const initialForm = {
  name: '',
  serviceId: '',
  serviceType: '',
  benchmarks: [] as BenchmarkItem[],
  judgeServiceId: '',
  judgeServiceType: '',
  timeoutSecond: 7200,
  concurrency: 32,
}

const form = reactive({ ...initialForm })

const rules = reactive<FormRules>({
  name: [{ required: true, message: 'Please enter task name', trigger: 'blur' }],
  serviceId: [{ required: true, message: 'Please select a service', trigger: 'change' }],
  benchmarks: [
    {
      required: true,
      message: 'At least one dataset is required',
      trigger: 'change',
      validator: (_rule, _value, callback) => {
        if (form.benchmarks.length === 0) {
          callback(new Error('At least one dataset is required'))
        } else {
          callback()
        }
      },
    },
  ],
  judgeServiceId: [
    {
      validator: (_rule, _value, callback) => {
        if (enableJudge.value && !form.judgeServiceId) {
          callback(new Error('Judge service is required'))
        } else {
          callback()
        }
      },
      trigger: 'change',
    },
  ],
})

const addBenchmark = () => {
  form.benchmarks.push({
    uid: Date.now().toString() + Math.random(),
    datasetId: '',
    limit: undefined,
  })
}

const removeBenchmark = (index: number) => {
  form.benchmarks.splice(index, 1)
}

const onServiceChange = () => {
  const service = services.value.find((s) => s.serviceId === form.serviceId)
  if (service) {
    form.serviceType = service.serviceType
  }
  // Clear judge service if it's the same as inference service
  if (form.judgeServiceId === form.serviceId) {
    form.judgeServiceId = ''
    form.judgeServiceType = ''
  }
}

const onJudgeServiceChange = () => {
  const service = services.value.find((s) => s.serviceId === form.judgeServiceId)
  if (service) {
    form.judgeServiceType = service.serviceType
  }
}

// Filter out the selected inference service from judge service options
const availableJudgeServices = computed(() => {
  return services.value.filter((s) => s.serviceId !== form.serviceId)
})

const fetchServices = async () => {
  try {
    const res = await getAvailableServices({
      workspace: workspaceStore.currentWorkspaceId,
    })
    services.value = res.items || []
  } catch (error) {
    console.error('Failed to fetch available services:', error)
    ElMessage.error(localizeUiText("Failed to load available services"))
  }
}

const fetchDatasets = async () => {
  try {
    const res = await getDatasets({
      datasetType: 'evaluation',
      workspace: workspaceStore.currentWorkspaceId,
    })
    datasets.value = res.items || []
  } catch (error) {
    console.error('Failed to fetch datasets:', error)
    ElMessage.error(localizeUiText("Failed to load datasets"))
  }
}

const loadCloneData = async () => {
  if (!props.cloneTaskId) return

  try {
    const detail = await getEvaluationTaskDetail(props.cloneTaskId)

    // Prefill form with cloned data
    form.name = detail.taskName || ''
    form.serviceId = detail.serviceId || ''
    form.serviceType = detail.serviceType || ''

    // Prefill benchmarks
    if (detail.benchmarks && detail.benchmarks.length > 0) {
      form.benchmarks = detail.benchmarks.map((b) => ({
        uid: Date.now().toString() + Math.random(),
        datasetId: b.datasetId,
        limit: b.limit,
      }))
    } else {
      addBenchmark()
    }

    // Prefill judge configuration if exists
    if (detail.judgeServiceId) {
      enableJudge.value = true
      form.judgeServiceId = detail.judgeServiceId
      form.judgeServiceType = detail.judgeServiceType || ''
    }

    form.concurrency = detail.concurrency || 32
    form.timeoutSecond = detail.timeout || 7200
  } catch (error) {
    console.error('Failed to load task for cloning:', error)
    ElMessage.error(localizeUiText("Failed to load task data"))
    addBenchmark()
  }
}

const onOpen = async () => {
  loading.value = true
  try {
    // Reset form
    Object.assign(form, initialForm)
    form.benchmarks = []
    enableJudge.value = false
    ruleFormRef.value?.clearValidate()

    // Fetch data
    await Promise.all([fetchServices(), fetchDatasets()])

    // Load clone data if cloneTaskId is provided
    if (props.cloneTaskId) {
      await loadCloneData()
    } else {
      // Add first benchmark by default for new tasks
      addBenchmark()
    }
  } finally {
    loading.value = false
  }
}

const handleClose = () => {
  emit('update:visible', false)
  emit('close')
}

const onSubmit = async () => {
  if (!ruleFormRef.value) return

  try {
    await ruleFormRef.value.validate()

    submitting.value = true

    // Prepare benchmarks data
    const benchmarksData = form.benchmarks
      .filter((b) => b.datasetId)
      .map((b) => ({
        datasetId: b.datasetId,
        ...(b.limit ? { limit: b.limit } : {}),
      }))

    // Prepare inputs for OpsJob
    const inputs = [
      { name: 'eval.service.id', value: form.serviceId },
      { name: 'eval.service.type', value: form.serviceType },
      { name: 'eval.benchmarks', value: JSON.stringify(benchmarksData) },
      { name: 'eval.concurrency', value: String(form.concurrency) },
      { name: 'workspace', value: workspaceStore.currentWorkspaceId || '' },
    ]

    // Add judge configuration if enabled
    if (enableJudge.value && form.judgeServiceId) {
      inputs.push({
        name: 'eval.judge',
        value: JSON.stringify({
          serviceId: form.judgeServiceId,
          serviceType: form.judgeServiceType,
        }),
      })
    }

    // Create evaluation task via OpsJob
    await addOpsjobs({
      name: form.name,
      type: 'evaluation',
      inputs,
      timeoutSecond: form.timeoutSecond,
    })

    const successMsg = props.cloneTaskId
      ? 'Evaluation task cloned successfully'
      : 'Evaluation task created successfully'
    ElMessage.success(successMsg)
    handleClose()
    emit('success')
  } catch (error: unknown) {
    if (error && typeof error === 'object' && !(error instanceof Error)) {
      const fields = error as Record<string, Array<{ message?: string }>>
      const firstKey = Object.keys(fields)[0]
      const firstMsg = fields[firstKey]?.[0]?.message || 'Invalid form'
      ElMessage.error(firstMsg)
    }
  } finally {
    submitting.value = false
  }
}

// Watch workspace change
watch(
  () => workspaceStore.currentWorkspaceId,
  () => {
    if (props.visible) {
      fetchServices()
      fetchDatasets()
    }
  },
)
</script>

<style scoped>
.section-header {
  margin-bottom: 20px;
  margin-top: 24px;
}

.section-header:first-child {
  margin-top: 0;
}

.section-title {
  font-size: var(--fs-subtitle);
  font-weight: 600;
  color: var(--el-text-color-primary);
  display: flex;
  align-items: center;
}

.section-subtitle {
  font-size: 13px;
  color: var(--el-text-color-secondary);
  margin-top: 4px;
}

.benchmark-item {
  background: var(--el-fill-color-lighter);
  border: 1px solid var(--el-border-color-lighter);
  border-radius: 6px;
  padding: 16px;
  margin-bottom: 12px;
  transition: all 0.3s;
}

.benchmark-item:hover {
  border-color: var(--el-border-color);
  box-shadow: 0 2px 4px rgba(0, 0, 0, 0.04);
}

.benchmark-header {
  display: flex;
  align-items: center;
  justify-content: space-between;
  margin-bottom: 12px;
  padding-bottom: 8px;
  border-bottom: 1px solid var(--el-border-color-lighter);
}

.benchmark-index {
  font-size: 13px;
  font-weight: 600;
  color: var(--el-text-color-secondary);
}

:deep(.el-select-dropdown__item) {
  height: auto;
  padding: 8px 20px;
}

:deep(.el-form-item) {
  margin-bottom: 18px;
}

:deep(.benchmark-item .el-form-item) {
  margin-bottom: 12px;
}

:deep(.benchmark-item .el-form-item:last-child) {
  margin-bottom: 0;
}
</style>
