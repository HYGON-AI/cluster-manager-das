<template>
  <el-drawer
    :model-value="visible"
    :title="$t('modeloptimization.pages_modeloptimization_components_createtaskdrawer.create_optimization_task_54e7e962')"
    direction="rtl"
    size="780px"
    destroy-on-close
    append-to-body
    :before-close="handleClose"
    :z-index="2001"
  >
    <div class="drawer-body">
      <el-form ref="formRef" :model="form" :rules="rules" label-width="auto" label-position="top">
        <!-- Basic -->
        <div class="section-card">
          <div class="section-header">
            <span class="section-bar" />
            <span class="section-title">{{ $t('modeloptimization.pages_modeloptimization_components_createtaskdrawer.basic_aa2c96da') }}</span>
          </div>

          <el-form-item :label="$t('modeloptimization.pages_modeloptimization_components_createtaskdrawer.model_68c2cc7f')" prop="modelId">
            <el-select
              v-model="form.modelId"
              filterable
              :placeholder="$t('modeloptimization.pages_modeloptimization_components_createtaskdrawer.select_a_model_9eea8588')"
              style="width: 100%"
              :loading="modelsLoading"
            >
              <el-option
                v-for="m in readyModels"
                :key="m.id"
                :label="m.displayName"
                :value="m.id"
              />
            </el-select>
          </el-form-item>


          <el-form-item :label="$t('modeloptimization.pages_modeloptimization_components_createtaskdrawer.display_name_8d6b3481')" prop="displayName">
            <el-input v-model="form.displayName" :placeholder="$t('modeloptimization.pages_modeloptimization_components_createtaskdrawer.optional_display_name_d7b98700')" />
          </el-form-item>

          <el-form-item :label="$t('modeloptimization.pages_modeloptimization_components_createtaskdrawer.mode_a7b93d21')">
            <el-radio-group v-model="form.mode">
              <el-radio value="local">{{ $t('modeloptimization.pages_modeloptimization_components_createtaskdrawer.local_dc99d54d') }}</el-radio>
              <el-radio value="claw">{{ $t('modeloptimization.pages_modeloptimization_components_createtaskdrawer.claw_47451c0d') }}</el-radio>
            </el-radio-group>
          </el-form-item>
        </div>

        <!-- Inference -->
        <div class="section-card">
          <div class="section-header">
            <span class="section-bar" />
            <span class="section-title">{{ $t('modeloptimization.pages_modeloptimization_components_createtaskdrawer.inference_configuration_fc3c8dfc') }}</span>
          </div>

          <el-row :gutter="16">
            <el-col :span="12">
              <el-form-item :label="$t('modeloptimization.pages_modeloptimization_components_createtaskdrawer.framework_fb001b2c')">
                <el-select v-model="form.framework" style="width: 100%">
                  <el-option v-for="f in FRAMEWORK_OPTIONS" :key="f" :label="f" :value="f" />
                </el-select>
              </el-form-item>
            </el-col>
            <el-col :span="12">
              <el-form-item :label="$t('modeloptimization.pages_modeloptimization_components_createtaskdrawer.precision_3dd4db5c')">
                <el-select v-model="form.precision" style="width: 100%">
                  <el-option v-for="p in PRECISION_OPTIONS" :key="p" :label="p" :value="p" />
                </el-select>
              </el-form-item>
            </el-col>
          </el-row>

          <el-row :gutter="16">
            <el-col :span="8">
              <el-form-item :label="$t('modeloptimization.pages_modeloptimization_components_createtaskdrawer.gpu_type_d7489821')">
                <el-select v-model="form.gpuType" style="width: 100%">
                  <el-option
                    v-for="g in GPU_TYPE_OPTIONS"
                    :key="g.value"
                    :label="g.label"
                    :value="g.value"
                  />
                </el-select>
              </el-form-item>
            </el-col>
            <el-col :span="8">
              <el-form-item label="TP">
                <el-input-number v-model="form.tp" :min="1" :max="8" style="width: 100%" />
              </el-form-item>
            </el-col>
            <el-col :span="8">
              <el-form-item label="EP">
                <el-input-number v-model="form.ep" :min="1" :max="8" style="width: 100%" />
              </el-form-item>
            </el-col>
          </el-row>

          <el-row :gutter="16">
            <el-col :span="8">
              <el-form-item label="ISL">
                <el-input-number v-model="form.isl" :min="1" style="width: 100%" />
              </el-form-item>
            </el-col>
            <el-col :span="8">
              <el-form-item label="OSL">
                <el-input-number v-model="form.osl" :min="1" style="width: 100%" />
              </el-form-item>
            </el-col>
            <el-col :span="8">
              <el-form-item :label="$t('modeloptimization.pages_modeloptimization_components_createtaskdrawer.concurrency_2ec390bf')">
                <el-input-number v-model="form.concurrency" :min="1" style="width: 100%" />
              </el-form-item>
            </el-col>
          </el-row>
        </div>

        <!-- Kernel Optimization -->
        <div class="section-card">
          <div class="section-header">
            <span class="section-bar" />
            <span class="section-title">{{ $t('modeloptimization.pages_modeloptimization_components_createtaskdrawer.kernel_optimization_ee65ecc0') }}</span>
          </div>

          <el-form-item :label="$t('modeloptimization.pages_modeloptimization_components_createtaskdrawer.kernel_backends_413e71dd')">
            <el-checkbox-group v-model="form.kernelBackends">
              <el-checkbox
                v-for="b in KERNEL_BACKEND_OPTIONS"
                :key="b"
                :value="b"
                :label="b"
              />
            </el-checkbox-group>
          </el-form-item>

          <el-form-item :label="$t('modeloptimization.pages_modeloptimization_components_createtaskdrawer.geak_step_limit_544c4ddd')">
            <el-input-number v-model="form.geakStepLimit" :min="1" :max="1000" style="width: 200px" />
          </el-form-item>
        </div>

        <!-- Advanced -->
        <div class="section-card">
          <div class="section-header">
            <span class="section-bar" />
            <span class="section-title">{{ $t('modeloptimization.pages_modeloptimization_components_createtaskdrawer.advanced_4d064726') }}</span>
          </div>

          <el-form-item :label="$t('modeloptimization.pages_modeloptimization_components_createtaskdrawer.image_50e19fda')">
            <el-input v-model="form.image" :placeholder="$t('modeloptimization.pages_modeloptimization_components_createtaskdrawer.leave_empty_for_default_54858e29')" />
          </el-form-item>

          <el-form-item :label="$t('modeloptimization.pages_modeloptimization_components_createtaskdrawer.results_path_5e89bb49')">
            <el-input v-model="form.resultsPath" placeholder="/workspace/hyperloom/" />
          </el-form-item>

          <el-row :gutter="16" v-if="form.mode === 'claw'">
            <el-col :span="6">
              <el-form-item :label="$t('modeloptimization.pages_modeloptimization_components_createtaskdrawer.ray_replica_f1ef0612')">
                <el-input-number v-model="form.rayReplica" :min="1" style="width: 100%" />
              </el-form-item>
            </el-col>
            <el-col :span="6">
              <el-form-item :label="$t('modeloptimization.pages_modeloptimization_components_createtaskdrawer.ray_gpu_e818be2f')">
                <el-input-number v-model="form.rayGpu" :min="1" style="width: 100%" />
              </el-form-item>
            </el-col>
            <el-col :span="6">
              <el-form-item :label="$t('modeloptimization.pages_modeloptimization_components_createtaskdrawer.ray_cpu_834b7454')">
                <el-input-number v-model="form.rayCpu" :min="1" style="width: 100%" />
              </el-form-item>
            </el-col>
            <el-col :span="6">
              <el-form-item :label="$t('modeloptimization.pages_modeloptimization_components_createtaskdrawer.ray_memory_gi_20522587')">
                <el-input-number v-model="form.rayMemory" :min="1" style="width: 100%" />
              </el-form-item>
            </el-col>
          </el-row>
        </div>
      </el-form>
    </div>

    <template #footer>
      <el-button @click="handleClose">{{ $t('modeloptimization.pages_modeloptimization_components_createtaskdrawer.cancel_77dfd213') }}</el-button>
      <el-button type="primary" :loading="submitting" @click="handleSubmit"> {{ $t('modeloptimization.pages_modeloptimization_components_createtaskdrawer.create_task_00c7859e') }} </el-button>
    </template>
  </el-drawer>
