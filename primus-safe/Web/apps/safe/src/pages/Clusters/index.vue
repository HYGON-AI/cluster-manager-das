<template>
  <div>
    <el-text class="block textx-18 font-500" tag="b">{{ $t('clusters.pages_clusters_index.clusters_f1524b9d') }}</el-text>
    <el-button
      type="primary"
      round
      :icon="Plus"
      class="m-t-4 text-black"
      @click="
        () => {
          addVisible = true
        }
      "
    > {{ $t('clusters.pages_clusters_index.create_cluster_81e3d723') }} </el-button>
    <el-button type="success" round class="m-t-4 ml-2" @click="importVisible = true"> {{ $t('native_zh.36fd29f158') }} </el-button>
  </div>
  <el-card class="mt-6 safe-card" shadow="never">
    <el-table
      :height="'calc(100vh / var(--zoom) - 205px)'"
      :data="clusterStore.items"
      size="large"
      class="m-t-2"
      v-loading="loading"
      :element-loading-text="$loadingText"
    >
      <el-table-column prop="clusterId" :label="$t('clusters.pages_clusters_index.cluster_id_cac52d29')">
        <template #default="{ row }">
          <el-link type="primary" v-route="{ path: '/cluster/detail', query: { id: row.clusterId } }">{{ row.clusterId }}</el-link>
        </template>
      </el-table-column>
      <el-table-column prop="phase" :label="$t('clusters.pages_clusters_index.phase_f6371a49')">
        <template #default="{ row }">
          <el-tag :type="row.phase === 'Ready' ? 'success' : 'danger'">{{ row.phase }}</el-tag>
        </template>
      </el-table-column>
      <el-table-column prop="managementMode" :label="$t('clusters.pages_clusters_index.mode_a7b93d21')">
        <template #default="{ row }">
          <el-tag :type="row.managementMode === 'Imported' ? 'warning' : 'info'">
            {{ row.managementMode || 'Provisioned' }}
          </el-tag>
        </template>
      </el-table-column>
	  <el-table-column :label="$t('clusters.pages_clusters_index.imported_policy_5305e829')" min-width="210">
		<template #default="{ row }">
		  <template v-if="row.managementMode === 'Imported'">
			<el-tag v-if="row.allowClusterResourceMutation" type="success">{{ $t('native_zh.945b666737') }}</el-tag>
			<el-tag v-else type="warning">{{ $t('native_zh.092bcb87aa') }}</el-tag>
			<el-tag v-if="row.manageAddons" class="ml-1" type="info">{{ $t('native_zh.44c33a7a9f') }}</el-tag>
		  </template>
		  <span v-else>-</span>
		</template>
	  </el-table-column>

      <el-table-column prop="isProtected" :label="$t('clusters.pages_clusters_index.is_protected_8d98e3a5')">
        <template #default="{ row }">
          <el-switch
            v-model="row.isProtected"
            size="large"
            class="m-r-2"
            inline-prompt
            :active-icon="Check"
            :inactive-icon="Close"
            @change="(val: boolean) => changeProtected(val, row.clusterId)"
          />
        </template>
      </el-table-column>
      <el-table-column prop="creationTime" :label="$t('clusters.pages_clusters_index.creation_time_80b37acb')">
        <template #default="{ row }">
          {{ row.creationTime ? formatDisplayTime(row.creationTime, 'YYYY-MM-DD HH:mm:ss') : '-' }}
        </template>
      </el-table-column>
      <el-table-column :label="$t('clusters.pages_clusters_index.actions_c3cd636a')" width="180" fixed="right">
        <template #default="{ row }">
          <!-- First 2 actions inline -->
          <template v-for="act in getActions(row).slice(0, 2)" :key="act.key">
            <el-tooltip :content="act.label" placement="top">
              <el-button
                circle
                size="default"
                :class="act.btnClass"
                :icon="act.icon"
                :disabled="act.disabled?.(row) ?? false"
                @click="act.onClick(row)"
              />
            </el-tooltip>
          </template>

          <el-popover
            v-if="getActions(row).length > 2"
            placement="bottom-start"
            trigger="click"
            :width="240"
            :teleported="true"
            :enterable="true"
            popper-class="actions-menu"
            :visible="moreOpenId === row.clusterId"
            @hide="moreOpenId === row.clusterId && (moreOpenId = null)"
          >
            <template #reference>
              <el-button
                circle
                class="btn-primary-plain"
                :icon="MoreFilled"
                size="default"
                @click.stop="toggleMore(row.clusterId)"
              />
            </template>

            <ul class="menu-col">
              <li
                v-for="act in getActions(row).slice(2)"
                :key="act.key"
                :class="['menu-item', { disabled: act.disabled?.(row) }]"
                @click.stop="handleMenuClick(act, row)"
              >
                <component :is="act.icon" class="menu-ico" />
                <span class="menu-label">{{ act.label }}</span>
              </li>
            </ul>
          </el-popover>
        </template>
      </el-table-column>
    </el-table>
  </el-card>

  <ManageDialog
    v-model:visible="state.showDialog"
    :action="state.curAction"
    :rowdata="state.rowData"
    :id="state.id"
  />

  <AddDialog v-model:visible="addVisible" @success="clusterStore.fetchClusters()" />
  <ImportDialog v-model:visible="importVisible" @success="clusterStore.fetchClusters()" />

  <el-dialog
    v-model="editState.editVisible"
    :title="$t('clusters.pages_clusters_index.bind_image_secret_e1dced45')"
    width="520px"
    :close-on-click-modal="false"
    destroy-on-close
  >
    <div class="space-y-3">
      <div class="textx-12 mt-2 flex" style="font-weight: 500; align-items: center"> {{ $t('clusters.pages_clusters_index.image_secret_98708222') }} <el-select
          v-model="selectedSecretId"
          size="default"
          class="mt-3 mb-3 ml-2"
          style="width: 300px"
        >
          <el-option
            v-for="item in editState.imageSecretOptions"
            :key="item"
            :label="item"
            :value="item"
          />
        </el-select>
      </div>
    </div>

    <template #footer>
      <el-button :disabled="editState.bindLoading" @click="editState.editVisible = false"
        >{{ $t('clusters.pages_clusters_index.cancel_77dfd213') }}</el-button
      >
      <el-button
        type="primary"
        :loading="editState.bindLoading"
        :disabled="!selectedSecretId"
        @click="onBindConfirm"
        >{{ $t('clusters.pages_clusters_index.confirm_04a21221') }}</el-button
      >
    </template>
  </el-dialog>
