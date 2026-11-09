<template>
  <div class="sso-error-container">
    <div class="error-card">
      <!-- ========== Join successful: waiting for sync page ========== -->
      <template v-if="isJoined">
        <div class="error-icon">
          <el-icon :size="80" color="#67C23A">
            <SuccessFilled />
          </el-icon>
        </div>

        <h1 class="error-title">{{ $t('login.pages_login_ssoerror.you_ve_been_added_3dac09cd') }}</h1>

        <div class="error-message">
          <p class="error-detail">
            <strong>{{ joinedUser }}</strong> {{ $t('login.pages_login_ssoerror.has_been_added_to_the_primus_user_group_018e4016') }} </p>
        </div>

        <div class="error-reasons">
          <h3>{{ $t('login.pages_login_ssoerror.what_happens_next_4ef9217b') }}</h3>
          <ul>
            <li>{{ $t('login.sso.group_sync_duration', { duration: $t('login.pages_login_ssoerror.2_hours_2046e49e') }) }}</li>
            <li>{{ $t('login.pages_login_ssoerror.after_the_sync_completes_you_will_be_able_e37a7cac') }}</li>
            <li>{{ $t('login.pages_login_ssoerror.you_can_try_logging_in_again_after_some_3903f327') }}</li>
          </ul>
        </div>

        <div class="action-buttons">
          <el-button type="primary" size="large" @click="retrySSO" :loading="retrying">
            <el-icon class="mr-2"><RefreshRight /></el-icon> {{ $t('login.pages_login_ssoerror.try_sso_login_f325ed77') }} </el-button>
        </div>

        <div class="help-info">
          <p>{{ $t('login.pages_login_ssoerror.if_you_still_can_t_log_in_after_359934ab') }}</p>
        </div>
      </template>

      <!-- ========== Original error page ========== -->
      <template v-else>
        <div class="error-icon">
          <el-icon :size="80" color="#F56C6C">
            <CircleCloseFilled />
          </el-icon>
        </div>

        <h1 class="error-title">{{ $t('login.pages_login_ssoerror.sso_authentication_failed_1fc6ee03') }}</h1>

        <div class="error-message">
          <p v-if="errorMessage" class="error-detail">
            {{ errorMessage }}
          </p>
          <p v-else class="error-detail"> {{ $t('login.pages_login_ssoerror.we_were_unable_to_authenticate_you_through_single_cbfc46f3') }} </p>
        </div>

        <div class="error-reasons" v-if="!isUserNotRegistered">
          <h3>{{ $t('login.pages_login_ssoerror.possible_reasons_2b37ae13') }}</h3>
          <ul>
            <li>{{ $t('login.pages_login_ssoerror.your_sso_session_has_expired_cdce6021') }}</li>
            <li>{{ $t('login.pages_login_ssoerror.invalid_or_missing_authentication_token_2cc32589') }}</li>
            <li>{{ $t('login.pages_login_ssoerror.network_connectivity_issues_ec9a7240') }}</li>
            <li>{{ $t('login.pages_login_ssoerror.sso_service_temporarily_unavailable_dd8eab42') }}</li>
          </ul>
        </div>

        <div class="error-reasons" v-else>
          <h3>{{ $t('login.pages_login_ssoerror.what_should_i_do_39c9703d') }}</h3>
          <ul>
            <li>{{ $t('login.pages_login_ssoerror.contact_your_system_administrator_to_verify_your_account_cb69754a') }}</li>
            <li>{{ $t('login.pages_login_ssoerror.ensure_your_account_has_been_registered_and_granted_94f99dfd') }}</li>
            <li>{{ $t('login.pages_login_ssoerror.verify_that_your_sso_account_is_properly_linked_70e15cda') }}</li>
            <li v-if="errorCode === 'sso_repeated_failure'"> {{ $t('login.pages_login_ssoerror.if_you_continue_experiencing_issues_please_provide_this_7d209523') }} </li>
          </ul>
        </div>

        <div class="action-buttons">
          <el-button
            v-if="!isUserNotRegistered"
            type="primary"
            size="large"
            @click="retrySSO"
            :loading="retrying"
          >
            <el-icon class="mr-2"><RefreshRight /></el-icon> {{ $t('login.pages_login_ssoerror.retry_sso_login_08b5f178') }} </el-button>
        </div>

        <div class="help-info">
          <p>{{ $t('login.pages_login_ssoerror.if_the_problem_persists_please_contact_your_system_aafc8155') }}</p>
          <div class="error-code" v-if="errorCode"> {{ $t('login.pages_login_ssoerror.error_code_5048e328') }} <code>{{ errorCode }}</code>
          </div>
        </div>
      </template>
    </div>
  </div>
</template>

<script setup lang="ts">import { uiText as localizeUiText } from '@/i18n/locale'

import { ref, onMounted } from 'vue'
import { useRoute } from 'vue-router'
import { CircleCloseFilled, SuccessFilled, RefreshRight } from '@element-plus/icons-vue'
import { ElMessage } from 'element-plus'
import { useUserStore } from '@/stores/user'

