<template>
  <el-dialog
    :model-value="visible"
    :title="$t('sandboxworkload.pages_sandboxworkload_components_editdialog.edit_sandbox_workload_028c08f4')"
    width="480"
    @close="emit('update:visible', false)"
    :close-on-click-modal="false"
    destroy-on-close
  >
    <el-form
      ref="formRef"
      :model="form"
      label-width="auto"
      class="p-x-4 p-y-2"
      v-loading="loading"
    >
      <el-form-item :label="$t('sandboxworkload.pages_sandboxworkload_components_editdialog.priority_886cbff9')">
        <el-select v-model="form.priority" class="w-full">
          <el-option
            v-for="(label, val) in PRIORITY_LABEL_MAP"
            :key="val"
            :label="label"
            :value="Number(val)"
          />
        </el-select>
      </el-form-item>

      <el-form-item :label="$t('sandboxworkload.pages_sandboxworkload_components_editdialog.timeout_d4c45de0')">
        <el-input-number
          v-model="form.timeout"
          :min="0"
          :step="1"
          controls-position="right"
          class="w-full"
        />
        <div class="text-xs text-gray-400 mt-1">{{ $t('sandboxworkload.pages_sandboxworkload_components_editdialog.duration_in_seconds_0_means_no_timeout_f74298a2') }}</div>
      </el-form-item>
    </el-form>

    <template #footer>
      <el-button @click="emit('update:visible', false)">{{ $t('sandboxworkload.pages_sandboxworkload_components_editdialog.cancel_77dfd213') }}</el-button>
      <el-button type="primary" :loading="submitting" @click="handleSubmit">{{ $t('sandboxworkload.pages_sandboxworkload_components_editdialog.save_efc007a3') }}</el-button>
    </template>
  </el-dialog>
</template>

<script setup lang="ts">import { uiText as localizeUiText } from '@/i18n/locale'

import { ref, reactive, watch } from 'vue'
import { ElMessage } from 'element-plus'
import type { FormInstance } from 'element-plus'
import { editWorkload, getWorkloadDetail } from '@/services'
import { type PriorityValue, PRIORITY_LABEL_MAP } from '@/services/workload/type'

const props = defineProps<{
  visible: boolean
  workloadId: string
}>()

const emit = defineEmits<{
  'update:visible': [value: boolean]
  success: []
}>()

const formRef = ref<FormInstance>()
const loading = ref(false)
const submitting = ref(false)

const form = reactive({
  priority: 1 as number,
  timeout: 0 as number,
})

const loadWorkload = async () => {
  if (!props.workloadId) return
  loading.value = true
  try {
    const res = await getWorkloadDetail(props.workloadId)
    form.priority = (res as any)?.priority ?? 1
    form.timeout = (res as any)?.timeout ?? 0
  } catch {
    ElMessage.error(localizeUiText("Failed to load workload details"))
  } finally {
    loading.value = false
  }
}

const handleSubmit = async () => {
  submitting.value = true
  try {
    await editWorkload(props.workloadId, {
      priority: form.priority,
    })
    ElMessage.success(localizeUiText("Workload updated"))
    emit('success')
    emit('update:visible', false)
  } catch (err) {
    ElMessage.error((err as Error).message || localizeUiText("Failed to update workload"))
  } finally {
    submitting.value = false
  }
}

watch(
  () => props.visible,
  (val) => {
    if (val && props.workloadId) loadWorkload()
  },
)
</script>