</template>
<script lang="ts" setup>
import { formatDisplayTime } from '@/utils/displayTime'
import { uiText as localizeUiText } from '@/i18n/locale'

import { ref, onMounted, reactive, nextTick, h } from 'vue'
import { useClusterStore } from '@/stores/cluster'
import { useUserStore } from '@/stores/user'
import { getNodesList, editClusterProtected, deleteCluster, getClusterDetail } from '@/services'
import { getSecrets } from '@/services'
import ManageDialog from './Components/ManageDialog.vue'
import { Check, Close, Plus, Minus, Edit, Delete, MoreFilled } from '@element-plus/icons-vue'
import { ElMessage, ElMessageBox } from 'element-plus'
import AddDialog from './Components/AddDialog.vue'
import ImportDialog from './Components/ImportDialog.vue'
import { useRouter } from 'vue-router'
import dayjs from 'dayjs'

interface ClusterRowItem {
  clusterId: string
  managementMode?: 'Provisioned' | 'Imported'
  phase: string
  endpoint: string
  storage: unknown
  isProtected: boolean
  allowClusterResourceMutation?: boolean
  manageAddons?: boolean
}

const router = useRouter()
const userStore = useUserStore()

const state = reactive({
  showDialog: false,
  curAction: '',
  id: '',
  rowData: [],
})

const editState = reactive({
  curId: '',
  curSerect: '',
  imageSecretOptions: [] as string[],
  bindLoading: false,
  editVisible: false,
})
const selectedSecretId = ref('')

const addVisible = ref(false)
const importVisible = ref(false)
const clusterStore = useClusterStore()
const loading = ref(false)

const getNodeList = async (id?: string) => {
  const res = await getNodesList({ clusterId: id, limit: -1, brief: true })
  state.rowData = res.items || []
}

