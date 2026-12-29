<template>
  <div>
    <el-text class="block textx-18 font-500" tag="b">{{ $t('deploy.pages_deploy_index.deployment_management_fd1d5b39') }}</el-text>
    <div class="flex items-center gap-3 mt-4">
      <el-button
        type="primary"
        round
        :icon="Plus"
        class="text-black"
        @click="
          () => {
            createAction = 'Create'
            createVisible = true
          }
        "
      > {{ $t('deploy.pages_deploy_index.create_deployment_ba258577') }} </el-button>
      <el-segmented v-model="currentType" :options="typeSegOptions" @change="handleTypeChange" />
    </div>
  </div>

  <el-card class="mt-6 safe-card" shadow="never">
    <el-table
      :height="'calc(100vh / var(--zoom) - 255px)'"
      :data="tableData"
      size="large"
      class="m-t-2"
      v-loading="loading"
      :element-loading-text="$loadingText"
      @filter-change="handleTableFilterChange"
    >
      <el-table-column prop="id" label="ID" width="80" fixed="left" align="center">
        <template #default="{ row }">
          <el-link type="primary" v-route="getDeployDetailRoute(row.id)">{{ row.id }}</el-link>
        </template>
      </el-table-column>

      <el-table-column
        prop="status"
        :label="$t('deploy.pages_deploy_index.status_bae7d5be')"
        width="150"
        column-key="status"
        :filters="statusFilters"
        :filter-multiple="true"
        :filtered-value="searchParams.status"
        :filter-method="passAll"
      >
        <template #default="{ row }">
          <el-tag :type="getStatusType(row.status)" :effect="isDark ? 'plain' : 'light'">{{
            row.status
          }}</el-tag>
        </template>
      </el-table-column>

      <el-table-column prop="deploy_name" :label="$t('deploy.pages_deploy_index.deploy_name_2fbd3108')" width="200" show-overflow-tooltip />

      <el-table-column prop="description" :label="$t('deploy.pages_deploy_index.description_55f8ebc8')" min-width="300">
        <template #default="{ row }">
          <el-text class="line-clamp-2">{{ row.description || '-' }}</el-text>
        </template>
      </el-table-column>

      <el-table-column prop="rollback_from_id" :label="$t('deploy.pages_deploy_index.rollback_from_b1f766bc')" width="130" align="center">
        <template #default="{ row }">
          <el-link
            v-if="row.rollback_from_id"
            type="primary"
            v-route="getDeployDetailRoute(row.rollback_from_id)"
          >
            #{{ row.rollback_from_id }}
          </el-link>
          <el-text v-else type="info">-</el-text>
        </template>
      </el-table-column>

      <el-table-column prop="created_at" :label="$t('deploy.pages_deploy_index.created_at_5db1542e')" width="180">
        <template #default="{ row }">
          {{ formatTimeStr(row.created_at) }}
        </template>
      </el-table-column>

      <el-table-column prop="approver_name" :label="$t('deploy.pages_deploy_index.approver_f18fc152')" width="150">
        <template #default="{ row }">
          {{ row.approver_name || '-' }}
        </template>
      </el-table-column>

      <el-table-column prop="approved_at" :label="$t('deploy.pages_deploy_index.approved_at_954ea97e')" width="180">
        <template #default="{ row }">
          {{ row.approved_at ? formatTimeStr(row.approved_at) : '-' }}
        </template>
      </el-table-column>

      <el-table-column prop="approval_result" :label="$t('deploy.pages_deploy_index.approval_result_6a168099')" width="140">
        <template #default="{ row }">
          <div v-if="row.approval_result === 'approved'" class="flex items-center gap-1">
            <el-icon color="#67c23a" :size="16"><CircleCheck /></el-icon>
            <el-text type="success">{{ $t('deploy.pages_deploy_index.approved_41b81eb8') }}</el-text>
          </div>
          <el-tooltip
            v-else-if="row.approval_result === 'rejected'"
            :content="row.rejection_reason || 'No reason provided'"
            placement="top"
            :disabled="!row.rejection_reason"
          >
            <div class="flex items-center gap-1 cursor-pointer">
              <el-icon color="#f56c6c" :size="16"><CircleClose /></el-icon>
              <el-text type="danger">{{ $t('deploy.pages_deploy_index.rejected_27eeb7a2') }}</el-text>
            </div>
          </el-tooltip>
          <el-text v-else type="info">-</el-text>
        </template>
      </el-table-column>

      <el-table-column :label="$t('deploy.pages_deploy_index.actions_c3cd636a')" width="130" fixed="right">
        <template #default="{ row }">
          <el-tooltip v-if="row.status === 'pending_approval' && userStore.cdRequireApproval && row.deploy_name === userStore.profile?.name" :content="$t('deploy.pages_deploy_index.share_approval_link_242f0a30')" placement="top">
            <el-button circle size="default" class="btn-success-plain" :icon="Share" @click="handleShare(row)" />
          </el-tooltip>
          <el-tooltip v-else-if="row.status === 'pending_approval'" :content="$t('deploy.pages_deploy_index.approve_reject_d3086b6f')" placement="top">
            <el-button circle size="default" class="btn-success-plain" :icon="Check" @click="handleApprove(row)" />
          </el-tooltip>
          <el-tooltip v-else-if="row.status === 'failed'" :content="$t('deploy.pages_deploy_index.retry_9f5cd8a2')" placement="top">
            <el-button circle size="default" class="btn-primary-plain" :icon="Refresh" @click="handleRetry(row)" />
          </el-tooltip>
          <el-tooltip v-else-if="row.status === 'deployed'" :content="$t('deploy.pages_deploy_index.rollback_f28daee2')" placement="top">
            <el-button circle size="default" class="btn-warning-plain" :icon="RefreshLeft" @click="handleRollback(row)" />
          </el-tooltip>
          <el-button v-else circle size="default" :icon="Check" disabled />

          <el-tooltip :content="$t('deploy.pages_deploy_index.cancel_77dfd213')" placement="top">
            <el-button circle size="default" class="btn-danger-plain" :icon="Close" :disabled="row.status !== 'pending_approval' || row.deploy_name !== userStore.profile?.name" @click="handleCancel(row)" />
          </el-tooltip>
        </template>
      </el-table-column>
    </el-table>

    <el-pagination
      v-model:current-page="pagination.page"
      v-model:page-size="pagination.pageSize"
      :total="pagination.total"
      :page-sizes="[10, 20, 50, 100]"
      layout="total, sizes, prev, pager, next, jumper"
      class="mt-4"
      @current-change="fetchData"
      @size-change="fetchData"
    />
  </el-card>

  <CreateDialog
    v-model:visible="createVisible"
    :action="createAction"
    :rollback-data="rollbackData"
    :default-type="currentType"
    @success="handleCreateSuccess"
  />

  <ApprovalDialog
    v-model:visible="approvalVisible"
    :deployment-data="currentDeployment"
    @success="fetchData"
  />
