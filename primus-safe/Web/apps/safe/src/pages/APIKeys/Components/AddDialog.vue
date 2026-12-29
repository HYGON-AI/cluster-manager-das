<template>
  <el-dialog
    :model-value="visible"
    :title="$t('apikeys.pages_apikeys_components_adddialog.create_api_key_b68d55de')"
    width="600"
    @close="emit('update:visible', false)"
    :close-on-click-modal="false"
    destroy-on-close
    @open="onOpen"
  >
    <el-form
      ref="ruleFormRef"
      :model="form"
      label-width="auto"
      style="max-width: 600px"
      class="p-5"
      :rules="rules"
    >
      <el-form-item :label="$t('apikeys.pages_apikeys_components_adddialog.name_709a2322')" prop="name">
        <el-input
          v-model="form.name"
          maxlength="100"
          show-word-limit
          :placeholder="$t('apikeys.pages_apikeys_components_adddialog.enter_api_key_name_ff630284')"
        />
      </el-form-item>

      <el-form-item :label="$t('apikeys.pages_apikeys_components_adddialog.ttl_days_0410ec56')" prop="ttlDays">
        <el-input-number
          v-model="form.ttlDays"
          :min="1"
          :max="366"
          controls-position="right"
          class="w-full"
        />
        <div class="text-gray-400 text-xs mt-1">{{ $t('apikeys.pages_apikeys_components_adddialog.valid_period_in_days_1_366_3ca1acbe') }}</div>
      </el-form-item>

      <el-form-item :label="$t('apikeys.pages_apikeys_components_adddialog.ip_whitelist_ed8207c6')" prop="whitelistText">
        <el-input
          v-model="whitelistText"
          type="textarea"
          :rows="6"
          :placeholder="$t('apikeys.pages_apikeys_components_adddialog.enter_ip_addresses_or_cidr_one_per_line_098bf78b')"
          class="w-full"
        />
        <div class="text-gray-400 text-xs mt-1"> {{ $t('apikeys.pages_apikeys_components_adddialog.optional_leave_empty_for_no_restriction_supports_ipv4_ff9e8173') }} </div>
      </el-form-item>
    </el-form>

    <template #footer>
      <div class="dialog-footer">
        <el-button @click="emit('update:visible', false)">{{ $t('apikeys.pages_apikeys_components_adddialog.cancel_77dfd213') }}</el-button>
        <el-button type="primary" :loading="submitting" @click="onSubmit(ruleFormRef)"> {{ $t('apikeys.pages_apikeys_components_adddialog.confirm_04a21221') }} </el-button>
      </div>
    </template>
  </el-dialog>

  <!-- Success Dialog with API Key Display -->
  <el-dialog
    v-model="successVisible"
    :title="$t('apikeys.pages_apikeys_components_adddialog.api_key_created_successfully_5a7817f8')"
    width="600"
    :close-on-click-modal="false"
  >
    <el-alert
      :title="$t('apikeys.pages_apikeys_components_adddialog.important_save_your_api_key_c0e6103b')"
      type="warning"
      :closable="false"
      show-icon
      class="mb-4"
    >
      <template #default>
        <div class="text-sm"> {{ $t('apikeys.pages_apikeys_components_adddialog.this_is_the_only_time_you_will_see_7f0fea22') }} </div>
      </template>
    </el-alert>

    <el-form label-width="auto" class="p-3">
      <el-form-item :label="$t('apikeys.pages_apikeys_components_adddialog.name_709a2322')">
        <el-text>{{ createdKey?.name }}</el-text>
      </el-form-item>

      <el-form-item :label="$t('apikeys.pages_apikeys_components_adddialog.api_key_47acd202')">
        <div class="flex items-center gap-2 w-full">
          <el-input :model-value="createdKey?.apiKey" readonly class="font-mono">
            <template #append>
              <el-button :icon="CopyDocument" @click="copyApiKey" />
            </template>
          </el-input>
        </div>
      </el-form-item>

      <el-form-item :label="$t('apikeys.pages_apikeys_components_adddialog.expiration_1c82119c')">
        <el-text>{{ formatTimeStr(createdKey?.expirationTime) }}</el-text>
      </el-form-item>

      <el-form-item
        :label="$t('apikeys.pages_apikeys_components_adddialog.whitelist_53c2ad30')"
        v-if="createdKey?.whitelist && createdKey.whitelist.length > 0"
      >
        <el-tag v-for="ip in createdKey.whitelist" :key="ip" effect="plain" class="mr-2">{{
          ip
        }}</el-tag>
      </el-form-item>
      <el-form-item :label="$t('apikeys.pages_apikeys_components_adddialog.whitelist_53c2ad30')" v-else>
        <el-text type="info">{{ $t('apikeys.pages_apikeys_components_adddialog.no_restriction_10cc9577') }}</el-text>
      </el-form-item>
    </el-form>

    <!-- <template #footer>
      <el-button type="primary" @click="closeSuccessDialog">Close</el-button>
    </template> -->
  </el-dialog>
