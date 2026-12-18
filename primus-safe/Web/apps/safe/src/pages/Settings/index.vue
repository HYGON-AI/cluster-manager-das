<template>
  <div class="settings-wrapper">
    <div class="settings-content">
      <!-- Profile -->
      <el-card class="safe-card" shadow="never">
        <template #header>
          <span class="card-title">{{ $t('settings.pages_settings_index.profile_ff4fc027') }}</span>
        </template>

        <div class="flex items-start gap-5">
          <div class="avatar-circle">
            <span>{{ initial }}</span>
          </div>

          <div class="profile-grid flex-1 min-w-0">
            <span class="label">{{ $t('settings.pages_settings_index.name_709a2322') }}</span>
            <span class="value">{{ displayName }}</span>

            <span class="label">{{ $t('settings.pages_settings_index.user_id_23bf49da') }}</span>
            <span class="value uid">{{ userStore.userId || '—' }}</span>

            <span class="label">{{ $t('settings.pages_settings_index.role_c3f104d1') }}</span>
            <div><el-tag size="small" type="info" effect="plain">{{ userStore.displayRole }}</el-tag></div>

            <span class="label">{{ $t('settings.pages_settings_index.created_accf40c8') }}</span>
            <span class="value">{{ formatTimeStr(userStore.profile?.creationTime) }}</span>

            <span class="label">{{ $t('settings.pages_settings_index.email_84add5b2') }}</span>
            <div class="value flex items-center gap-2 min-w-0">
              <template v-if="!emailEditing">
                <span class="truncate">{{ emailText || '—' }}</span>
                <el-link :icon="Edit" @click="startEditEmail" />
              </template>
              <template v-else>
                <el-input v-model="emailDraft" size="small" style="width: 240px" />
                <el-link :icon="Check" @click="submitEmail" />
                <el-link :icon="Close" @click="emailEditing = false" />
              </template>
            </div>
          </div>
        </div>
      </el-card>

      <!-- Notifications -->
      <el-card class="safe-card" shadow="never">
        <template #header>
          <span class="card-title">{{ $t('settings.pages_settings_index.notifications_753a22b2') }}</span>
        </template>

        <div class="setting-row">
          <div>
            <div class="setting-label">{{ $t('settings.pages_settings_index.email_notifications_12811307') }}</div>
            <div class="setting-desc"> {{ $t('settings.pages_settings_index.receive_email_alerts_when_your_workloads_change_status_787a4c1e') }} </div>
          </div>
          <el-switch
            v-model="enableNotification"
            :loading="notifLoading"
            @change="onNotifChange"
          />
        </div>
      </el-card>

      <!-- Security -->
      <el-card class="safe-card" shadow="never">
        <template #header>
          <span class="card-title">{{ $t('settings.pages_settings_index.security_f25ce1b8') }}</span>
        </template>

        <div class="setting-row">
          <div>
            <div class="setting-label">{{ $t('settings.pages_settings_index.password_8be3c943') }}</div>
            <div class="setting-desc">{{ $t('settings.pages_settings_index.update_your_account_password_d8741421') }}</div>
          </div>
          <el-button size="small" plain @click="pwdVisible = true">{{ $t('settings.pages_settings_index.change_password_49289db4') }}</el-button>
        </div>

        <el-divider style="margin: 14px 0" />

        <div class="setting-row">
          <div>
            <div class="setting-label">{{ $t('settings.pages_settings_index.ssh_public_keys_e90e6614') }}</div>
            <div class="setting-desc">{{ $t('settings.pages_settings_index.manage_ssh_keys_for_secure_access_0edf6bca') }}</div>
          </div>
          <el-button size="small" plain @click="router.push('/publickeys')">{{ $t('settings.pages_settings_index.manage_bf58d17e') }}</el-button>
        </div>

        <el-divider style="margin: 14px 0" />

        <div class="setting-row">
          <div>
            <div class="setting-label">{{ $t('settings.pages_settings_index.api_keys_e18ffc8d') }}</div>
            <div class="setting-desc">{{ $t('settings.pages_settings_index.manage_api_keys_for_programmatic_access_c60f244e') }}</div>
          </div>
          <el-button size="small" plain @click="router.push('/manageapikeys')">{{ $t('settings.pages_settings_index.manage_bf58d17e') }}</el-button>
        </div>
      </el-card>

      <!-- Environment (admin only) -->
      <el-card v-if="userStore.hasManagerAccess" class="safe-card" shadow="never">
        <template #header>
          <div class="flex items-center justify-between">
            <span class="card-title">{{ $t('settings.pages_settings_index.environment_d443a118') }}</span>
            <el-button size="small" text :icon="Refresh" :loading="envLoading" @click="refreshEnvs"> {{ $t('settings.pages_settings_index.refresh_56e3badc') }} </el-button>
          </div>
        </template>

        <div v-if="userStore.envs" class="env-grid">
          <span class="label">{{ $t('settings.pages_settings_index.log_8bf95ea3') }}</span>
          <el-tag :type="userStore.envs.enableLog ? 'success' : 'info'" size="small" effect="plain">
            {{ userStore.envs.enableLog ? $uiText("Enabled") : $uiText("Disabled") }}
          </el-tag>

          <span class="label">{{ $t('settings.pages_settings_index.log_download_8c3014b8') }}</span>
          <el-tag :type="userStore.envs.enableLogDownload ? 'success' : 'info'" size="small" effect="plain">
            {{ userStore.envs.enableLogDownload ? $uiText("Enabled") : $uiText("Disabled") }}
          </el-tag>

          <span class="label">SSH</span>
          <div class="flex items-center gap-2">
            <el-tag :type="userStore.envs.enableSsh ? 'success' : 'info'" size="small" effect="plain">
              {{ userStore.envs.enableSsh ? $uiText("Enabled") : $uiText("Disabled") }}
            </el-tag>
            <span v-if="userStore.envs.enableSsh && userStore.envs.sshIP" class="value mono">
              {{ userStore.envs.sshIP }}{{ userStore.envs.sshPort ? `:${userStore.envs.sshPort}` : '' }}
            </span>
          </div>

          <span class="label">SSO</span>
          <el-tag :type="userStore.envs.ssoEnable ? 'success' : 'info'" size="small" effect="plain">
            {{ userStore.envs.ssoEnable ? $uiText("Enabled") : $uiText("Disabled") }}
          </el-tag>

          <span class="label">{{ $t('settings.pages_settings_index.cd_approval_444948f7') }}</span>
          <el-tag :type="userStore.envs.cdRequireApproval ? 'warning' : 'info'" size="small" effect="plain">
            {{ userStore.envs.cdRequireApproval ? $uiText("Required") : $uiText("Not Required") }}
          </el-tag>

          <template v-if="userStore.envs.authoringImage">
            <span class="label">{{ $t('settings.pages_settings_index.authoring_image_d872f5e7') }}</span>
            <span class="value mono truncate">{{ userStore.envs.authoringImage }}</span>
          </template>
        </div>
        <el-empty v-else :description="$t('settings.pages_settings_index.environment_data_not_available_10a6d983')" :image-size="48" />
      </el-card>

      <!-- Danger zone -->
      <el-card class="safe-card" shadow="never">
        <template #header>
          <span class="card-title">{{ $t('settings.pages_settings_index.account_85dfa32c') }}</span>
        </template>
        <div class="setting-row">
          <div>
            <div class="setting-label">{{ $t('settings.pages_settings_index.sign_out_61fd08ff') }}</div>
            <div class="setting-desc">{{ $t('settings.pages_settings_index.sign_out_of_your_current_session_79c84248') }}</div>
          </div>
          <el-button size="small" type="danger" plain @click="onLogout">{{ $t('settings.pages_settings_index.logout_e43d612e') }}</el-button>
        </div>
      </el-card>
    </div>

    <!-- Change Password Dialog -->
    <el-dialog
      v-model="pwdVisible"
      :title="$t('settings.pages_settings_index.change_password_49289db4')"
      width="480px"
      :close-on-click-modal="false"
      destroy-on-close
    >
      <el-form label-width="auto" class="p-4">
        <el-form-item :label="$t('settings.pages_settings_index.new_password_4894cb39')">
          <el-input v-model="newPassword" type="password" show-password />
        </el-form-item>
      </el-form>
      <template #footer>
        <el-button @click="pwdVisible = false">{{ $t('settings.pages_settings_index.cancel_77dfd213') }}</el-button>
        <el-button type="primary" :loading="pwdLoading" @click="handleChangePwd"> {{ $t('settings.pages_settings_index.confirm_04a21221') }} </el-button>
      </template>
    </el-dialog>
  </div>
