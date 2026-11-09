<template>
  <div class="min-h-full flex items-center justify-center p-6">
    <!-- Background -->
    <div class="fixed inset-0 -z-1 pointer-events-none">
      <div
        class="absolute inset-0 opacity-60"
        style="
          background:
            radial-gradient(1200px 600px at 60% -10%, rgba(99, 102, 241, 0.1), transparent 70%),
            radial-gradient(800px 400px at 20% 110%, rgba(34, 197, 94, 0.08), transparent 70%);
        "
      ></div>
      <svg class="absolute inset-0 w-full h-full opacity-30" xmlns="http://www.w3.org/2000/svg">
        <defs>
          <pattern id="grid" width="40" height="40" patternUnits="userSpaceOnUse">
            <path d="M 40 0 L 0 0 0 40" fill="none" stroke="currentColor" stroke-width="0.6" />
          </pattern>
        </defs>
        <rect width="100%" height="100%" fill="url(#grid)" />
      </svg>
    </div>

    <!-- Login card -->
    <div class="login-card w-full max-w-[480px] @1440:max-w-[520px]">
      <!-- Header -->
      <div class="px-6 py-5 header-row">
        <div class="flex items-center justify-between gapx-8">
          <div>
            <div class="textx-18 font-600 leading-tight">
              {{ autoSSO ? $uiText("Redirecting...") : $uiText("Sign in") }}
            </div>
            <div class="text-[13px] opacity-80 mt-1">
              <span v-if="autoSSO"> {{ $t('login.pages_login_login.redirecting_to_single_sign_on_please_wait_96a727f6') }} </span>
              <span v-else> {{ $t('login.pages_login_login.access_your_account_to_continue_27dd8f74') }} </span>
            </div>
          </div>
          <div class="login-brand" :aria-label="$t('login.pages_login_login.hygon_ai_das_primus_safe_c0b261d0')" data-no-translate>
            <span class="login-brand__vendor">HYGON</span>
            <span class="login-brand__product">{{ $t('login.pages_login_login.primus_safe_2e1ec4bc') }}</span>
          </div>
        </div>
      </div>

      <!-- Body -->
      <div class="px-6 pt-4 pb-2">
        <!-- /login And ssoEnable=true: automatic SSO mode -->
        <template v-if="autoSSO">
          <div class="py-12 text-center text-[13px] opacity-80">
            <el-icon class="mb-3">
              <Loading />
            </el-icon>
            <div class="mb-1">{{ $t('login.pages_login_login.redirecting_to_sso_5bf0c772') }}</div>
            <div class="mb-4">{{ $t('login.pages_login_login.you_will_be_redirected_to_your_organization_s_485a184e') }}</div>
            <div> {{ $t('login.pages_login_login.having_trouble_3dea5bde') }} <RouterLink to="/login-admin" class="text-primary"> {{ $t('login.pages_login_login.use_admin_login_6ec4caaa') }} </RouterLink>
            </div>
          </div>
        </template>

        <!-- /login-admin or SSO not enabled: show original form -->
        <template v-else>
          <el-form
            ref="formRef"
            :model="form"
            :rules="rules"
            label-position="left"
            label-width="auto"
            size="large"
            class="login-form"
          >
            <el-form-item prop="name" :label="$t('login.pages_login_login.name_709a2322')">
              <el-input v-model="form.name" :placeholder="$t('login.pages_login_login.name_709a2322')" autocomplete="username" clearable />
            </el-form-item>

            <el-form-item prop="password" :label="$t('login.pages_login_login.password_8be3c943')">
              <el-input
                ref="pwdInputRef"
                v-model="form.password"
                type="password"
                :placeholder="$t('login.pages_login_login.your_password_26d745d4')"
                :prefix-icon="Lock"
                show-password
              />
            </el-form-item>

            <el-button
              class="w-full"
              type="primary"
              size="large"
              :loading="loading"
              @click="onSubmit"
            > {{ $t('login.pages_login_login.sign_in_f8492cc1') }} </el-button>

            <div class="flex items-center justify-between mb-2">
              <el-checkbox v-model="form.remember">{{ $t('login.pages_login_login.remember_me_ced7b308') }}</el-checkbox>
            </div>

            <!-- /login-admin: keep more login options section below -->
            <div v-if="userStore.envs?.ssoEnable" class="mt-16 text-center">
              <el-divider>{{ $t('login.pages_login_login.more_login_options_f0fdcd4e') }}</el-divider>
              <el-button type="primary" class="w-full mb-2" plain @click="startSSO">
                <span class="sso-mark" aria-hidden="true" data-no-translate>H</span> {{ $t('login.pages_login_login.continue_with_hygon_sso_008c8959') }} </el-button>
            </div>

            <div v-else class="mt-3 text-center text-[13px] opacity-80"> {{ $t('login.pages_login_login.don_t_have_an_account_1766183b') }} <el-link type="primary" :underline="false" @click="onRegister">{{ $t('login.pages_login_login.create_one_7dbf3de2') }}</el-link>
            </div>
          </el-form>
        </template>
      </div>

      <!-- Footer -->
      <div class="px-6 py-4 footer-row">
        <div class="flex items-center justify-between">
          <div class="text-[12px] opacity-70">{{ $t('login.pages_login_login.v_7a38d8cb') }}{{ version }}</div>
          <div class="flex items-center gap-2">
            <el-tooltip :content="$t('login.pages_login_login.english_36a336fd')" placement="top">
              <el-button circle size="small" data-no-translate @click="toggleSafeLocale()">
                <span class="locale-mark">{{ safeLocale === 'zh-CN' ? $uiText("EN") : $uiText("中") }}</span>
              </el-button>
            </el-tooltip>
            <el-tooltip
              :content="safeLocale === 'zh-CN' ? '浅色 / 深色' : 'Light / Dark'"
              placement="top"
            >
              <el-button circle size="small" @click="toggleDark()">
                <el-icon><component :is="isDark ? Moon : Sunny" /></el-icon>
              </el-button>
            </el-tooltip>
          </div>
        </div>
      </div>
    </div>
  </div>
