<template>
  <el-dialog
    :model-value="visible"
    @update:model-value="$emit('update:visible', $event)"
    :title="$t('dataset.pages_dataset_components_detaildialog.dataset_detail_0c83ed10')"
    width="900px"
    :close-on-click-modal="false"
    destroy-on-close
  >
    <div v-loading="loading" :element-loading-text="$loadingText" class="p-y-3 p-x-5">
      <template v-if="detail">
        <!-- Basic information -->
        <div class="flex items-center m-b-4">
          <div class="w-1 hx-16 bg-[var(--safe-primary)] mr-2 rounded-sm"></div>
          <span class="fs-subtitle font-medium">{{ $t('dataset.pages_dataset_components_detaildialog.basic_information_b0d5be39') }}</span>
        </div>

        <el-descriptions :column="2" border class="m-b-6">
          <el-descriptions-item :label="$t('dataset.pages_dataset_components_detaildialog.name_709a2322')">
            {{ detail.displayName }}
          </el-descriptions-item>
          <el-descriptions-item :label="$t('dataset.pages_dataset_components_detaildialog.dataset_id_21e2b8ab')">
            {{ detail.datasetId }}
          </el-descriptions-item>
          <el-descriptions-item :label="$t('dataset.pages_dataset_components_detaildialog.source_6da13add')">
            <el-tag
              v-if="detail.source === 'huggingface'"
              type="warning"
              :effect="isDark ? 'plain' : 'light'"
            > {{ $t('dataset.pages_dataset_components_detaildialog.huggingface_47c1c585') }} </el-tag>
            <el-tag
              v-else-if="detail.source === 'upload'"
              type="info"
              :effect="isDark ? 'plain' : 'light'"
            > {{ $t('dataset.pages_dataset_components_detaildialog.upload_8bdf057f') }} </el-tag>
            <span v-else>-</span>
          </el-descriptions-item>
          <el-descriptions-item :label="$t('dataset.pages_dataset_components_detaildialog.source_url_601856b5')" v-if="detail.source === 'huggingface'">
            <el-link
              v-if="detail.sourceUrl"
              :href="detail.sourceUrl"
              target="_blank"
              rel="noopener noreferrer"
              type="primary"
              :underline="false"
            >
              {{ detail.sourceUrl }}
              <el-icon class="ml-1"><Link /></el-icon>
            </el-link>
            <span v-else>-</span>
          </el-descriptions-item>
          <el-descriptions-item :label="$t('dataset.pages_dataset_components_detaildialog.type_3deb7456')">
            <el-tag v-if="detail.datasetType" :effect="isDark ? 'plain' : 'light'">{{
              detail.datasetType
            }}</el-tag>
            <span v-else>-</span>
          </el-descriptions-item>
          <el-descriptions-item :label="$t('dataset.pages_dataset_components_detaildialog.status_bae7d5be')">
            <el-tag
              v-if="detail.status"
              :type="
                detail.status === 'Ready' ? 'success' : detail.status === 'Failed' ? 'danger' : ''
              "
            >
              {{ detail.status }}
            </el-tag>
            <span v-else>-</span>
          </el-descriptions-item>
          <el-descriptions-item :label="$t('dataset.pages_dataset_components_detaildialog.workspace_4ca0a75c')">
            {{ detail.workspaceName || detail.workspace || '-' }}
          </el-descriptions-item>
          <el-descriptions-item :label="$t('dataset.pages_dataset_components_detaildialog.size_b7152342')">
            {{ detail.totalSizeStr || '-' }}
          </el-descriptions-item>
          <el-descriptions-item :label="$t('dataset.pages_dataset_components_detaildialog.creation_time_80b37acb')">
            {{
              detail.creationTime ? formatDisplayTime(detail.creationTime, 'YYYY-MM-DD HH:mm:ss') : '-'
            }}
          </el-descriptions-item>
          <el-descriptions-item :label="$t('dataset.pages_dataset_components_detaildialog.update_time_69bb8d72')">
            {{ detail.updateTime ? formatDisplayTime(detail.updateTime, 'YYYY-MM-DD HH:mm:ss') : '-' }}
          </el-descriptions-item>
          <el-descriptions-item :label="$t('dataset.pages_dataset_components_detaildialog.description_55f8ebc8')" :span="2">
            {{ detail.description || '-' }}
          </el-descriptions-item>
        </el-descriptions>

        <!-- File list -->
        <div class="flex items-center m-b-4 m-t-6">
          <div class="w-1 hx-16 bg-[var(--safe-primary)] mr-2 rounded-sm"></div>
          <span class="fs-subtitle font-medium">{{ $t('dataset.pages_dataset_components_detaildialog.files_6ce6c512') }}</span>
          <span class="text-gray-400 text-[12px] ml-2"
            >({{ detail.files?.length || 0 }} {{ $t('dataset.pages_dataset_components_detaildialog.files_a83e07b6') }}</span
          >
        </div>

        <el-table :data="detail.files" border max-height="400">
          <el-table-column prop="fileName" :label="$t('dataset.pages_dataset_components_detaildialog.file_name_2aabcfc2')" min-width="200" show-overflow-tooltip>
            <template #default="{ row }">
              {{ row.fileName }}
            </template>
          </el-table-column>
          <el-table-column prop="sizeStr" :label="$t('dataset.pages_dataset_components_detaildialog.size_b7152342')" width="120">
            <template #default="{ row }">
              {{ row.sizeStr || '-' }}
            </template>
          </el-table-column>
          <el-table-column :label="$t('dataset.pages_dataset_components_detaildialog.actions_c3cd636a')" width="100" align="center">
            <template #default="{ row }">
              <el-button
                type="primary"
                link
                size="small"
                @click="handlePreviewFile(row)"
                :loading="previewingFile === row.filePath"
              > {{ $t('dataset.pages_dataset_components_detaildialog.preview_f1fbb2b4') }} </el-button>
            </template>
          </el-table-column>
        </el-table>
      </template>
    </div>

    <template #footer>
      <div class="dialog-footer">
        <el-button @click="$emit('update:visible', false)">{{ $t('dataset.pages_dataset_components_detaildialog.close_bbfa773e') }}</el-button>
      </div>
    </template>
  </el-dialog>

  <!-- File preview dialog -->
  <el-dialog
    v-model="showPreviewDialog"
    :title="`Preview: ${previewFileName}`"
    width="85%"
    top="5vh"
    destroy-on-close
    :close-on-click-modal="false"
  >
    <div v-loading="loadingPreview" :element-loading-text="$loadingText">
      <el-scrollbar v-if="previewContent" max-height="75vh">
        <pre class="preview-content">{{ previewContent }}</pre>
      </el-scrollbar>
      <el-empty v-else :description="$t('dataset.pages_dataset_components_detaildialog.no_content_available_9c050102')" />
    </div>
    <template #footer>
      <div class="flex justify-between items-center">
        <el-text type="info" size="small">
          {{ previewContent ? `${previewContent.split('\n').length} lines` : '' }}
        </el-text>
        <el-button @click="showPreviewDialog = false">{{ $t('dataset.pages_dataset_components_detaildialog.close_bbfa773e') }}</el-button>
      </div>
    </template>
  </el-dialog>
</template>

<script lang="ts" setup>
import { formatDisplayTime } from '@/utils/displayTime'
import { uiText as localizeUiText } from '@/i18n/locale'

import { ref, watch } from 'vue'
import { ElMessage } from 'element-plus'
import { Link } from '@element-plus/icons-vue'
import { getDatasetDetail, previewDatasetFile } from '@/services/dataset'
import type { DatasetDetail, DatasetFile } from '@/services/dataset/type'
import dayjs from 'dayjs'
import { useDark } from '@vueuse/core'

const props = defineProps<{
  visible: boolean
  datasetId: string
}>()

defineEmits(['update:visible'])

const isDark = useDark()
const loading = ref(false)
const detail = ref<DatasetDetail | null>(null)
const showPreviewDialog = ref(false)
const loadingPreview = ref(false)
const previewContent = ref('')
const previewFileName = ref('')
const previewingFile = ref('')

const fetchDetail = async () => {
  if (!props.datasetId) return

  try {
    loading.value = true
    detail.value = await getDatasetDetail(props.datasetId)
  } catch (error) {
    console.error('Failed to fetch dataset detail:', error)
    ElMessage.error(localizeUiText("Failed to load dataset detail"))
  } finally {
    loading.value = false
  }
}

const formatContent = (content: string): string => {
  // Try to parse and format JSON
  try {
    const parsed = JSON.parse(content)
    return JSON.stringify(parsed, null, 2)
  } catch {
    // If not JSON, return original content
    return content
  }
}

const handlePreviewFile = async (file: DatasetFile) => {
  if (!props.datasetId || !file.filePath) return

  try {
    previewingFile.value = file.filePath
    loadingPreview.value = true
    showPreviewDialog.value = true

    const response = await previewDatasetFile(props.datasetId, file.filePath)

    // Extract fileName and content
    previewFileName.value = response.fileName || file.fileName
    previewContent.value = formatContent(response.content)
  } catch (error) {
    console.error('Failed to preview file:', error)
    ElMessage.error(localizeUiText("Failed to preview file"))
    showPreviewDialog.value = false
  } finally {
    loadingPreview.value = false
    previewingFile.value = ''
  }
}

watch(
  () => props.visible,
  (val) => {
    if (val) {
      fetchDetail()
    } else {
      detail.value = null
      previewContent.value = ''
      showPreviewDialog.value = false
    }
  },
)
</script>

<style scoped>
.preview-content {
  font-family: 'Monaco', 'Menlo', 'Ubuntu Mono', 'Consolas', 'Courier New', monospace;
  font-size: 14px;
  line-height: 1.6;
  white-space: pre-wrap;
  word-wrap: break-word;
  margin: 0;
  padding: 20px;
  background-color: var(--el-fill-color-light);
  border-radius: 6px;
  color: var(--el-text-color-primary);
  tab-size: 2;
  -moz-tab-size: 2;
}

/* JSON syntax highlighting effect (differentiated by color) */
:deep(.el-scrollbar__view) {
  min-height: 100px;
}
</style>
