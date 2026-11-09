<template>
  <div v-loading="loading">
    <div v-if="detail" class="mb-4">
      <div class="flex items-center justify-between">
        <div class="flex items-center gap-4">
          <el-button :icon="ArrowLeft" @click="handleBack" class="mr-0"> {{ $t('deploy.pages_deploy_deploydetail.back_b52b36b7') }} </el-button>
          <div>
            <div class="flex items-center gap-3">
              <h2 class="text-xl font-semibold">{{ $t('deploy.pages_deploy_deploydetail.deployment_request_cca467fa') }}{{ detail.id }}</h2>
              <el-tag :type="getStatusType(detail.status)">
                {{ detail.status }}
              </el-tag>
            </div>
            <div class="text-sm text-gray-500 mt-1 flex items-center gap-2">
              <span>{{ $t('deploy.pages_deploy_deploydetail.initiated_by_491f5818') }} {{ detail.deploy_name }}</span>
              <span>•</span>
              <span>{{ formatTimeStr(detail.created_at) }}</span>
            </div>
          </div>
        </div>
      </div>
    </div>

    <el-tabs v-model="activeTab" class="mt-4">
      <el-tab-pane :label="$t('deploy.pages_deploy_deploydetail.overview_0efc2e6b')" name="overview">
        <el-card class="mt-2 safe-card" shadow="never">
          <div class="flex items-center mb-4">
            <div class="w-1 hx-16 bg-[var(--safe-primary)] mr-2 rounded-sm"></div>
            <span class="fs-subtitle font-medium">{{ $t('deploy.pages_deploy_deploydetail.deployment_details_41c6281d') }}</span>
          </div>
          <el-descriptions v-if="detail" :column="2" border>
            <el-descriptions-item label="ID">{{ detail.id }}</el-descriptions-item>
            <el-descriptions-item :label="$t('deploy.pages_deploy_deploydetail.status_bae7d5be')">
              <el-tag :type="getStatusType(detail.status)">{{ detail.status }}</el-tag>
            </el-descriptions-item>
            <el-descriptions-item :label="$t('deploy.pages_deploy_deploydetail.type_3deb7456')">
              {{ detail.deploy_type || 'safe' }}
            </el-descriptions-item>
            <el-descriptions-item :label="$t('deploy.pages_deploy_deploydetail.deploy_name_2fbd3108')" :span="2">
              {{ detail.deploy_name || '-' }}
            </el-descriptions-item>
            <el-descriptions-item :label="$t('deploy.pages_deploy_deploydetail.description_55f8ebc8')" :span="2">
              {{ detail.description || '-' }}
            </el-descriptions-item>
            <el-descriptions-item :label="$t('deploy.pages_deploy_deploydetail.branch_1627510b')" v-if="isLens">
              {{ detail.branch || '-' }}
            </el-descriptions-item>
            <el-descriptions-item :label="$t('deploy.pages_deploy_deploydetail.snapshot_id_c247f895')" v-if="isLens && detail.snapshot_id">
              {{ detail.snapshot_id }}
            </el-descriptions-item>
            <el-descriptions-item :label="$t('deploy.pages_deploy_deploydetail.rollback_from_id_e40c8023')" v-if="detail.rollback_from_id">
              {{ detail.rollback_from_id }}
            </el-descriptions-item>
            <el-descriptions-item :label="$t('deploy.pages_deploy_deploydetail.approval_result_6a168099')" v-if="detail.approval_result">
              <el-tag
                :type="detail.approval_result === 'approved' ? 'success' : 'danger'"
                size="small"
              >
                {{ detail.approval_result }}
              </el-tag>
            </el-descriptions-item>
            <el-descriptions-item
              :label="$t('deploy.pages_deploy_deploydetail.rejection_reason_24561f1b')"
              :span="2"
              v-if="detail.approval_result === 'rejected' && detail.rejection_reason"
            >
              {{ detail.rejection_reason }}
            </el-descriptions-item>
            <el-descriptions-item :label="$t('deploy.pages_deploy_deploydetail.created_at_5db1542e')">
              {{ formatTimeStr(detail.created_at) }}
            </el-descriptions-item>
            <el-descriptions-item :label="$t('deploy.pages_deploy_deploydetail.updated_at_22714274')">
              {{ formatTimeStr(detail.updated_at) }}
            </el-descriptions-item>
            <el-descriptions-item :label="$t('deploy.pages_deploy_deploydetail.approver_f18fc152')" v-if="detail.approver_name">
              {{ detail.approver_name }}
            </el-descriptions-item>
            <el-descriptions-item :label="$t('deploy.pages_deploy_deploydetail.approved_at_954ea97e')" v-if="detail.approved_at">
              {{ formatTimeStr(detail.approved_at) }}
            </el-descriptions-item>
            <el-descriptions-item :label="$t('deploy.pages_deploy_deploydetail.workload_id_d1100759')" v-if="detail.workload_id" :span="2">
              {{ detail.workload_id }}
            </el-descriptions-item>
          </el-descriptions>

          <!-- Image Versions -->
          <div
            v-if="
              !isLens && detail?.image_versions && Object.keys(detail.image_versions).length > 0
            "
            class="mt-6"
          >
            <div class="flex items-center mb-4">
              <div class="w-1 hx-16 bg-[var(--safe-primary)] mr-2 rounded-sm"></div>
              <span class="fs-subtitle font-medium">{{ $t('deploy.pages_deploy_deploydetail.image_versions_cef8342b') }}</span>
            </div>
            <el-table :data="imageVersionsTable" border>
              <el-table-column prop="component" :label="$t('deploy.pages_deploy_deploydetail.component_c92c529e')" min-width="150" />
              <el-table-column prop="version" :label="$t('deploy.pages_deploy_deploydetail.version_2da600bf')" min-width="200" />
            </el-table>
          </div>

          <!-- Environment Config -->
          <div v-if="!isLens && detail?.env_file_config" class="mt-6">
            <div class="flex items-center mb-4">
              <div class="w-1 hx-16 bg-[var(--safe-primary)] mr-2 rounded-sm"></div>
              <span class="fs-subtitle font-medium">{{ $t('deploy.pages_deploy_deploydetail.environment_config_693557c9') }}</span>
            </div>
            <el-input
              :model-value="detail?.env_file_config"
              type="textarea"
              :rows="10"
              readonly
              class="config-textarea"
            />
          </div>

          <!-- Lens Configs -->
          <div v-if="isLens && detail?.control_plane_config" class="mt-6">
            <div class="flex items-center mb-4">
              <div class="w-1 hx-16 bg-[var(--safe-primary)] mr-2 rounded-sm"></div>
              <span class="fs-subtitle font-medium">{{ $t('deploy.pages_deploy_deploydetail.control_plane_config_37348c2b') }}</span>
            </div>
            <el-input
              :model-value="detail?.control_plane_config"
              type="textarea"
              :rows="10"
              readonly
              class="config-textarea"
            />
          </div>

          <div v-if="isLens && detail?.data_plane_config" class="mt-6">
            <div class="flex items-center mb-4">
              <div class="w-1 hx-16 bg-[var(--safe-primary)] mr-2 rounded-sm"></div>
              <span class="fs-subtitle font-medium">{{ $t('deploy.pages_deploy_deploydetail.data_plane_config_49e71de7') }}</span>
            </div>
            <el-input
              :model-value="detail?.data_plane_config"
              type="textarea"
              :rows="10"
              readonly
              class="config-textarea"
            />
          </div>
        </el-card>
      </el-tab-pane>

      <el-tab-pane
        :label="$t('deploy.pages_deploy_deploydetail.diff_d23a1c9f')"
        name="diff"
        lazy
        v-if="isLens && (detail?.control_plane_diff || detail?.data_plane_diff)"
      >
        <el-card class="mt-2 safe-card" shadow="never">
          <el-collapse v-model="diffActive" accordion>
            <el-collapse-item
              v-if="detail?.control_plane_diff"
              name="control"
              :title="$t('deploy.pages_deploy_deploydetail.control_plane_diff_36f33beb')"
            >
              <div class="diff-view diff-view-full">
                <div
                  v-for="(line, idx) in controlPlaneDiffLines"
                  :key="`c-${idx}`"
                  class="diff-line"
                  :class="`diff-${line.kind}`"
                >
                  {{ line.text }}
                </div>
              </div>
            </el-collapse-item>

            <el-collapse-item v-if="detail?.data_plane_diff" name="data" :title="$t('deploy.pages_deploy_deploydetail.data_plane_diff_7db2270c')">
              <div class="diff-view diff-view-full">
                <div
                  v-for="(line, idx) in dataPlaneDiffLines"
                  :key="`d-${idx}`"
                  class="diff-line"
                  :class="`diff-${line.kind}`"
                >
                  {{ line.text }}
                </div>
              </div>
            </el-collapse-item>
          </el-collapse>
        </el-card>
      </el-tab-pane>

      <el-tab-pane
        :label="$t('deploy.pages_deploy_deploydetail.logs_126dd3b7')"
        name="logs"
        lazy
        v-if="detail?.workload_id && userStore.envs?.enableLog"
      >
        <LogTerminal
          v-if="workloadDetail"
          :wlid="detail.workload_id"
          :dispatchCount="workloadDetail.dispatchCount"
          :nodes="workloadDetail.nodes"
          :ranks="workloadDetail.ranks"
          :failedNodes="workloadDetail.failedNodes"
          :isDownload="userStore.envs?.enableLogDownload || false"
        />
        <el-card v-else v-loading="workloadLoading" class="mt-2 safe-card" shadow="never">
          <el-empty :description="$t('deploy.pages_deploy_deploydetail.loading_workload_information_a8d4044c')" />
        </el-card>
      </el-tab-pane>
    </el-tabs>
  </div>