</template>

<script setup lang="ts">import { uiText as localizeUiText } from '@/i18n/locale'

import { ref, onMounted, reactive } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { Plus, Check, Close, RefreshLeft, Refresh, CircleCheck, CircleClose, Share } from '@element-plus/icons-vue'
import { ElMessageBox, ElMessage } from 'element-plus'
import { getDeployments, rollbackDeployment, retryDeployment, approveDeployment } from '@/services/deploy'
import { formatTimeStr, copyText } from '@/utils'
import type { DeploymentRequest, DeploymentStatus, DeploymentType } from '@/services/deploy/type'
import CreateDialog from './Components/CreateDialog.vue'
import ApprovalDialog from './Components/ApprovalDialog.vue'
import { useUserStore } from '@/stores/user'
import { useDark } from '@vueuse/core'

const isDark = useDark()
const userStore = useUserStore()
const route = useRoute()
const router = useRouter()

const loading = ref(false)
const tableData = ref<DeploymentRequest[]>([])

const currentType = ref<DeploymentType>('safe')
const typeSegOptions = [
  { label: 'Safe', value: 'safe' },
  { label: 'Lens', value: 'lens' },
] as const

const searchParams = reactive<{
  status: DeploymentStatus[]
}>({
  status: [],
})

const statusFilters = [
  { text: 'Pending Approval', value: 'pending_approval' },
  { text: 'Approved', value: 'approved' },
  { text: 'Rejected', value: 'rejected' },
  { text: 'Deploying', value: 'deploying' },
  { text: 'Deployed', value: 'deployed' },
  { text: 'Failed', value: 'failed' },
]

