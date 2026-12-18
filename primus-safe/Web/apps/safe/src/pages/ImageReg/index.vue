<template>
  <div>
    <el-text class="block textx-18 font-500" tag="b">{{ $t('imagereg.pages_imagereg_index.images_registries_88b217f9') }}</el-text>
    <el-button
      type="primary"
      round
      :icon="Plus"
      class="m-t-4 color-black"
      @click="
        () => {
          state.showDialog = true
          state.curAction = 'Create'
        }
      "
    > {{ $t('imagereg.pages_imagereg_index.create_registry_1c7e2360') }} </el-button>
  </div>
  <el-card class="mt-6 safe-card" shadow="never">
    <el-table
      :height="'calc(100vh / var(--zoom) - 205px)'"
      :data="state.rowData"
      size="large"
      class="m-t-2"
      v-loading="loading"
      :element-loading-text="$loadingText"
    >
      <el-table-column
        prop="workspaceId"
        :label="$t('imagereg.pages_imagereg_index.name_id_132e7ba9')"
        min-width="220"
        :fixed="true"
        align="left"
      >
        <template #default="{ row }">
          <div class="flex flex-col items-start">
            <el-link type="primary" class="pointer-events-none">{{ row.name }}</el-link>
            <div class="text-[13px] text-gray-400">
              {{ row.id }}
              <el-icon
                class="cursor-pointer hover:text-blue-500 transition"
                size="11"
                @click="copyText(row.id)"
              >
                <CopyDocument />
              </el-icon>
            </div>
          </div>
        </template>
      </el-table-column>
      <el-table-column prop="default" :label="$t('imagereg.pages_imagereg_index.default_808d7dca')" min-width="120" />
      <el-table-column prop="created_at" :label="$t('imagereg.pages_imagereg_index.created_at_5db1542e')" min-width="120">
        <template #default="{ row }">
          {{ row.created_at ? formatDisplayTime(row.created_at * 1000, 'YYYY-MM-DD HH:mm:ss') : '-' }}
        </template>
      </el-table-column>
      <el-table-column prop="updated_at" :label="$t('imagereg.pages_imagereg_index.updated_at_22714274')" min-width="120">
        <template #default="{ row }">
          {{ row.updated_at ? formatDisplayTime(row.updated_at * 1000, 'YYYY-MM-DD HH:mm:ss') : '-' }}
        </template>
      </el-table-column>
      <el-table-column prop="url" label="URL" min-width="120" />
      <el-table-column prop="username" :label="$t('imagereg.pages_imagereg_index.user_name_a951840b')" min-width="120" />
      <el-table-column :label="$t('imagereg.pages_imagereg_index.actions_c3cd636a')" width="120" fixed="right">
        <template #default="{ row }">
          <el-tooltip :content="$t('imagereg.pages_imagereg_index.edit_5301648d')" placement="top">
            <el-button
              circle
              class="btn-primary-plain"
              :icon="Edit"
              size="default"
              @click="
                () => {
                  state.curAction = 'Edit'
                  state.showDialog = true
                  state.curReg = {
                    id: row.id,
                    name: row.name,
                    url: row.url,
                    username: row.username,
                  }
                }
              "
            />
          </el-tooltip>
          <el-tooltip :content="$t('imagereg.pages_imagereg_index.delete_f6fdbe48')" placement="top">
            <el-button
              circle
              size="default"
              class="btn-danger-plain"
              :icon="Delete"
              @click="onDelete(row.id, row.name)"
            />
          </el-tooltip>
        </template>
      </el-table-column>
    </el-table>
  </el-card>

  <AddDialog
    v-model:visible="state.showDialog"
    :regData="state.curReg"
    :action="state.curAction"
    @success="getRegs()"
  />
</template>

<script lang="ts" setup>
import { formatDisplayTime } from '@/utils/displayTime'
import { uiText as localizeUiText } from '@/i18n/locale'

import { ref, onMounted, h, reactive } from 'vue'
import { deleteImageReg, getImageRegList } from '@/services'
import { ElMessage, ElMessageBox } from 'element-plus'
import { Delete, CopyDocument, Plus, Edit } from '@element-plus/icons-vue'
import { copyText } from '@/utils/index'
import { useUserStore } from '@/stores/user'

import AddDialog from './Components/AddDialog.vue'
import { useDark } from '@vueuse/core'
import dayjs from 'dayjs'

const isDark = useDark()
const userStore = useUserStore()

const loading = ref(false)

const state = reactive({
  showDialog: false,
  curAction: '',
  rowData: [] as any[],
  curReg: {
    id: 0,
    name: '',
    username: '',
    url: '',
  },
})

const onDelete = (id: string, name: string) => {
  const msg = h('span', null, [
    'Are you sure you want to delete Registry: ',
    h('span', { style: 'color: var(--el-color-primary); font-weight: 600' }, name),
    ' ?',
  ])

  ElMessageBox.confirm(msg, localizeUiText("Delete Image Registry"), {
    confirmButtonText: localizeUiText("Delete"),
    cancelButtonText: localizeUiText("Cancel"),
    type: 'warning',
  })
    .then(async () => {
      await deleteImageReg(id)
      ElMessage({
        type: 'success',
        message: localizeUiText("Delete completed"),
      })
      getRegs()
    })
    .catch((err) => {
      if (err === 'cancel' || err === 'close') {
        ElMessage.info(localizeUiText("Delete canceled"))
      }
    })
}

const getRegs = async () => {
  loading.value = true
  const res = await getImageRegList({})
  state.rowData = res || []
  loading.value = false
}

onMounted(() => {
  getRegs()
})

defineOptions({
  name: 'ImageRegistriesPage',
})
</script>

<style scoped>
.expand-inner-table {
  width: 100%;
  box-sizing: border-box;
}
</style>