</template>

<script setup lang="ts">import { uiText as localizeUiText } from '@/i18n/locale'

import { ref, computed, watch } from 'vue'
import { useRouter, useRoute } from 'vue-router'
import { ArrowLeft } from '@element-plus/icons-vue'
import { getDeploymentDetail } from '@/services/deploy'
import { getWorkloadDetail } from '@/services/workload'
import { formatTimeStr } from '@/utils'
import { useUserStore } from '@/stores/user'
import type { DeploymentRequest } from '@/services/deploy/type'
import LogTerminal from '@/components/Workload/LogTerminal.vue'
import { ElMessage } from 'element-plus'

const router = useRouter()
const route = useRoute()
const userStore = useUserStore()

interface WorkloadDetail {
  dispatchCount?: number
  nodes?: string[][]
  ranks?: string[][]
  failedNodes?: string[]
}

const activeTab = ref('overview')
const diffActive = ref<'control' | 'data'>('control')
const loading = ref(false)
const workloadLoading = ref(false)
const detail = ref<DeploymentRequest | null>(null)
const workloadDetail = ref<WorkloadDetail | null>(null)

const deploymentType = computed(() => detail.value?.deploy_type || 'safe')
const isLens = computed(() => deploymentType.value === 'lens')

watch(
  () => detail.value,
  (d) => {
    if (!d) return
    // Initialize diff: default expand the one that exists
    if (!d.control_plane_diff && d.data_plane_diff) diffActive.value = 'data'
    else diffActive.value = 'control'
  },
  { immediate: true },
)