</template>

<script setup lang="ts">import { uiText as localizeUiText } from '@/i18n/locale'

import { reactive, ref, onMounted, nextTick, toRaw, computed } from 'vue'
import type { FormInstance, FormRules } from 'element-plus'
import { ElMessage } from 'element-plus'
import { Lock, Moon, Sunny, Loading } from '@element-plus/icons-vue'
import { useRoute, useRouter } from 'vue-router'
import { useUserStore } from '@/stores/user'
import { toggleDark } from '@/composables'
import { randomState, getSafeRedirect } from '@/utils'
import { useDark } from '@vueuse/core'
import { safeLocale, toggleSafeLocale } from '@/i18n/locale'

const isDark = useDark()

const version = '1.0.0'
const ENTRY_KEY = 'sso.redirect'
const OAUTH_STATE_KEY = 'oauth_state'
const SSO_ATTEMPTS_KEY = 'sso.attempts' // Track SSO attempt history (fallback protection)
const MAX_SSO_ATTEMPTS = 5 // Max attempts (adjusted from 3 to 5 for more chances)
const ATTEMPT_WINDOW_MS = 60000 // 60-second attempt window (extended from 30s to 60s)

const router = useRouter()
const route = useRoute()
const userStore = useUserStore()

const formRef = ref<FormInstance>()
const pwdInputRef = ref()
const loading = ref(false)

const form = reactive({
  name: '',
  type: 'default',
  password: '',
  remember: true,
})

const rules: FormRules = {
  name: [
    { required: true, message: 'Please input account name', trigger: 'blur' },
    { min: 3, message: 'At least 3 characters', trigger: 'blur' },
  ],
  password: [
    { required: true, message: 'Please input password', trigger: 'blur' },
    { max: 64, message: 'Do not more than 64 characters', trigger: 'blur' },
  ],
}

const isAdminLogin = computed(() => route.name === 'LoginAdmin')
const autoSSO = computed(() => !isAdminLogin.value && !!userStore.envs?.ssoEnable)

function cleanExpiredAttempts() {
  // Clean up expired SSO attempt records
  const attemptsStr = localStorage.getItem(SSO_ATTEMPTS_KEY) || '[]'
  try {
    const attempts = JSON.parse(attemptsStr) as number[]
    const now = Date.now()
    const recentAttempts = attempts.filter((t) => now - t < ATTEMPT_WINDOW_MS)

    if (recentAttempts.length === 0) {
      // All records expired, clear data
      localStorage.removeItem(SSO_ATTEMPTS_KEY)
    } else if (recentAttempts.length < attempts.length) {
      // Partially expired, update records
      localStorage.setItem(SSO_ATTEMPTS_KEY, JSON.stringify(recentAttempts))
    }
  } catch (_error) {
    // Invalid data format, clear directly
    localStorage.removeItem(SSO_ATTEMPTS_KEY)
    console.warn('[SSO] Invalid attempts data, cleared')
  }
}