type Action = {
  key: string
  label: string
  icon: any
  btnClass?: string
  disabled?: (row: ClusterRowItem) => boolean
  onClick: (row: ClusterRowItem) => void | Promise<void>
}
const getActions = (row: ClusterRowItem): Action[] => {
  const detachAction: Action = {
    key: 'delete',
    label: row.managementMode === 'Imported' ? 'Detach' : 'Delete',
    icon: Delete,
    btnClass: 'btn-danger-plain',
    onClick: async (r: ClusterRowItem) => {
      const imported = r.managementMode === 'Imported'
      const msg = h('span', null, [
        imported
          ? '解除纳管只删除 SaFE 管理数据和映射标签，不会重置或删除真实 Kubernetes 集群：'
          : 'Are you sure you want to delete cluster: ',
        h('span', { style: 'color: var(--el-color-primary); font-weight: 600' }, r.clusterId),
        ' ?',
      ])

      await ElMessageBox.confirm(msg, imported ? localizeUiText("解除现有集群纳管") : localizeUiText("Delete cluster"), {
        confirmButtonText: imported ? localizeUiText("解除纳管") : localizeUiText("Delete"),
        cancelButtonText: localizeUiText("Cancel"),
        type: 'warning',
      })
      await deleteCluster(r.clusterId)
      ElMessage.success(imported ? localizeUiText("已解除纳管") : localizeUiText("Deleted"))
      clusterStore.fetchClusters()
    },
  }
  // Imported inventory is reconciled from the target Kubernetes API. The
  // provision/unprovision and image-secret actions have different semantics
  // and are intentionally hidden to prevent users from invoking Kubespray-era
  // workflows on an existing cluster.
	if (row.managementMode === 'Imported') return [detachAction]

  return [
    {
      key: 'manage',
      label: 'Manage',
      icon: Plus,
      btnClass: 'btn-success-plain',
      onClick: () => openDialog('Manage', row),
    },
    {
      key: 'unmanage',
      label: 'Unmanage',
      icon: Minus,
      btnClass: 'btn-danger-plain',
      onClick: () => openDialog('Unmanage', row),
    },
    {
      key: 'bind',
      label: 'Bind Image Secret',
      icon: Edit,
      btnClass: 'btn-primary-plain',
      onClick: () => handleBind(row.clusterId),
    },
    detachAction,
  ]
}

const moreOpenId = ref<string | null>(null) // Currently open popover row ID (only one at a time)
const toggleMore = async (id: string) => {
  if (moreOpenId.value === id) {
    moreOpenId.value = null
    return
  }
  moreOpenId.value = null
  await nextTick()
  moreOpenId.value = id
}
const closeMore = () => {
  moreOpenId.value = null
}
const handleMenuClick = async (act: Action, row: ClusterRowItem) => {
  if (act.disabled?.(row)) return
  await act.onClick(row)
  closeMore()
}

const jumpToDetail = (id: string) => {
  router.push({ path: '/cluster/detail', query: { id } })
}

const handleBind = async (id: string) => {
  const res = await getClusterDetail(id)
  selectedSecretId.value = res?.imageSecretId || ''
  editState.curId = id
  fetchSecrets()
  editState.editVisible = true
}

const openDialog = (action: 'Manage' | 'Unmanage', row?: ClusterRowItem) => {
  state.curAction = action
  state.showDialog = true
  state.id = row?.clusterId || ''
  // Manage: fetch nodes with no cluster assigned
  // Unmanage: fetch nodes assigned to current cluster
  getNodeList(action === 'Manage' ? '' : row?.clusterId)
}

const changeProtected = async (val: boolean, id: string) => {
  try {
    await editClusterProtected(id, { isProtected: val })
    ElMessage({
      type: 'success',
      message: localizeUiText("Edit completed"),
    })
  } catch (err) {
    if (err instanceof Error) throw err
  } finally {
    clusterStore.fetchClusters()
  }
}
const onBindConfirm = async () => {
  try {
    await editClusterProtected(editState.curId, { imageSecretId: selectedSecretId.value })
    ElMessage({
      type: 'success',
      message: localizeUiText("Bind completed"),
    })
    editState.editVisible = false
    editState.curId = ''
    selectedSecretId.value = ''
  } catch (err) {
    if (err instanceof Error) throw err
  } finally {
    clusterStore.fetchClusters()
  }
}

const fetchSecrets = async () => {
  const imageSecrets = await getSecrets({ type: 'image' }).catch(() => ({ items: [] }))
  editState.imageSecretOptions = (imageSecrets?.items ?? []).map(
    (s: any) => s.secretId ?? s.name ?? s.id,
  )
}

onMounted(() => {
  loading.value = true
  clusterStore.fetchClusters()
  loading.value = false
})
defineOptions({
  name: 'ClustersPage',
})
</script>