</template>

<script lang="ts" setup>import { uiText as localizeUiText } from '@/i18n/locale'

import { ref, reactive, watch } from 'vue'
import type { FormInstance, FormRules } from 'element-plus'
import { ElMessage, ElMessageBox } from 'element-plus'
import { createOptimizationTask } from '@/services/model-optimization'
import type { CreateOptimizationTaskPayload } from '@/services/model-optimization/type'
import { getModelsList } from '@/services/playground'
import { useRouter } from 'vue-router'

const FRAMEWORK_OPTIONS = ['sglang', 'vllm']
const PRECISION_OPTIONS = ['FP4', 'FP8', 'INT4', 'BF16']
const KERNEL_BACKEND_OPTIONS = ['GEAK', 'Claude Code', 'Codex']
const GPU_TYPE_OPTIONS = [
  { value: 'MI300X', label: 'MI300X' },
  { value: 'MI325X', label: 'MI325X' },
  { value: 'MI355X', label: 'MI355X' },
]

const props = defineProps<{ visible: boolean }>()
const emit = defineEmits<{
  'update:visible': [val: boolean]
  success: []
}>()

const router = useRouter()

const formRef = ref<FormInstance>()
const submitting = ref(false)
const modelsLoading = ref(false)
const readyModels = ref<Array<{ id: string; displayName: string }>>([])