function recordSSOAttempt() {
  // Record this SSO attempt (using localStorage to avoid cross-domain loss)
  const now = Date.now()
  const attemptsStr = localStorage.getItem(SSO_ATTEMPTS_KEY) || '[]'
  const attempts = JSON.parse(attemptsStr) as number[]

  // Keep only attempts within the time window
  const recentAttempts = attempts.filter((t) => now - t < ATTEMPT_WINDOW_MS)
  recentAttempts.push(now)

  localStorage.setItem(SSO_ATTEMPTS_KEY, JSON.stringify(recentAttempts))
  return recentAttempts.length
}

function clearSSOAttempts() {
  localStorage.removeItem(SSO_ATTEMPTS_KEY)
}

// ========== Core function: redirect to SSO login page ==========
function startSSO() {
  if (!userStore.envs?.ssoAuthUrl) {
    ElMessage.error(localizeUiText("SSO is not configured"))
    return
  }

  // 1. Record redirect target (where to go after successful login)
  const target = getSafeRedirect(route.query.redirect)
  sessionStorage.setItem(ENTRY_KEY, target)

  // 2. Generate random state (security verification)
  const state = randomState()
  sessionStorage.setItem(OAUTH_STATE_KEY, state)

  // 3. Build SSO URL
  const u = new URL(userStore.envs?.ssoAuthUrl)
  u.searchParams.set('state', state)

  if (!u.searchParams.has('response_mode')) u.searchParams.set('response_mode', 'query')

  // 4. Redirect
  window.location.assign(u.toString())
}

async function onSubmit() {
  if (!formRef.value) return
  await formRef.value.validate(async (valid) => {
    if (!valid) return
    loading.value = true
    try {
      const { remember, ...payload } = toRaw(form)
      await userStore.login(payload)
      ElMessage.success(localizeUiText("Signed in successfully"))

      // Login successful, clear SSO attempt records and block flag
      clearSSOAttempts()
      sessionStorage.removeItem('sso.blocked')

      if (form.remember) localStorage.setItem('login.name', form.name)
      else localStorage.removeItem('login.name')

      const safe = getSafeRedirect(route.query.redirect)

      if (userStore.shouldAutoShowQuickStart) {
        // First-time manager: go to QuickStart, put original target in next
        const full = typeof safe === 'string' ? safe : router.resolve(safe).fullPath
        await router.replace({ name: 'QuickStart', query: { next: full } })
      } else if (userStore.shouldAutoShowUserQuickStart) {
        // First-time regular user: go to UserQuickStart
        const full = typeof safe === 'string' ? safe : router.resolve(safe).fullPath
        await router.replace({ name: 'UserQuickStart', query: { next: full } })
      } else {
        // Returning user: redirect per original logic
        await router.replace(safe)
      }
    } finally {
      loading.value = false
    }
  })
}

function onRegister() {
  router.push('/register')
}