const pagination = reactive({
  page: 1,
  pageSize: 20,
  total: 0,
})

const createVisible = ref(false)
const createAction = ref<'Create' | 'Rollback'>('Create')
const rollbackData = ref<DeploymentRequest | null>(null)

const approvalVisible = ref(false)
const currentDeployment = ref<DeploymentRequest | null>(null)

const getStatusType = (status: DeploymentStatus) => {
  const typeMap: Record<DeploymentStatus, string> = {
    pending_approval: 'warning',
    approved: 'info',
    rejected: 'danger',
    deploying: 'primary',
    deployed: 'success',
    failed: 'danger',
  }
  return typeMap[status] || ''
}

const passAll = () => {
  return true
}

// Keep the URL query in sync with the type/status/pagination state so that
// returning from a deployment detail page restores the same list view.
const readQuery = () => {
  const q = router.currentRoute.value.query
  const type = q.type as string
  if (type === 'safe' || type === 'lens') currentType.value = type
  const statusStr = (q.status as string) || ''
  searchParams.status = statusStr ? (statusStr.split(',') as DeploymentStatus[]) : []
  pagination.page = Number(q.page || 1)
  pagination.pageSize = Number(q.pageSize || pagination.pageSize)
}

const writeQuery = () => {
  const query: Record<string, string> = {}
  query.type = currentType.value
  if (searchParams.status.length) query.status = searchParams.status.join(',')
  query.page = String(pagination.page)
  query.pageSize = String(pagination.pageSize)
  router.replace({ query })
}

const fetchData = async () => {
  try {
    writeQuery()
    loading.value = true
    const params: {
      offset: number
      limit: number
      sortBy: string
      order: 'asc' | 'desc'
      status?: DeploymentStatus
      type?: DeploymentType
    } = {
      offset: (pagination.page - 1) * pagination.pageSize,
      limit: pagination.pageSize,
      sortBy: 'created_at',
      order: 'desc',
    }

    if (searchParams.status.length > 0) {
      params.status = searchParams.status[0]
    }
    params.type = currentType.value

    const res = await getDeployments(params)
    tableData.value = res.items || []
    pagination.total = res.total_count || 0
  } catch (error) {
    console.error('Failed to fetch deployments:', error)
  } finally {
    loading.value = false
  }
}

const handleTableFilterChange = (filters: Record<string, DeploymentStatus[]>) => {
  if (filters.status) {
    searchParams.status = filters.status
  }
  pagination.page = 1
  fetchData()
}

const handleTypeChange = () => {
  pagination.page = 1
  // writeQuery (called inside fetchData) keeps type + status + pagination in URL
  fetchData()
}

const handleCreateSuccess = (type?: DeploymentType) => {
  if (type) currentType.value = type
  pagination.page = 1
  fetchData()
}

const getDeployDetailRoute = (id: number) => ({
  path: '/deploy/detail',
  query: { id: String(id), type: currentType.value },
})

const handleViewDetail = (id: number) => {
  router.push({ path: '/deploy/detail', query: { id: String(id), type: currentType.value } })
}

