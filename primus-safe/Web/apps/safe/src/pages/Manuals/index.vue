<template>
  <div class="manual-page">
    <div class="manual-toolbar">
      <div>
        <h1>{{ title }}</h1>
        <p>{{ $t('native_zh.296e1164bd') }}</p>
      </div>
      <el-button @click="openStandalone">{{ $t('native_zh.aa2769759d') }}</el-button>
    </div>
    <iframe :key="source" :src="source" :title="title" class="manual-frame" />
  </div>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import { useRoute } from 'vue-router'
import { safeLocale, t } from '@/i18n/locale'
import { revision as userManualRevision } from './user-manual-version.json'

const route = useRoute()
const source = computed(() => {
  const path = String(route.meta.manualPath || '/manuals/user/index.html')
  const localized = safeLocale.value === 'en-US' ? path.replace(/\.html$/, '.en.html') : path
  // Version both iframe and standalone URLs so old language caches cannot mix.
  return path.startsWith('/manuals/user/')
    ? `${localized}?v=${userManualRevision}`
    : localized
})
const title = computed(() =>
  route.name === 'OperationsGuide' ? t('manual.operations.title') : t('manual.user.title'),
)

const openStandalone = () => window.open(source.value, '_blank', 'noopener,noreferrer')
</script>

<style scoped>
.manual-page {
  display: flex;
  flex-direction: column;
  gap: 16px;
  height: calc(100vh - 88px);
  min-height: 680px;
  padding: 20px;
}

.manual-toolbar {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 24px;
  padding: 16px 20px;
  border: 1px solid var(--el-border-color-light);
  border-radius: 12px;
  background: var(--el-bg-color);
}

.manual-toolbar h1 {
  margin: 0 0 6px;
  color: var(--el-text-color-primary);
  font-size: 22px;
}

.manual-toolbar p {
  margin: 0;
  color: var(--el-text-color-secondary);
}

.manual-frame {
  width: 100%;
  flex: 1;
  min-height: 0;
  border: 1px solid var(--el-border-color-light);
  border-radius: 12px;
  background: #fff;
}
</style>
