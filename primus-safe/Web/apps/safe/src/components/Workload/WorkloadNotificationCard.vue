<template>
  <el-card v-if="notificationStatus?.available || notificationStatus?.enabled" class="mt-6 safe-card" shadow="never">
    <div class="flex items-center justify-between">
      <div class="flex items-center">
        <div class="w-1 hx-16 bg-[var(--safe-primary)] mr-2 rounded-sm"></div>
        <span class="fs-subtitle font-medium">{{ $t('training.pages_training_trainingdetail.webhook_01125c4f') }}</span>
        <el-tag class="ml-2" :type="notificationTagType">{{ notificationStatus?.phase || (notificationStatus?.enabled ? 'Pending' : 'Disabled') }}</el-tag>
      </div>
      <el-switch
        v-model="notificationEnabled"
        :disabled="!notificationStatus?.editable || notificationSaving"
      />
    </div>
    <el-alert
      v-if="notificationStatus?.message"
      class="mt-3"
      :title="notificationStatus.message"
      :type="notificationStatus.phase === 'Failed' ? 'error' : 'info'"
      :closable="false"
    />
    <el-form v-if="notificationEnabled" class="mt-4" label-width="120px">
      <el-form-item :label="$t('training.pages_training_trainingdetail.webhook_94398e9a')">
        <el-input
          v-model="notificationWebhookUrl"
          placeholder="https://example.com/webhook"
          :disabled="!notificationStatus?.editable"
        />
      </el-form-item>
      <el-form-item :label="$t('native_zh.8ba6d0b7e8')">
        <el-input-number
          v-model="notificationIntervalMinutes"
          :min="5"
          :max="1440"
          :step="5"
          :disabled="!notificationStatus?.editable"
        />
        <span class="ml-2 text-sm text-gray-500">{{ $t('native_zh.28bf227b9b') }}</span>
      </el-form-item>
      <el-form-item v-if="notificationStatus?.lastDeliveryAt" :label="$t('native_zh.2187d92802')">
        {{ notificationStatus.lastDelivery || '-' }} · {{ formatDisplayTime(notificationStatus.lastDeliveryAt) }}（UTC+8）
      </el-form-item>
      <el-form-item v-if="notificationStatus?.editable">
        <el-button type="primary" :loading="notificationSaving" @click="saveNotification">{{ $t('native_zh.fadf24dbc5') }}</el-button>
        <el-button :loading="notificationTesting" @click="testDetailNotification">{{ $t('native_zh.0b5d7ed54b') }}</el-button>
      </el-form-item>
    </el-form>
    <el-empty v-else :description="$t('training.pages_training_trainingdetail.webhook_d3479773')" :image-size="60" />
    <div v-if="!notificationEnabled && notificationStatus?.editable" class="mt-3 text-right">
      <el-button type="primary" :loading="notificationSaving" @click="saveNotification">{{ $t('native_zh.fadf24dbc5') }}</el-button>
    </div>
  </el-card>
</template>

<script lang="ts" setup>
import { computed, onBeforeUnmount, ref, watch } from 'vue'
import { ElMessage } from 'element-plus'
import { uiText as localizeUiText } from '@/i18n/locale'
import { formatDisplayTime } from '@/utils/displayTime'
import {
  createTrainingNotificationTest,
  disableTrainingNotification,
  getTrainingNotification,
  getTrainingNotificationTest,
  updateTrainingNotification,
} from '@/services/workload'
import type { TrainingNotificationStatus } from '@/services/workload/type'

const props = defineProps<{ workloadId: string; phase?: string }>()

const notificationStatus = ref<TrainingNotificationStatus>()
const notificationEnabled = ref(false)
const notificationWebhookUrl = ref('')
const notificationIntervalMinutes = ref(20)
const notificationSaving = ref(false)
const notificationTesting = ref(false)
let requestGeneration = 0

const notificationTagType = computed(() => {
  if (notificationStatus.value?.phase === 'Failed') return 'danger'
  if (notificationStatus.value?.phase === 'Active') return 'success'
  if (notificationStatus.value?.phase === 'Completed') return 'info'
  return 'warning'
})

const loadNotificationStatus = async () => {
  const generation = ++requestGeneration
  const workloadId = props.workloadId
  if (!workloadId) {
    notificationStatus.value = undefined
    return
  }
  try {
    const status = await getTrainingNotification(workloadId)
    if (generation !== requestGeneration) return
    notificationStatus.value = status
    notificationEnabled.value = status.enabled
    notificationWebhookUrl.value = status.webhookUrl || ''
    notificationIntervalMinutes.value = status.intervalMinutes || 20
  } catch {
    if (generation === requestGeneration) notificationStatus.value = undefined
  }
}

const saveNotification = async () => {
  if (!notificationStatus.value?.editable || notificationSaving.value) return
  notificationSaving.value = true
  try {
    notificationStatus.value = notificationEnabled.value
      ? await updateTrainingNotification(props.workloadId, {
          enabled: true,
          type: 'webhook',
          webhookUrl: notificationWebhookUrl.value.trim(),
          intervalMinutes: notificationIntervalMinutes.value,
        })
      : await disableTrainingNotification(props.workloadId)
    ElMessage.success(localizeUiText('通知设置已保存'))
  } catch (error: any) {
    ElMessage.error(error?.message || localizeUiText('保存通知设置失败'))
  } finally {
    notificationSaving.value = false
  }
}

const testDetailNotification = async () => {
  if (!notificationWebhookUrl.value.trim() || notificationTesting.value) return
  notificationTesting.value = true
  try {
    const started = await createTrainingNotificationTest({
      enabled: true,
      type: 'webhook',
      webhookUrl: notificationWebhookUrl.value.trim(),
      intervalMinutes: notificationIntervalMinutes.value,
    })
    for (let index = 0; index < 8; index++) {
      await new Promise((resolve) => setTimeout(resolve, 1000))
      const result = await getTrainingNotificationTest(started.testId)
      if (result.phase === 'Succeeded') {
        ElMessage.success(localizeUiText('测试成功'))
        return
      }
      if (result.phase === 'Failed') throw new Error(result.message || '测试发送失败')
    }
    ElMessage.info(localizeUiText('测试请求已提交'))
  } catch (error: any) {
    ElMessage.error(error?.message || localizeUiText('测试发送失败'))
  } finally {
    notificationTesting.value = false
  }
}

watch(
  () => [props.workloadId, props.phase] as const,
  () => {
    notificationStatus.value = undefined
    void loadNotificationStatus()
  },
  { immediate: true },
)

onBeforeUnmount(() => {
  requestGeneration++
})
</script>
