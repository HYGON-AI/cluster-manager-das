<template>
  <el-dialog
    :model-value="visible"
    :title="$t('a2a.pages_a2a_components_registerdialog.register_agent_01705288')"
    width="600"
    @close="$emit('update:visible', false)"
    :close-on-click-modal="false"
    destroy-on-close
    @open="onOpen"
  >
    <el-form
      ref="formRef"
      :model="form"
      :rules="rules"
      label-width="auto"
      style="max-width: 600px"
      class="p-5"
    >
      <el-form-item :label="$t('a2a.pages_a2a_components_registerdialog.service_name_5a6be7a0')" prop="serviceName">
        <el-input v-model="form.serviceName" clearable :placeholder="$t('a2a.pages_a2a_components_registerdialog.e_g_my_agent_26834c0b')" />
      </el-form-item>
      <el-form-item :label="$t('a2a.pages_a2a_components_registerdialog.display_name_8d6b3481')" prop="displayName">
        <el-input v-model="form.displayName" clearable :placeholder="$t('a2a.pages_a2a_components_registerdialog.e_g_my_agent_62b84bcc')" />
      </el-form-item>
      <el-form-item :label="$t('a2a.pages_a2a_components_registerdialog.endpoint_92ec6350')" prop="endpoint">
        <el-input v-model="form.endpoint" clearable :placeholder="$t('a2a.pages_a2a_components_registerdialog.e_g_http_my_agent_8080_2a592fc1')" />
      </el-form-item>
      <el-form-item :label="$t('a2a.pages_a2a_components_registerdialog.a2a_path_prefix_2e2d5a5a')" prop="a2aPathPrefix">
        <el-input v-model="form.a2aPathPrefix" clearable placeholder="/a2a" />
      </el-form-item>
      <el-form-item :label="$t('a2a.pages_a2a_components_registerdialog.description_55f8ebc8')">
        <el-input
          v-model="form.description"
          type="textarea"
          :rows="3"
          :placeholder="$t('a2a.pages_a2a_components_registerdialog.optional_description_a6eacf69')"
        />
      </el-form-item>
    </el-form>

    <template #footer>
      <div class="dialog-footer">
        <el-button @click="$emit('update:visible', false)" :disabled="submitLoading"> {{ $t('a2a.pages_a2a_components_registerdialog.cancel_77dfd213') }} </el-button>
        <el-button type="primary" :loading="submitLoading" @click="onSubmit"> {{ $t('a2a.pages_a2a_components_registerdialog.register_d672995a') }} </el-button>
      </div>
    </template>
  </el-dialog>
</template>

<script lang="ts" setup>import { uiText as localizeUiText } from '@/i18n/locale'

import { ref, reactive, computed, nextTick } from 'vue'
import { ElMessage, type FormInstance, type FormRules } from 'element-plus'
import { registerA2AService } from '@/services'

defineProps<{ visible: boolean }>()
const emit = defineEmits<{
  'update:visible': [value: boolean]
  success: []
}>()

const formRef = ref<FormInstance>()
const submitLoading = ref(false)

const initialForm = () => ({
  serviceName: '',
  displayName: '',
  endpoint: '',
  a2aPathPrefix: '/a2a',
  description: '',
})

const form = reactive({ ...initialForm() })

const rules = computed<FormRules>(() => ({
  serviceName: [{ required: true, message: 'Please input service name', trigger: 'blur' }],
  displayName: [{ required: true, message: 'Please input display name', trigger: 'blur' }],
  endpoint: [{ required: true, message: 'Please input endpoint', trigger: 'blur' }],
  a2aPathPrefix: [{ required: true, message: 'Please input A2A path prefix', trigger: 'blur' }],
}))

const onOpen = async () => {
  formRef.value?.resetFields()
  Object.assign(form, initialForm())
  await nextTick()
}

const onSubmit = async () => {
  if (!formRef.value) return
  try {
    await formRef.value.validate()
    submitLoading.value = true
    await registerA2AService(form)
    ElMessage.success(localizeUiText("Agent registered successfully"))
    emit('update:visible', false)
    emit('success')
  } catch (err) {
    if (err && typeof err === 'object' && !(err instanceof Error)) {
      const fields = err as Record<string, Array<{ message?: string }>>
      const firstKey = Object.keys(fields)[0]
      const firstMsg = fields[firstKey]?.[0]?.message || 'Invalid form'
      formRef.value?.scrollToField?.(firstKey as any)
      ElMessage.error(firstMsg)
    }
  } finally {
    submitLoading.value = false
  }
}
</script>