const defaultForm = (): CreateOptimizationTaskPayload => ({
  modelId: '',
  workspace: 'core42-sandbox',
  displayName: '',
  mode: 'local',
  framework: 'sglang',
  precision: 'FP4',
  tp: 1,
  ep: 1,
  gpuType: 'MI355X',
  isl: 1024,
  osl: 1024,
  concurrency: 64,
  kernelBackends: ['Claude Code'],
  geakStepLimit: 100,
  image: '',
  resultsPath: '/workspace/hyperloom/',
  rayReplica: 1,
  rayGpu: 1,
  rayCpu: 32,
  rayMemory: 128,
})

const form = reactive(defaultForm())

const rules: FormRules = {
  modelId: [{ required: true, message: 'Please select a model', trigger: 'change' }],
}

watch(() => props.visible, (v) => {
  if (v) {
    Object.assign(form, defaultForm())
    loadModels()
  }
})

const loadModels = async () => {
  modelsLoading.value = true
  try {
    const raw = await getModelsList({})
    const res = (raw as any)?.data ?? raw
    const items = res?.items || []
    readyModels.value = items.filter((m: any) => m.phase === 'Ready')
  } catch {
    ElMessage.error(localizeUiText("Failed to load models"))
  } finally {
    modelsLoading.value = false
  }
}

const handleClose = async () => {
  try {
    await ElMessageBox.confirm(localizeUiText("Discard unsaved changes?"), localizeUiText("Confirm"), {
      confirmButtonText: localizeUiText("Discard"),
      cancelButtonText: localizeUiText("Keep Editing"),
      type: 'warning',
    })
    emit('update:visible', false)
  } catch {
    // keep editing
  }
}

const handleSubmit = async () => {
  if (!formRef.value) return
  const valid = await formRef.value.validate().catch(() => false)
  if (!valid) return

  submitting.value = true
  try {
    const payload: CreateOptimizationTaskPayload = { ...form }
    if (!payload.image) delete payload.image
    if (!payload.displayName) delete payload.displayName

    const task = await createOptimizationTask(payload)
    ElMessage.success(localizeUiText("Task created"))
    emit('update:visible', false)
    emit('success')
    router.push(`/model-optimization/${task.id}`)
  } catch (e: any) {
    ElMessage.error(e?.message || localizeUiText("Failed to create task"))
  } finally {
    submitting.value = false
  }
}
</script>

<style scoped>
.drawer-body {
  padding: 0 16px 16px;
  overflow-y: auto;
  max-height: calc(100vh / var(--zoom) - 140px);
}
.section-card {
  padding: 16px;
  margin-bottom: 16px;
  border-radius: 8px;
  background: var(--el-fill-color-lighter);
}
.section-header {
  display: flex;
  align-items: center;
  gap: 8px;
  margin-bottom: 16px;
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
.w-full {
  width: 100%;
}
</style>