onMounted(async () => {
  // ========== Data preparation ==========
  cleanExpiredAttempts() // 🛡️ Protection: clean up expired data

  try {
    await userStore.fetchEnvs() // Fetch environment config (including SSO config)
  } catch (error) {
    console.error('[Login] Failed to fetch envs:', error)
  }

  // Populate form data
  const q = route.query
  if (typeof q.name === 'string') form.name = q.name
  if (typeof q.type === 'string') form.type = q.type
  const savedName = localStorage.getItem('login.name')
  if (savedName && !form.name) form.name = savedName

  // ========== Core: auto SSO redirect logic ==========
  if (autoSSO.value) {
    // 🛡️ Guard 1: check block flag (prevent error page loop)
    const ssoBlocked = sessionStorage.getItem('sso.blocked')
    if (ssoBlocked === 'true') {
      console.warn('[SSO] SSO is blocked')
      ElMessage.warning(
        localizeUiText("SSO authentication is currently disabled. Please contact your administrator."),
      )
      return
    }

    // 🛡️ Guard 2: record attempt count (prevent infinite loop)
    const attemptCount = recordSSOAttempt()

    // 🛡️ Guard 3: stop if max attempts exceeded
    if (attemptCount > MAX_SSO_ATTEMPTS) {
      console.error(`[SSO] BLOCKED: Exceeded ${MAX_SSO_ATTEMPTS} attempts`)
      sessionStorage.setItem('sso.blocked', 'true')
      nextTick(() => {
        router.replace({
          path: '/sso-error',
          query: {
            error: 'sso_repeated_failure',
            error_description:
              'SSO authentication failed multiple times. Your account may not have the required permissions. Please contact your administrator to get access.',
          },
        })
      })
      return
    }

    // ✅ Core: redirect to SSO
    startSSO() // 👈👈👈 This is the core! Redirect to SSO
    return
  }

  // ========== Non-SSO mode: focus input field ==========
  await nextTick()
  try {
    if (!q.name) {
      ;(pwdInputRef.value?.input as HTMLInputElement)?.focus()
    }
  } catch {}
})
</script>

<style scoped>
.login-brand {
  display: flex;
  flex-direction: column;
  align-items: flex-end;
  line-height: 1;
}
.login-brand__vendor {
  color: var(--safe-primary);
  font-size: 16px;
  font-weight: 800;
  letter-spacing: 0.08em;
}
.login-brand__product {
  margin-top: 4px;
  font-size: 10px;
  font-weight: 600;
  opacity: 0.7;
}
.sso-mark {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 24px;
  height: 24px;
  margin-right: 10px;
  border-radius: 7px;
  background: var(--safe-primary);
  color: white;
  font-weight: 800;
}
.locale-mark {
  font-size: 11px;
  font-weight: 700;
}

/* —— 3D feel: soft shadow + translucent border + rounded corners + divider —— */
.login-card {
  --dlg-radius: 16px;
  --dlg-shadow: 0 18px 50px rgba(0, 0, 0, 0.18), 0 3px 10px rgba(0, 0, 0, 0.06);
  --dlg-border: 1px solid color-mix(in oklab, var(--el-border-color) 75%, transparent);
  --dlg-bg: color-mix(in oklab, var(--el-bg-color) 96%, #fff 4%);
  border-radius: var(--dlg-radius);
  background: var(--dlg-bg);
  box-shadow: var(--dlg-shadow);
  border: var(--dlg-border);
  overflow: hidden;
  backdrop-filter: saturate(1.1) blur(2px);
}

/* Header/footer divider and subtle background */
.header-row,
.footer-row {
  background: color-mix(in oklab, var(--el-bg-color) 98%, #fff 2%);
  border-bottom: 1px solid color-mix(in oklab, var(--el-border-color) 85%, transparent);
}
.footer-row {
  border-top: 1px solid color-mix(in oklab, var(--el-border-color) 85%, transparent);
  border-bottom: none;
}

/* Input fields with more depth: border + shadow (slight lift on hover/focus) */
.login-form :deep(.el-input__wrapper) {
  border: 1px solid color-mix(in oklab, var(--el-border-color) 88%, transparent);
  box-shadow: 0 1px 0 rgba(0, 0, 0, 0.04) inset;
  transition:
    box-shadow 0.2s ease,
    border-color 0.2s ease,
    background-color 0.2s ease;
}
.login-form :deep(.el-input__wrapper:hover) {
  border-color: color-mix(
    in oklab,
    var(--el-border-color) 60%,
    var(--safe-primary, var(--el-color-primary)) 15%
  );
}
.login-form :deep(.el-input.is-focus .el-input__wrapper),
.login-form :deep(.is-focus .el-input__wrapper) {
  box-shadow: 0 0 0 2px
    color-mix(in oklab, var(--safe-primary, var(--el-color-primary)) 24%, transparent);
  border-color: color-mix(
    in oklab,
    var(--safe-primary, var(--el-color-primary)) 40%,
    var(--el-border-color) 60%
  );
}

/* Large screen strategy: add spacing, don't significantly increase font size */
@media (min-width: 1440px) {
  .header-row {
    padding: 18px 24px 14px;
  }
  .footer-row {
    padding: 14px 24px 16px;
  }
}
</style>