</template>

<script lang="ts" setup>
import { defineProps, defineEmits, reactive, ref, computed, nextTick } from 'vue'
import { createAPIKey } from '@/services/apikeys'
import type { CreateAPIKeyResponse } from '@/services/apikeys/type'
import { type FormInstance, type FormRules, ElMessage } from 'element-plus'
import { CopyDocument } from '@element-plus/icons-vue'
import { copyText, formatTimeStr } from '@/utils/index'

defineProps<{
  visible: boolean
}>()
const emit = defineEmits(['update:visible', 'success'])

const initialForm = () => ({
  name: '',
  ttlDays: 90,
})
const form = reactive({ ...initialForm() })
const whitelistText = ref('')
const submitting = ref(false)
const successVisible = ref(false)
const createdKey = ref<CreateAPIKeyResponse | null>(null)

const ruleFormRef = ref<FormInstance>()
const rules = computed<FormRules>(() => ({
  name: [{ required: true, message: 'Please input API Key name', trigger: 'change' }],
  ttlDays: [
    { required: true, message: 'Please input TTL days', trigger: 'change' },
    {
      type: 'number',
      min: 1,
      max: 366,
      message: 'TTL must be between 1 and 366 days',
      trigger: 'change',
    },
  ],
}))

const onSubmit = async (formEl: FormInstance | undefined) => {
  if (!formEl) return
  try {
    await formEl.validate()
    submitting.value = true

    // Parse whitelist from textarea (one IP per line)
    const whitelist = whitelistText.value
      .split('\n')
      .map((line) => line.trim())
      .filter((line) => line.length > 0)

    const response = await createAPIKey({
      name: form.name,
      ttlDays: form.ttlDays,
      whitelist: whitelist.length > 0 ? whitelist : undefined,
    })

    createdKey.value = response
    emit('update:visible', false)
    successVisible.value = true
    emit('success')
  } catch (err) {
    if (err && typeof err === 'object' && !(err instanceof Error)) {
      const fields = err as Record<string, Array<{ message?: string }>>
      const firstKey = Object.keys(fields)[0]
      const firstMsg = fields[firstKey]?.[0]?.message || 'Invalid form'
      formEl.scrollToField?.(firstKey as any)
      ElMessage.error(firstMsg)
    }
  } finally {
    submitting.value = false
  }
}

const copyApiKey = () => {
  if (createdKey.value?.apiKey) {
    copyText(createdKey.value.apiKey)
  }
}

const closeSuccessDialog = () => {
  successVisible.value = false
  createdKey.value = null
}

const onOpen = async () => {
  ruleFormRef.value?.resetFields()
  Object.assign(form, initialForm())
  whitelistText.value = ''
  await nextTick()
}
</script>