</template>

<script setup lang="ts">import { uiText as localizeUiText } from '@/i18n/locale'

import { computed, ref, onMounted, nextTick } from 'vue'
import { useRouter } from 'vue-router'
import { useUserStore } from '@/stores/user'
import { editUser, getUserSettings, updateUserSettings } from '@/services'
import { ElMessage, ElMessageBox } from 'element-plus'
import { Edit, Check, Close, Refresh } from '@element-plus/icons-vue'
import { formatTimeStr } from '@/utils'

defineOptions({ name: 'UserSettings' })

const router = useRouter()
const userStore = useUserStore()

const displayName = computed(
  () =>
    (userStore.profile as any)?.name ||
    (userStore.profile as any)?.username ||
    userStore.userId ||
    'Guest',
)
const emailText = computed(() => (userStore.profile as any)?.email || '')
const initial = computed(() => displayName.value?.charAt(0)?.toUpperCase() || 'U')

// ── Email editing ──
const emailEditing = ref(false)
const emailDraft = ref('')

function startEditEmail() {
  emailDraft.value = emailText.value
  emailEditing.value = true
}

async function submitEmail() {
  await editUser(userStore.userId, { email: emailDraft.value })
  ElMessage.success(localizeUiText("Email updated"))
  emailEditing.value = false
  await userStore.fetchUser(true)
}

