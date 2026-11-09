<template>
  <div>
    <el-text class="block textx-18 font-500" tag="b">{{ $t('secrets.pages_secrets_index.secrets_1e3732ae') }}</el-text>
    <el-button
      type="primary"
      round
      :icon="Plus"
      class="m-t-4 text-black"
      @click="
        () => {
          state.showDialog = true
          state.curAction = 'Create'
          state.curId = ''
        }
      "
    > {{ $t('secrets.pages_secrets_index.create_secret_7ae93605') }} </el-button>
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
      <!-- <el-table-column prop="secretId" label="ID" min-width="120" :fixed="true" /> -->
      <el-table-column prop="secretName" :label="$t('secrets.pages_secrets_index.secret_name_de02cef8')" min-width="100">
        <template #default="{ row }">
          {{ row.secretName || '-' }}
        </template>
      </el-table-column>

      <el-table-column
        prop="type"
        :label="$t('secrets.pages_secrets_index.type_3deb7456')"
        min-width="100"
        :filters="[
          { text: 'ssh', value: 'ssh' },
          { text: 'image', value: 'image' },
          { text: 'general', value: 'general' },
        ]"
        :filter-method="filterType"
        :filter-multiple="false"
        column-key="type"
      >
        <template #default="{ row }">
          <el-tag
            :type="row.type === 'ssh' ? 'success' : row.type === 'image' ? 'primary' : 'warning'"
            :effect="isDark ? 'plain' : 'light'"
            >{{ row.type }}</el-tag
          >
        </template>
      </el-table-column>

      <el-table-column prop="userName" :label="$t('secrets.pages_secrets_index.user_name_a951840b')" min-width="120">
        <template #default="{ row }">
          {{ row.userName || '-' }}
        </template>
      </el-table-column>

      <el-table-column prop="creationTime" :label="$t('secrets.pages_secrets_index.creation_time_80b37acb')" width="180">
        <template #default="{ row: subRow }">
          {{ formatTimeStr(subRow.creationTime) }}
        </template>
      </el-table-column>

      <el-table-column :label="$t('secrets.pages_secrets_index.actions_c3cd636a')" width="120" fixed="right">
        <template #default="{ row }">
          <el-tooltip :content="$t('secrets.pages_secrets_index.delete_f6fdbe48')" placement="top">
            <el-button
              circle
              size="default"
              class="btn-danger-plain"
              :icon="Delete"
              :disabled="row.type === 'ssh' ? !userStore.isManager : false"
              @click="onDelete(row.secretId)"
            />
          </el-tooltip>
          <el-tooltip :content="$t('secrets.pages_secrets_index.edit_5301648d')" placement="top">
            <el-button
              circle
              class="btn-primary-plain"
              :icon="Edit"
              size="default"
              :disabled="row.type === 'ssh' ? !userStore.isManager : false"
              @click="openDialog(row.secretId)"
            />
          </el-tooltip>
        </template>
      </el-table-column>
    </el-table>
  </el-card>

  <AddDialog
    v-model:visible="state.showDialog"
    :id="state.curId"
    :action="state.curAction"
    @success="fetchData()"
  />
</template>
<script lang="ts" setup>import { uiText as localizeUiText } from '@/i18n/locale'

import { ref, onMounted, reactive, h } from 'vue'
import dayjs from 'dayjs'
import utc from 'dayjs/plugin/utc'
import { getSecrets, deleteSecret } from '@/services'
import AddDialog from './Components/AddDialog.vue'
import { Delete, Edit, Plus } from '@element-plus/icons-vue'
import { ElMessage, ElMessageBox } from 'element-plus'
import { useDark } from '@vueuse/core'
import { useUserStore } from '@/stores/user'
import { formatTimeStr } from '@/utils'

dayjs.extend(utc)

const isDark = useDark()
const userStore = useUserStore()
const loading = ref(false)
const tableData = ref([] as any[])

const state = reactive({
  showDialog: false,
  curAction: '',
  curId: '',
})

const filterType = (value: string, row: any) => row.type === value

const fetchData = async () => {
  try {
    loading.value = true

    const res = await getSecrets({ type: 'ssh,image,general' })
    tableData.value = res?.items || []
  } catch (err) {
    if (err instanceof Error) throw err
  } finally {
    loading.value = false
  }
}

const openDialog = (id: string) => {
  state.curAction = 'Edit'
  state.showDialog = true
  state.curId = id
}

const onDelete = (id: string) => {
  const msg = h('span', null, [
    'Are you sure you want to delete secret: ',
    h('span', { style: 'color: var(--el-color-primary); font-weight: 600' }, id),
    ' ?',
  ])

  ElMessageBox.confirm(msg, localizeUiText("Delete secret"), {
    confirmButtonText: localizeUiText("Delete"),
    cancelButtonText: localizeUiText("Cancel"),
    type: 'warning',
  }).then(async () => {
    await deleteSecret(id)
    ElMessage({
      type: 'success',
      message: localizeUiText("Delete completed"),
    })
    // Add 500ms delay to ensure backend data sync completes
    setTimeout(() => {
      fetchData()
    }, 500)
  })
}

onMounted(() => {
  fetchData()
})

defineOptions({
  name: 'sshSecretsPage',
})
</script>
<style scoped></style>