type DiffLine = { kind: 'add' | 'del' | 'hunk' | 'meta' | 'context'; text: string }
const parseDiff = (diff?: string): DiffLine[] => {
  if (!diff) return []
  return diff.split('\n').map((line) => {
    if (line.startsWith('@@')) return { kind: 'hunk', text: line }
    if (line.startsWith('+++') || line.startsWith('---')) return { kind: 'meta', text: line }
    if (line.startsWith('+')) return { kind: 'add', text: line }
    if (line.startsWith('-')) return { kind: 'del', text: line }
    return { kind: 'context', text: line }
  })
}

const controlPlaneDiffLines = computed(() => parseDiff(detail.value?.control_plane_diff))
const dataPlaneDiffLines = computed(() => parseDiff(detail.value?.data_plane_diff))

const imageVersionsTable = computed(() => {
  if (!detail.value?.image_versions) return []
  return Object.entries(detail.value.image_versions).map(([component, version]) => ({
    component,
    version,
  }))
})

const getStatusType = (status?: string) => {
  const typeMap: Record<string, string> = {
    pending_approval: 'warning',
    approved: 'info',
    rejected: 'danger',
    deploying: 'primary',
    deployed: 'success',
    failed: 'danger',
  }
  return typeMap[status || ''] || ''
}

const fetchDetail = async () => {
  const id = route.query.id as string
  if (!id) {
    ElMessage.error(localizeUiText("Missing deployment ID"))
    router.push('/deploy')
    return
  }

  try {
    loading.value = true
    detail.value = await getDeploymentDetail(id)
  } catch (error) {
    console.error('Failed to fetch deployment detail:', error)
    ElMessage.error(localizeUiText("Failed to fetch deployment detail"))
  } finally {
    loading.value = false
  }
}

const handleBack = () => {
  const fromType = route.query.type as string | undefined
  if (fromType) {
    router.push({ path: '/deploy', query: { type: fromType } })
  } else {
    router.push('/deploy')
  }
}

const fetchWorkloadDetail = async () => {
  if (!detail.value?.workload_id) return

  try {
    workloadLoading.value = true
    workloadDetail.value = await getWorkloadDetail(detail.value.workload_id)
  } catch (error) {
    console.error('Failed to fetch workload detail:', error)
    ElMessage.error(localizeUiText("Failed to fetch workload detail"))
  } finally {
    workloadLoading.value = false
  }
}

// Watch detail to fetch workload detail when available
watch(
  () => detail.value?.workload_id,
  (workloadId) => {
    if (workloadId) {
      fetchWorkloadDetail()
    }
  },
  { immediate: true },
)

// Fetch deployment detail on mount
fetchDetail()
userStore.fetchEnvs()
</script>

<style scoped>
.config-textarea :deep(.el-textarea__inner) {
  font-family: 'Consolas', 'Monaco', 'Courier New', monospace;
  font-size: 13px;
  line-height: 1.6;
}

.diff-view {
  font-family: 'Consolas', 'Monaco', 'Courier New', monospace;
  font-size: 13px;
  line-height: 1.6;
  white-space: pre;
}
.diff-view-full {
  height: calc(100vh / var(--zoom) - 380px);
  overflow: auto;
  border: 1px solid var(--el-border-color);
  border-radius: 6px;
}
.diff-line {
  padding: 0 10px;
}
.diff-add {
  background: rgba(46, 160, 67, 0.12);
}
.diff-del {
  background: rgba(248, 81, 73, 0.12);
}
.diff-hunk,
.diff-meta {
  background: rgba(175, 184, 193, 0.18);
}
</style>
