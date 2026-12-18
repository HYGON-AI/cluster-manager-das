<template>
  <div class="flex justify-center min-h-[100svh]">
    <el-result icon="error" :title="$t('error.pages_error_errorpage.error_7f2f6a15')" :sub-title="subtitle">
      <template #extra>
        <el-button type="primary" @click="refreshPage">{{ $t('error.pages_error_errorpage.refresh_56e3badc') }}</el-button>
        <el-button type="danger" @click="switchAccount">{{ $t('error.pages_error_errorpage.switch_account_42960879') }}</el-button>
      </template>
    </el-result>
  </div>
</template>

<script lang="ts" setup>
import { useClusterStore } from '@/stores/cluster'
import { useUserStore } from '@/stores/user'
import { computed } from 'vue'
import { useRoute, useRouter } from 'vue-router'

const store = useClusterStore()
const userStore = useUserStore()
const route = useRoute()
const router = useRouter()
const messages: Record<string, string> = {
  'cluster-not-ready': 'Cluster is not ready',
  'api-unavailable': 'Primus-SaFE API is unavailable or returned an error',
  'feature-unavailable': 'The requested feature is unavailable',
}
const subtitle = computed(
  () => messages[String(route.query.reason ?? '')] ?? messages['cluster-not-ready'],
)
const refreshPage = async () => {
  try {
    await store.fetchClusters()
    // On successful refresh, navigate to homepage
    await router.replace('/')
  } catch (_error) {
    // If refresh fails, reload the page
    window.location.reload()
  }
}
const switchAccount = async () => {
  await userStore.logout()
  const clusterStore = useClusterStore()
  clusterStore.$reset?.()
  await router.replace('/login')
}
</script>

<style></style>
