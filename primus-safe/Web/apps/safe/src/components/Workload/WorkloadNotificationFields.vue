<template>
  <el-form-item :label="$t('native_zh.395fdaa687')" data-tour="training-field-notification">
    <div class="inline-setting">
      <el-switch
        :model-value="enabled"
        :disabled="!available"
        @update:model-value="emit('update:enabled', Boolean($event))"
      />
      <span class="inline-setting__help">
        {{ available ? $uiText('通过 Webhook 接收运行进度、故障、Checkpoint 和终态通知') : capabilityMessage }}
      </span>
    </div>
  </el-form-item>
  <template v-if="enabled">
    <el-form-item :label="$t('training.pages_training_components_adddialog.webhook_94398e9a')" prop="notificationWebhookUrl">
      <el-input
        :model-value="webhookUrl"
        placeholder="https://example.com/webhook"
        @update:model-value="emit('update:webhookUrl', $event)"
      >
        <template #append>
          <el-button :loading="testing" @click="emit('test')">{{ $t('native_zh.0b5d7ed54b') }}</el-button>
        </template>
      </el-input>
    </el-form-item>
    <el-form-item :label="$t('native_zh.8ba6d0b7e8')">
      <div class="inline-setting inline-setting--wrap">
        <el-input-number
          :model-value="intervalMinutes"
          :min="5"
          :max="1440"
          :step="5"
          @update:model-value="emit('update:intervalMinutes', $event ?? 20)"
        />
        <span class="inline-setting__help">{{ $t('training.pages_training_components_adddialog.checkpoint_2c37fd6f') }}</span>
      </div>
    </el-form-item>
  </template>
</template>

<script lang="ts" setup>
defineProps<{
  enabled: boolean
  webhookUrl: string
  intervalMinutes: number
  available: boolean
  capabilityMessage: string
  testing: boolean
}>()

const emit = defineEmits<{
  'update:enabled': [value: boolean]
  'update:webhookUrl': [value: string]
  'update:intervalMinutes': [value: number]
  test: []
}>()
</script>

<style scoped>
.inline-setting {
  display: flex;
  align-items: flex-start;
  gap: 10px;
  width: 100%;
  min-height: 32px;
}
.inline-setting--wrap {
  align-items: center;
  flex-wrap: wrap;
}
.inline-setting__help {
  flex: 1 1 260px;
  min-width: 0;
  color: var(--el-text-color-secondary);
  font-size: 12px;
  line-height: 1.55;
  white-space: normal;
  overflow-wrap: anywhere;
}
</style>