// ── Notification settings ──
const enableNotification = ref(false)
const notifLoading = ref(false)

async function fetchSettings() {
  try {
    const res = await getUserSettings()
    enableNotification.value = res.enableNotification ?? false
  } catch {
    // API may not be deployed yet; silently default to off
  }
}

async function onNotifChange(val: boolean | string | number) {
  notifLoading.value = true
  try {
    await updateUserSettings({ enableNotification: !!val })
    ElMessage.success(val ? localizeUiText("Notifications enabled") : localizeUiText("Notifications disabled"))
  } catch {
    enableNotification.value = !val
  } finally {
    notifLoading.value = false
  }
}

// ── Password ──
const pwdVisible = ref(false)
const pwdLoading = ref(false)
const newPassword = ref('')

async function handleChangePwd() {
  try {
    pwdLoading.value = true
    const name = (userStore.profile as any)?.name ?? ''
    await editUser(userStore.userId, { password: newPassword.value })
    ElMessage.success(localizeUiText("Password updated. Please sign in again."))
    await userStore.logout()
    await nextTick()
    router.push({ path: '/login', query: { name } })
  } finally {
    pwdVisible.value = false
    pwdLoading.value = false
    newPassword.value = ''
  }
}

// ── Logout ──
async function onLogout() {
  ElMessageBox.confirm(localizeUiText("Confirm sign out? You will be redirected to the sign-in page."), localizeUiText("Warning"), {
    confirmButtonText: localizeUiText("OK"),
    cancelButtonText: localizeUiText("Cancel"),
    type: 'warning',
  }).then(async () => {
    await userStore.logout()
    router.replace('/login')
    ElMessage({ type: 'success', message: localizeUiText("Logout completed") })
  })
}

// ── Environment ──
const envLoading = ref(false)
async function refreshEnvs() {
  envLoading.value = true
  try {
    await userStore.fetchEnvs()
    ElMessage.success(localizeUiText("Environment refreshed"))
  } catch {
    ElMessage.error(localizeUiText("Failed to fetch environment"))
  } finally {
    envLoading.value = false
  }
}

onMounted(() => {
  fetchSettings()
  if (!userStore.envs) userStore.fetchEnvs().catch(() => {})
})
</script>

<style scoped>
.settings-wrapper {
  display: flex;
  justify-content: center;
  padding: 16px 24px;
}

.settings-content {
  width: 100%;
  max-width: 780px;
  display: flex;
  flex-direction: column;
  gap: 18px;
}

.card-title {
  font-weight: 600;
  font-size: var(--fs-subtitle);
}

/* Avatar */
.avatar-circle {
  flex: 0 0 auto;
  width: 56px;
  height: 56px;
  border-radius: 999px;
  display: grid;
  place-items: center;
  background: var(--el-fill-color-dark);
  color: var(--el-text-color-primary);
  font-weight: 700;
  font-size: 20px;
}

/* Profile grid */
.profile-grid {
  display: grid;
  grid-template-columns: 80px 1fr;
  gap: 12px 18px;
  font-size: 14px;
  align-items: center;
}
.profile-grid .label {
  color: var(--el-text-color-secondary);
  white-space: nowrap;
}
.profile-grid .value {
  color: var(--el-text-color-primary);
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.profile-grid .value.uid {
  font-family: ui-monospace, SFMono-Regular, Menlo, monospace;
  font-size: 13px;
}

/* Setting row */
.setting-row {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 24px;
}
.setting-label {
  font-size: 14px;
  font-weight: 500;
  color: var(--el-text-color-primary);
}
.setting-desc {
  font-size: 13px;
  color: var(--el-text-color-secondary);
  margin-top: 3px;
}

/* Environment grid */
.env-grid {
  display: grid;
  grid-template-columns: 120px 1fr;
  gap: 12px 18px;
  font-size: 14px;
  align-items: center;
}
.env-grid .label {
  color: var(--el-text-color-secondary);
  white-space: nowrap;
}
.env-grid > :deep(.el-tag) {
  justify-self: start;
}
.env-grid .value {
  color: var(--el-text-color-primary);
}
.env-grid .mono {
  font-family: ui-monospace, SFMono-Regular, Menlo, monospace;
  font-size: 13px;
}
</style>
