<template>
  <div>
    <el-text class="block textx-18 font-500" tag="b">{{ $t('nodeflavor.pages_nodeflavor_index.nodeflavors_a61d7046') }}</el-text>
    <el-button
      type="primary"
      round
      :icon="Plus"
      class="m-t-4 text-black"
      @click="
        () => {
          state.showDialog = true
          state.curAction = 'Create'
        }
      "
    > {{ $t('nodeflavor.pages_nodeflavor_index.create_nodeflavor_e57a9d95') }} </el-button>
  </div>
  <el-card class="mt-6 safe-card" shadow="never">
    <el-table
      :height="'calc(100vh / var(--zoom) - 200px)'"
      :data="tableData"
      size="large"
      class="m-t-2"
      v-loading="loading"
      :element-loading-text="$loadingText"
    >
      <el-table-column prop="flavorId" label="ID" min-width="120" :fixed="true">
        <template #default="{ row }">
          <el-link type="primary" @click="openDialog('Detail', row)">{{ row.flavorId }}</el-link>
        </template>
      </el-table-column>
      <el-table-column prop="memory" :label="$t('nodeflavor.pages_nodeflavor_index.memory_89c8a285')" min-width="100" />
      <el-table-column prop="cpu" label="CPU" min-width="100">
        <template #default="{ row }">
          {{ row.cpu?.quantity ?? '-' }}
        </template>
      </el-table-column>
      <el-table-column prop="hygon.com/hcu" label="HCU" min-width="100">
        <template #default="{ row }">
          {{ row.gpu?.quantity ?? '-' }}
        </template>
      </el-table-column>
      <el-table-column prop="ephemeral-storage" :label="$t('nodeflavor.pages_nodeflavor_index.ephemeral_storage_4bf22a80')" min-width="100">
        <template #default="{ row }">
          {{ row.extendedResources?.['ephemeral-storage'] ?? '-' }}
        </template>
      </el-table-column>
      <el-table-column prop="rdma/hca" :label="$t('nodeflavor.pages_nodeflavor_index.rdma_6302bc44')" min-width="140">
        <template #default="{ row }">
          {{ row.extendedResources?.['rdma/hca'] ?? '-' }}
        </template>
      </el-table-column>

      <el-table-column :label="$t('nodeflavor.pages_nodeflavor_index.actions_c3cd636a')" width="120" fixed="right">
        <template #default="{ row }">
          <el-tooltip :content="$t('nodeflavor.pages_nodeflavor_index.delete_f6fdbe48')" placement="top">
            <el-button
              circle
              size="default"
              class="btn-danger-plain"
              :icon="Delete"
              @click="onDelete(row.flavorId)"
            />
          </el-tooltip>
          <el-tooltip :content="$t('nodeflavor.pages_nodeflavor_index.edit_5301648d')" placement="top">
            <el-button
              circle
              class="btn-primary-plain"
              :icon="Edit"
              size="default"
              @click="openDialog('Edit', row)"
            />
          </el-tooltip>
        </template>
      </el-table-column>
    </el-table>
  </el-card>

  <AddDialog
    v-model:visible="state.showDialog"
    :action="state.curAction"
    :flavor="state.curFlavor"
    @success="fetchData()"
  />
</template>
<script lang="ts" setup>import { uiText as localizeUiText } from '@/i18n/locale'

import { ref, onMounted, reactive, h } from 'vue'
import dayjs from 'dayjs'
import utc from 'dayjs/plugin/utc'
import { getNodeFlavors, type FlavorOptionsType, deleteNodeFlavor } from '@/services'
import AddDialog from './Components/AddDialog.vue'
import { Edit, Delete, Plus } from '@element-plus/icons-vue'
import { ElMessage, ElMessageBox } from 'element-plus'
import { useUserStore } from '@/stores/user'
// import FlavorDetail from './FlavorDetail.vue'
// import { useFlavorStore } from '@/stores/flavor'
// import { useRouter } from 'vue-router'

// const router = useRouter()
// const store = useFlavorStore()

dayjs.extend(utc)

const userStore = useUserStore()
const loading = ref(false)
const tableData = ref([] as FlavorOptionsType[])

const state = reactive({
  showDialog: false,
  curAction: '',
  curFlavor: {} as FlavorOptionsType,
})

// const jumpToDetail = (item) => {
//   store.set(item)
//   router.push({ name: 'nodeFlavorDetail', params: { id: item.flavorId } })
// }

const fetchData = async () => {
  try {
    loading.value = true

    const res = await getNodeFlavors()
    tableData.value = res?.items || []
  } catch (err) {
    if (err instanceof Error) throw err
  } finally {
    loading.value = false
  }
}

const onDelete = (id: string) => {
  const msg = h('span', null, [
    'Are you sure you want to delete nodeflavor: ',
    h('span', { style: 'color: var(--el-color-primary); font-weight: 600' }, id),
    ' ?',
  ])

  ElMessageBox.confirm(msg, localizeUiText("Delete nodeflavor"), {
    confirmButtonText: localizeUiText("Delete"),
    cancelButtonText: localizeUiText("Cancel"),
    type: 'warning',
  }).then(async () => {
    await deleteNodeFlavor(id)
    ElMessage({
      type: 'success',
      message: localizeUiText("Delete completed"),
    })
    fetchData()
  })
}

const openDialog = (action: string, row: FlavorOptionsType) => {
  state.curAction = action
  state.showDialog = true
  state.curFlavor = row
}

onMounted(() => {
  fetchData()
})

defineOptions({
  name: 'nodeFlavorPage',
})
</script>
<style scoped></style>
