<template>
  <el-dialog
    :model-value="visible"
    @update:model-value="$emit('update:visible', $event)"
    :title="$t('deploy.pages_deploy_components_approvaldialog.approve_deployment_request_1937fc12')"
    width="600px"
    :close-on-click-modal="false"
  >
    <el-form ref="formRef" :model="form" label-width="120px" :rules="rules">
      <el-form-item :label="$t('deploy.pages_deploy_components_approvaldialog.deployment_id_9a6c87dd')">
        <el-text>{{ deploymentData?.id }}</el-text>
      </el-form-item>

      <el-form-item :label="$t('deploy.pages_deploy_components_approvaldialog.deploy_name_2fbd3108')">
        <el-text>{{ deploymentData?.deploy_name || '-' }}</el-text>
      </el-form-item>

      <el-form-item :label="$t('deploy.pages_deploy_components_approvaldialog.description_55f8ebc8')">
        <el-text>{{ deploymentData?.description || '-' }}</el-text>
      </el-form-item>

      <el-form-item :label="$t('deploy.pages_deploy_components_approvaldialog.created_at_5db1542e')">
        <el-text>{{ formatTimeStr(deploymentData?.created_at) }}</el-text>
      </el-form-item>

      <el-form-item :label="$t('deploy.pages_deploy_components_approvaldialog.action_97c89a4d')" prop="action">
        <el-radio-group v-model="form.action">
          <el-radio value="approve">{{ $t('deploy.pages_deploy_components_approvaldialog.approve_7b2c7f14') }}</el-radio>
          <el-radio value="reject">{{ $t('deploy.pages_deploy_components_approvaldialog.reject_2b03b592') }}</el-radio>
        </el-radio-group>
      </el-form-item>

      <el-form-item v-if="form.action === 'reject'" :label="$t('deploy.pages_deploy_components_approvaldialog.reject_reason_e060f484')" prop="rejectReason">
        <el-input
          v-model="form.rejectReason"
          type="textarea"
          :rows="4"
          :placeholder="$t('deploy.pages_deploy_components_approvaldialog.please_provide_a_reason_for_rejection_8051b47b')"
        />
      </el-form-item>

      <el-alert
        v-if="form.action === 'approve'"
        type="warning"
        :closable="false"
        show-icon
        class="mb-4"
        :title="$t('deploy.pages_deploy_components_approvaldialog.warning_approving_will_trigger_the_deployment_process_automatica_0b068340')"
      />
    </el-form>

    <template #footer>
      <el-button @click="$emit('update:visible', false)">{{ $t('deploy.pages_deploy_components_approvaldialog.cancel_77dfd213') }}</el-button>
      <el-button
        :type="form.action === 'approve' ? 'primary' : 'danger'"
        @click="handleSubmit"
        :loading="loading"
      >
        {{ form.action === 'approve' ? $uiText("Approve") : $uiText("Reject") }}
      </el-button>
    </template>
  </el-dialog>
</template>

<script setup lang="ts">import { uiText as localizeUiText } from '@/i18n/locale'

import { ref, reactive, watch } from 'vue'
import { ElMessage, type FormInstance, type FormRules } from 'element-plus'
import { approveDeployment } from '@/services/deploy'
import { formatTimeStr } from '@/utils'
import type { DeploymentRequest } from '@/services/deploy/type'

interface Props {
  visible: boolean
  deploymentData: DeploymentRequest | null
}

const props = defineProps<Props>()
const emit = defineEmits(['update:visible', 'success'])

const formRef = ref<FormInstance>()
const loading = ref(false)

const form = reactive({
  action: 'approve' as 'approve' | 'reject',
  rejectReason: '',
})

const rules: FormRules = {
  action: [{ required: true, message: 'Please select an action', trigger: 'change' }],
  rejectReason: [
    {
      required: true,
      message: 'Please provide a reason for rejection',
      trigger: 'blur',
      validator: (rule, value, callback) => {
        if (form.action === 'reject' && !value) {
          callback(new Error('Please provide a reason for rejection'))
        } else {
          callback()
        }
      },
    },
  ],
}

const handleSubmit = async () => {
  if (!formRef.value) return

  try {
    await formRef.value.validate()
    loading.value = true

    const payload: {
      approved: boolean
      reason?: string
    } = {
      approved: form.action === 'approve',
    }

    if (form.action === 'reject' && form.rejectReason) {
      payload.reason = form.rejectReason
    }

    if (!props.deploymentData?.id) return

    await approveDeployment(props.deploymentData.id.toString(), payload)

    ElMessage.success(
      form.action === localizeUiText("approve")
        ? localizeUiText("Deployment approved successfully")
        : localizeUiText("Deployment rejected successfully"),
    )
    emit('update:visible', false)
    emit('success')
  } catch (error) {
    console.error('Failed to approve deployment:', error)
  } finally {
    loading.value = false
  }
}

watch(
  () => props.visible,
  (val) => {
    if (val) {
      form.action = 'approve'
      form.rejectReason = ''
      formRef.value?.clearValidate()
    }
  },
)
</script>
