// Modified by Hygon Information Technology Co., Ltd., 2026.

import { createApp } from 'vue'
import { createPinia } from 'pinia'
import piniaPersist from 'pinia-plugin-persistedstate'
import ElementPlus from 'element-plus'
import 'element-plus/dist/index.css'
import '@/assets/main.scss'
import './assets/main.css'
import 'uno.css'

import App from './App.vue'
import router from './router'
import vRoute from '@/directives/vRoute'
import { useUserStore } from './stores/user'
import { installSafeLocale, t, uiText, type MessageParams } from '@/i18n/locale'
import type { MessageKey } from '@/i18n/messages'

// ---------------------------------------------------------------------------
// Vite preload error handler — catches chunk preload failures globally
// (complements the router.onError handler in router/index.ts)
// ---------------------------------------------------------------------------
window.addEventListener('vite:preloadError', (event) => {
  console.warn('[Vite] Preload error detected, reloading page…', event)
  // Prevent the default error behaviour and force a full reload
  event.preventDefault()
  window.location.reload()
})

const app = createApp(App)

// Global default loading text
app.config.globalProperties.$loadingText = `Primus SaFE\n(Stability and Fault Endurance)`
app.config.globalProperties.$t = t
app.config.globalProperties.$uiText = uiText
declare module 'vue' {
  interface ComponentCustomProperties {
    $loadingText: string
    $t: (key: MessageKey, params?: MessageParams) => string
    $uiText: (source: string) => string
  }
}

const pinia = createPinia()
pinia.use(piniaPersist)

app.use(pinia)
app.use(router)
app.use(ElementPlus, { zIndex: 3000 })
app.directive('route', vRoute)

const user = useUserStore(pinia)
installSafeLocale()
user
  .ensureSessionOnce()
  .finally(() => router.isReady())
  .then(() => {
    app.mount('#app')
  })