const handleApprove = (row: DeploymentRequest) => {
  currentDeployment.value = row
  approvalVisible.value = true
}

const handleShare = (row: DeploymentRequest) => {
  const url = new URL(window.location.href)
  url.searchParams.set('approvalId', String(row.id))
  url.searchParams.set('type', String(row.deploy_type || currentType.value))
  copyText(url.toString())
}

const handleRollback = async (row: DeploymentRequest) => {
  try {
    await ElMessageBox.confirm(
      `Are you sure you want to rollback deployment #${row.id}? This will create a new deployment request.`,
      localizeUiText("Confirm Rollback"),
      {
        confirmButtonText: localizeUiText("Confirm"),
        cancelButtonText: localizeUiText("Cancel"),
        type: 'warning',
      },
    )

    loading.value = true
    await rollbackDeployment(String(row.id))
    ElMessage.success(localizeUiText("Rollback request created successfully"))
    await fetchData()
  } catch (error) {
    if (error !== 'cancel') {
      console.error('Rollback failed:', error)
      ElMessage.error((error as Error)?.message || localizeUiText("Rollback failed"))
    }
  } finally {
    loading.value = false
  }
}

const handleCancel = async (row: DeploymentRequest) => {
  try {
    await ElMessageBox.confirm(
      `Are you sure you want to cancel deployment #${row.id}?`,
      localizeUiText("Confirm Cancel"),
      {
        confirmButtonText: localizeUiText("Confirm"),
        cancelButtonText: localizeUiText("Back"),
        type: 'warning',
      },
    )

    loading.value = true
    await approveDeployment(String(row.id), {
      approved: false,
      reason: 'Cancelled by requester',
    })
    ElMessage.success(localizeUiText("Deployment cancelled successfully"))
    await fetchData()
  } catch (error) {
    if (error !== 'cancel') {
      console.error('Cancel failed:', error)
      ElMessage.error((error as Error)?.message || localizeUiText("Cancel failed"))
    }
  } finally {
    loading.value = false
  }
}

const handleRetry = async (row: DeploymentRequest) => {
  try {
    await ElMessageBox.confirm(
      `Are you sure you want to retry deployment #${row.id}?`,
      localizeUiText("Confirm Retry"),
      {
        confirmButtonText: localizeUiText("Confirm"),
        cancelButtonText: localizeUiText("Cancel"),
        type: 'warning',
      },
    )

    loading.value = true
    await retryDeployment(String(row.id))
    ElMessage.success(localizeUiText("Deployment retry initiated successfully"))
    await fetchData()
  } catch (error) {
    if (error !== 'cancel') {
      console.error('Retry failed:', error)
      ElMessage.error((error as Error)?.message || localizeUiText("Retry failed"))
    }
  } finally {
    loading.value = false
  }
}

onMounted(async () => {
  // Check if there's an approval ID in the query params
  const approvalId = route.query.approvalId
  // Restore type + status + pagination from URL before the first fetch.
  readQuery()

  await fetchData()

  if (approvalId) {
    const deployment = tableData.value.find((item) => String(item.id) === String(approvalId))
    if (deployment && deployment.status === 'pending_approval') {
      currentDeployment.value = deployment
      approvalVisible.value = true

      // Clean up the URL after opening the dialog
      const url = new URL(window.location.href)
      url.searchParams.delete('approvalId')
      url.searchParams.delete('type')
      window.history.replaceState({}, '', url.toString())
    } else if (deployment) {
      ElMessage.warning(localizeUiText("This deployment is no longer pending approval"))
    } else {
      ElMessage.warning(localizeUiText("Deployment not found"))
    }
  }
})

defineOptions({
  name: 'DeployPage',
})
</script>

<style scoped>
.line-clamp-2 {
  display: -webkit-box;
  -webkit-line-clamp: 2;
  line-clamp: 2;
  -webkit-box-orient: vertical;
  overflow: hidden;
}
</style>