const route = useRoute()
const userStore = useUserStore()

const retrying = ref(false)
const errorMessage = ref('')
const errorCode = ref('')
const isUserNotRegistered = ref(false)
const isJoined = ref(false)
const joinedUser = ref('')

onMounted(() => {
  // Get error info from route parameters
  if (route.query.error) {
    errorCode.value = route.query.error as string

    // Just joined user group — show friendly waiting page
    if (errorCode.value === 'joined') {
      isJoined.value = true
      joinedUser.value = decodeURIComponent((route.query.error_description as string) || '')
    }

    // Check if user is not registered or permission error (hide retry button)
    isUserNotRegistered.value =
      errorCode.value === 'user_not_registered' || errorCode.value === 'sso_repeated_failure'
  }
  if (!isJoined.value && route.query.error_description) {
    errorMessage.value = decodeURIComponent(route.query.error_description as string)
  } else if (route.query.message) {
    errorMessage.value = decodeURIComponent(route.query.message as string)
  }

  // Clean error params from URL
  const cleanUrl = window.location.pathname
  window.history.replaceState({}, document.title, cleanUrl)
})

// Retry SSO Login
const retrySSO = async () => {
  retrying.value = true

  try {
    // Get original redirect target
    const redirect = sessionStorage.getItem('sso.redirect') || '/'

    // Clear old session, attempt counter and block flag (allow SSO retry)
    sessionStorage.removeItem('oauth_state')
    sessionStorage.removeItem('sso.redirect')
    sessionStorage.removeItem('sso.blocked')
    localStorage.removeItem('sso.attempts')

    // Get SSO URL and redirect
    await userStore.fetchEnvs()
    const envs = userStore.envs
    if (envs?.ssoAuthUrl) {
      // Generate new state
      const state = Math.random().toString(36).substring(2, 15)
      sessionStorage.setItem('oauth_state', state)
      sessionStorage.setItem('sso.redirect', redirect)

      // Use configured SSO URL
      const u = new URL(envs.ssoAuthUrl)
      u.searchParams.set('state', state)
      if (!u.searchParams.has('response_mode')) {
        u.searchParams.set('response_mode', 'query')
      }

      // Redirect to SSO
      window.location.assign(u.toString())
    } else {
      throw new Error('SSO configuration not found')
    }
  } catch (_error) {
    ElMessage.error(localizeUiText("Failed to initiate SSO login. Please try again later."))
    retrying.value = false
  }
}
</script>

<style scoped lang="scss">
.sso-error-container {
  min-height: 100vh;
  display: flex;
  align-items: center;
  justify-content: center;
  background: linear-gradient(135deg, #667eea 0%, #764ba2 100%);
  padding: 20px;
}

.error-card {
  background: white;
  border-radius: 16px;
  padding: 48px;
  max-width: 600px;
  width: 100%;
  box-shadow: 0 20px 60px rgba(0, 0, 0, 0.15);
  text-align: center;
}

.error-icon {
  margin-bottom: 24px;
  animation: shake 0.5s ease-in-out;
}

.error-title {
  font-size: 28px;
  font-weight: 600;
  color: #303133;
  margin: 0 0 24px 0;
}

.error-message {
  margin-bottom: 32px;

  .error-detail {
    font-size: 16px;
    color: #606266;
    line-height: 1.6;
    margin: 0;
  }
}

.error-reasons {
  background: #f5f7fa;
  border-radius: 8px;
  padding: 20px;
  margin-bottom: 32px;
  text-align: left;

  h3 {
    font-size: 14px;
    font-weight: 600;
    color: #606266;
    margin: 0 0 12px 0;
  }

  ul {
    margin: 0;
    padding-left: 20px;

    li {
      font-size: 14px;
      color: #909399;
      line-height: 1.8;
    }
  }
}

.action-buttons {
  display: flex;
  justify-content: center;
  margin-bottom: 32px;

  .el-button {
    min-width: 200px;
  }
}

.help-info {
  font-size: 14px;
  color: #909399;

  p {
    margin: 0 0 8px 0;
  }

  .error-code {
    margin-top: 12px;

    code {
      background: #f5f7fa;
      padding: 4px 8px;
      border-radius: 4px;
      font-family: 'Monaco', 'Courier New', monospace;
      font-size: 13px;
      color: #f56c6c;
    }
  }
}

@keyframes shake {
  0%,
  100% {
    transform: translateX(0);
  }
  10%,
  30%,
  50%,
  70%,
  90% {
    transform: translateX(-5px);
  }
  20%,
  40%,
  60%,
  80% {
    transform: translateX(5px);
  }
}

// Responsive design
@media (max-width: 640px) {
  .error-card {
    padding: 32px 24px;
  }

  .error-title {
    font-size: 24px;
  }

  .action-buttons {
    .el-button {
      width: 100%;
      max-width: 280px;
    }
  }
}
</style>
