<template>
  <div class="video-playground-page">
    <div class="page-header">
      <el-button text :icon="ArrowLeft" @click="router.push('/model-square')">
        {{ t('返回模型广场', 'Back to Model Square') }}
      </el-button>
      <div class="title-row">
        <div>
          <h2>{{ t('视频生成试验场', 'Video Generation Playground') }}</h2>
          <p>
            {{
              t(
                '通过已关联的 MiniMax-H3 / SGLang 推理服务生成视频。',
                'Generate videos through an associated MiniMax-H3 / SGLang inference service.',
              )
            }}
          </p>
        </div>
        <div class="service-tags">
          <el-tag effect="plain">{{ modelName || modelId }}</el-tag>
          <el-tag type="success" effect="plain">{{ serviceId }}</el-tag>
        </div>
      </div>
    </div>

    <el-alert
      v-if="!serviceId || !modelId"
      type="error"
      :closable="false"
      show-icon
      :title="
        t(
          '缺少模型或推理服务参数，请从模型广场的“视频生成”按钮进入。',
          'Model or inference service is missing. Open this page from the Video Generation button in Model Square.',
        )
      "
      class="mb-4"
    />

    <div class="content-grid">
      <el-card shadow="never" class="config-card">
        <template #header>
          <div class="card-title">
            <span>{{ t('生成配置', 'Generation Configuration') }}</span>
            <el-tag type="info" effect="plain">{{ $t('videoplayground_vue.pages_videoplayground.short_edge_768_4a1cb3a5') }}</el-tag>
          </div>
        </template>

        <el-form label-position="top">
          <el-form-item :label="t('生成方式', 'Task')" required>
            <el-radio-group v-model="form.task" @change="handleTaskChange">
              <el-radio-button value="t2va">{{
                t('文本生成视频', 'Text to Video')
              }}</el-radio-button>
              <el-radio-button value="fl2va">{{
                t('首尾帧生成视频', 'Keyframes to Video')
              }}</el-radio-button>
              <el-radio-button value="ref2va">{{
                t('参考素材生成视频', 'References to Video')
              }}</el-radio-button>
            </el-radio-group>
            <div class="field-help">{{ taskDescription }}</div>
          </el-form-item>

          <el-form-item :label="t('提示词', 'Prompt')" required>
            <el-input
              v-model="form.prompt"
              type="textarea"
              :rows="5"
              maxlength="2000"
              show-word-limit
              :placeholder="
                t(
                  '描述希望生成的视频内容、镜头、风格和画面细节',
                  'Describe the scene, camera movement, style and visual details',
                )
              "
            />
          </el-form-item>

          <div class="form-grid">
            <el-form-item :label="t('画面比例', 'Aspect Ratio')" required>
              <el-select v-model="form.target.aspectRatio" class="w-full">
                <el-option v-for="ratio in ratios" :key="ratio" :label="ratio" :value="ratio" />
              </el-select>
            </el-form-item>
            <el-form-item :label="t('视频时长（秒）', 'Duration (seconds)')" required>
              <el-input-number v-model="form.target.durationSeconds" :min="4" :max="15" :step="1" />
              <div class="field-help">
                {{ t('允许范围：4–15 秒', 'Allowed range: 4–15 seconds') }}
              </div>
            </el-form-item>
            <el-form-item :label="t('随机种子', 'Seed')">
              <el-input-number
                v-model="form.seed"
                :min="0"
                :max="2147483647"
                controls-position="right"
              />
              <div class="field-help">
                {{ t('可选；相同参数和种子便于复现', 'Optional; helps reproduce a result') }}
              </div>
            </el-form-item>
          </div>

          <div v-if="form.task === 'fl2va'" class="condition-panel">
            <h3>{{ t('关键帧', 'Keyframes') }}</h3>
            <el-form-item :label="t('首帧 URI', 'First-frame URI')" required>
              <el-input v-model="firstFrameURI" placeholder="/path/to/first.png or s3://..." />
            </el-form-item>
            <el-form-item :label="t('尾帧 URI（可选）', 'Last-frame URI (optional)')">
              <el-input v-model="lastFrameURI" placeholder="/path/to/last.png or s3://..." />
            </el-form-item>
            <div class="field-help">
              {{
                t(
                  'URI 必须能被推理服务容器访问；首帧 frameIndex=0，尾帧 frameIndex=-1。',
                  'The inference container must be able to access each URI; frameIndex is 0 for first and -1 for last.',
                )
              }}
            </div>
          </div>

          <div v-if="form.task === 'ref2va'" class="condition-panel">
            <div class="condition-title-row">
              <h3>{{ t('参考素材', 'Reference Media') }}</h3>
              <el-button size="small" :icon="Plus" @click="addReference">
                {{ t('添加素材', 'Add Reference') }}
              </el-button>
            </div>
            <div v-for="(item, index) in references" :key="index" class="reference-row">
              <el-select v-model="item.type" class="reference-type">
                <el-option :label="t('图片', 'Image')" value="image" />
                <el-option :label="t('视频', 'Video')" value="video" />
                <el-option :label="t('带音频视频', 'Video with Audio')" value="video_audio" />
                <el-option :label="t('音频', 'Audio')" value="audio" />
              </el-select>
              <el-input v-model="item.uri" placeholder="/path/to/reference or s3://..." />
              <el-button
                circle
                plain
                type="danger"
                :icon="Delete"
                :disabled="references.length === 1"
                @click="removeReference(index)"
              />
            </div>
            <div class="field-help">
              {{
                t(
                  '至少需要一个图片或视频参考；素材 URI 必须能被推理服务容器访问。',
                  'At least one image or video reference is required, and each URI must be accessible to the inference container.',
                )
              }}
            </div>
          </div>

          <div class="submit-row">
            <el-button
              type="primary"
              size="large"
              :icon="VideoPlay"
              :loading="submitting"
              :disabled="!serviceId || !modelId || isGenerating"
              @click="submitGeneration"
            >
              {{
                isGenerating
                  ? t('任务生成中', 'Generation in progress')
                  : t('开始生成', 'Generate Video')
              }}
            </el-button>
          </div>
        </el-form>
      </el-card>

      <el-card shadow="never" class="result-card">
        <template #header>
          <div class="card-title">
            <span>{{ t('生成结果', 'Generation Result') }}</span>
            <el-button
              v-if="generation?.id"
              text
              :icon="Refresh"
              :loading="polling"
              @click="refreshStatus"
            >
              {{ t('刷新状态', 'Refresh Status') }}
            </el-button>
          </div>
        </template>

        <el-empty
          v-if="!generation"
          :description="
            t(
              '提交任务后，可在这里查看进度、错误和生成的视频。',
              'Submit a task to view its progress, errors and generated video here.',
            )
          "
        />

        <template v-else>
          <el-descriptions :column="1" border>
            <el-descriptions-item :label="t('任务 ID', 'Task ID')">{{
              generation.id
            }}</el-descriptions-item>
            <el-descriptions-item :label="t('状态', 'Status')">
              <el-tag :type="statusTagType">{{ statusLabel }}</el-tag>
            </el-descriptions-item>
            <el-descriptions-item v-if="generation.size" :label="t('输出尺寸', 'Output Size')">
              {{ generation.size }}
            </el-descriptions-item>
            <el-descriptions-item
              v-if="generation.seconds"
              :label="t('实际时长', 'Actual Duration')"
            >
              {{ generation.seconds }}{{ $t('videoplayground_vue.pages_videoplayground.s_a0f1490a') }} </el-descriptions-item>
            <el-descriptions-item
              v-if="generation.inference_time_s != null"
              :label="t('推理耗时', 'Inference Time')"
            >
              {{ generation.inference_time_s }}{{ $t('videoplayground_vue.pages_videoplayground.s_a0f1490a') }} </el-descriptions-item>
          </el-descriptions>

          <div class="progress-block">
            <el-progress
              :percentage="progressPercentage"
              :status="isFailed ? 'exception' : isCompleted ? 'success' : undefined"
            />
            <p v-if="isGenerating" class="field-help">
              {{
                t(
                  '页面每 3 秒自动查询一次任务状态，请保持推理服务运行。',
                  'The page polls every 3 seconds. Keep the inference service running.',
                )
              }}
            </p>
          </div>

          <el-alert
            v-if="generationError"
            type="error"
            :closable="false"
            show-icon
            :title="generationError"
            class="mt-4"
          />

          <div v-if="isCompleted" class="video-result">
            <el-button v-if="!videoURL" :loading="loadingVideo" @click="loadVideoContent">
              {{ t('加载生成视频', 'Load Generated Video') }}
            </el-button>
            <template v-else>
              <video :src="videoURL" controls preload="metadata" />
              <el-button type="primary" plain :icon="Download" @click="downloadVideo">
                {{ t('下载 MP4', 'Download MP4') }}
              </el-button>
            </template>
          </div>
        </template>
      </el-card>
    </div>

    <el-card shadow="never" class="recent-card">
      <template #header>
        <div class="card-title">
          <div>
            <span>{{ t('最近的视频任务', 'Recent Video Jobs') }}</span>
            <div class="field-help">
              {{
                t(
                  '任务由当前推理服务保存；离开页面后可从这里恢复查看。',
                  'Jobs are retained by the selected inference service and can be restored here after leaving the page.',
                )
              }}
            </div>
          </div>
          <el-button text :icon="Refresh" :loading="loadingRecent" @click="refreshRecentVideos()">
            {{ t('刷新列表', 'Refresh List') }}
          </el-button>
        </div>
      </template>

      <el-table
        v-loading="loadingRecent"
        :data="recentVideos"
        :empty-text="t('当前服务暂无视频任务', 'No video jobs found for this service')"
      >
        <el-table-column :label="t('创建时间', 'Created At')" width="190">
          <template #default="{ row }">{{ formatCreatedAt(row.created_at) }}</template>
        </el-table-column>
        <el-table-column :label="t('任务 ID', 'Task ID')" min-width="320">
          <template #default="{ row }">
            <span class="task-id">{{ row.id }}</span>
          </template>
        </el-table-column>
        <el-table-column :label="t('状态', 'Status')" width="120">
          <template #default="{ row }">
            <el-tag :type="videoStatusTagType(row.status)">{{ videoStatusLabel(row.status) }}</el-tag>
          </template>
        </el-table-column>
        <el-table-column :label="t('输出', 'Output')" min-width="150">
          <template #default="{ row }">
            {{ row.size || '-' }}<span v-if="row.seconds"> / {{ row.seconds }}{{ $t('videoplayground_vue.pages_videoplayground.s_a0f1490a') }}</span>
          </template>
        </el-table-column>
        <el-table-column :label="t('操作', 'Action')" width="110" fixed="right">
          <template #default="{ row }">
            <el-button link type="primary" @click="selectVideo(row)">
              {{ t('查看', 'View') }}
            </el-button>
          </template>
        </el-table-column>
      </el-table>
    </el-card>
  </div>
</template>

<script setup lang="ts">import { uiText as localizeUiText } from '@/i18n/locale'

import { computed, onBeforeUnmount, onMounted, reactive, ref } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { ElMessage } from 'element-plus'
import { ArrowLeft, Delete, Download, Plus, Refresh, VideoPlay } from '@element-plus/icons-vue'
import { safeLocale } from '@/i18n/locale'
import {
  createVideo,
  getVideo,
  getVideoContent,
  listVideos,
  type CreateVideoRequest,
  type VideoCondition,
  type VideoGeneration,
  type VideoTask,
} from '@/services/playground'

const route = useRoute()
const router = useRouter()

const queryValue = (value: unknown) =>
  Array.isArray(value) ? String(value[0] || '') : String(value || '')
const modelId = queryValue(route.query.modelId)
const serviceId = queryValue(route.query.serviceId)
const modelName = queryValue(route.query.modelName)
const initialVideoId = queryValue(route.query.videoId)
const t = (zh: string, en: string) => (safeLocale.value === 'zh-CN' ? zh : en)

const ratios = ['auto', '21:9', '16:9', '4:3', '1:1', '3:4', '9:16'] as const
const form = reactive<CreateVideoRequest>({
  serviceId,
  modelId,
  prompt: '',
  task: 't2va',
  conditions: [],
  target: {
    shortEdge: 768,
    aspectRatio: '16:9',
    durationSeconds: 5,
  },
  seed: undefined,
})

const firstFrameURI = ref('')
const lastFrameURI = ref('')
const references = ref<Array<{ type: VideoCondition['type']; uri: string }>>([
  { type: 'image', uri: '' },
])
const generation = ref<VideoGeneration | null>(null)
const submitting = ref(false)
const polling = ref(false)
const loadingVideo = ref(false)
const videoURL = ref('')
const recentVideos = ref<VideoGeneration[]>([])
const loadingRecent = ref(false)
let pollTimer: number | undefined

const normalizedStatus = computed(() => String(generation.value?.status || '').toLowerCase())
const isCompleted = computed(() =>
  ['completed', 'succeeded', 'success'].includes(normalizedStatus.value),
)
const isFailed = computed(() =>
  ['failed', 'cancelled', 'canceled', 'deleted'].includes(normalizedStatus.value),
)
const isGenerating = computed(
  () => Boolean(generation.value) && !isCompleted.value && !isFailed.value,
)
const progressPercentage = computed(() => {
  if (isCompleted.value) return 100
  const raw = Number(generation.value?.progress ?? 0)
  return Math.max(0, Math.min(100, Number.isFinite(raw) ? raw : 0))
})
const generationError = computed(() => {
  const error = generation.value?.error
  if (!error) return ''
  return typeof error === 'string' ? error : error.message || JSON.stringify(error)
})
const statusTagType = computed(() => {
  if (isCompleted.value) return 'success'
  if (isFailed.value) return 'danger'
  return 'warning'
})
const statusLabel = computed(() => {
  const status = generation.value?.status || '-'
  const labels: Record<string, string> = {
    queued: '排队中',
    pending: '等待中',
    running: '运行中',
    processing: '生成中',
    completed: '已完成',
    succeeded: '已完成',
    failed: '失败',
    cancelled: '已取消',
  }
  return safeLocale.value === 'zh-CN' ? labels[normalizedStatus.value] || status : status
})
const taskDescription = computed(() => {
  const descriptions: Record<VideoTask, [string, string]> = {
    t2va: ['仅使用文本提示词生成视频。', 'Generate a video from the text prompt only.'],
    fl2va: [
      '使用首帧和可选尾帧约束视频内容。',
      'Use a first frame and optional last frame to guide the video.',
    ],
    ref2va: [
      '使用图片、视频或音频作为参考素材。',
      'Use images, videos or audio as reference media.',
    ],
  }
  const [zh, en] = descriptions[form.task]
  return t(zh, en)
})

function handleTaskChange() {
  // Changing the next request must not hide or stop the job currently being observed.
}

function addReference() {
  references.value.push({ type: 'image', uri: '' })
}

function removeReference(index: number) {
  if (references.value.length > 1) references.value.splice(index, 1)
}

function buildConditions(): VideoCondition[] {
  if (form.task === 't2va') return []
  if (form.task === 'fl2va') {
    const conditions: VideoCondition[] = []
    if (firstFrameURI.value.trim()) {
      conditions.push({
        type: 'image',
        uri: firstFrameURI.value.trim(),
        role: 'keyframe',
        frameIndex: 0,
      })
    }
    if (lastFrameURI.value.trim()) {
      conditions.push({
        type: 'image',
        uri: lastFrameURI.value.trim(),
        role: 'keyframe',
        frameIndex: -1,
      })
    }
    return conditions
  }
  return references.value
    .filter((item) => item.uri.trim())
    .map((item) => ({ type: item.type, uri: item.uri.trim(), role: 'reference' }))
}

function validateForm(conditions: VideoCondition[]) {
  if (!serviceId || !modelId)
    return t('缺少模型或推理服务参数。', 'Model or inference service is missing.')
  if (!form.prompt.trim()) return t('请输入提示词。', 'Please enter a prompt.')
  if (form.task === 'fl2va' && !firstFrameURI.value.trim()) {
    return t('首尾帧模式必须填写首帧 URI。', 'Keyframe mode requires a first-frame URI.')
  }
  if (form.task === 'ref2va') {
    if (!conditions.length) return t('请至少添加一个参考素材。', 'Add at least one reference.')
    if (!conditions.some((item) => ['image', 'video', 'video_audio'].includes(item.type))) {
      return t(
        '参考素材中至少要有一张图片或一个视频。',
        'At least one image or video reference is required.',
      )
    }
  }
  return ''
}

async function submitGeneration() {
  const conditions = buildConditions()
  const validationError = validateForm(conditions)
  if (validationError) {
    ElMessage.warning(validationError)
    return
  }

  submitting.value = true
  stopPolling()
  releaseVideoURL()
  try {
    const payload: CreateVideoRequest = {
      ...form,
      prompt: form.prompt.trim(),
      conditions,
      seed: form.seed == null ? undefined : Number(form.seed),
    }
    const result = (await createVideo(payload)) as unknown as VideoGeneration
    if (!result?.id)
      throw new Error(t('服务未返回视频任务 ID。', 'The service did not return a video task ID.'))
    await setActiveVideo(result)
    upsertRecentVideo(result)
    ElMessage.success(t(localizeUiText("视频任务已提交。"), localizeUiText("Video generation task submitted.")))
    if (isCompleted.value) await loadVideoContent()
    else if (!isFailed.value) schedulePoll()
  } catch (error) {
    ElMessage.error(
      error instanceof Error
        ? error.message
        : t(localizeUiText("视频任务提交失败。"), localizeUiText("Failed to submit video task.")),
    )
  } finally {
    submitting.value = false
  }
}

function schedulePoll(delay = 3000) {
  stopPolling()
  pollTimer = window.setTimeout(refreshStatus, delay)
}

function stopPolling() {
  if (pollTimer !== undefined) window.clearTimeout(pollTimer)
  pollTimer = undefined
}

async function refreshStatus() {
  if (!generation.value?.id) return
  polling.value = true
  try {
    generation.value = (await getVideo(
      generation.value.id,
      serviceId,
      modelId,
    )) as unknown as VideoGeneration
    upsertRecentVideo(generation.value)
    if (isCompleted.value) await loadVideoContent()
    else if (!isFailed.value) schedulePoll()
  } catch (error) {
    ElMessage.error(
      error instanceof Error
        ? error.message
        : t(localizeUiText("查询任务状态失败。"), localizeUiText("Failed to query task status.")),
    )
  } finally {
    polling.value = false
  }
}

function normalizeVideoStatus(status: unknown) {
  return String(status || '').toLowerCase()
}

function videoStatusLabel(status: unknown) {
  const normalized = normalizeVideoStatus(status)
  const labels: Record<string, string> = {
    queued: '排队中',
    pending: '等待中',
    running: '运行中',
    processing: '生成中',
    completed: '已完成',
    succeeded: '已完成',
    success: '已完成',
    failed: '失败',
    cancelled: '已取消',
    canceled: '已取消',
    deleted: '已删除',
  }
  return safeLocale.value === 'zh-CN' ? labels[normalized] || String(status || '-') : String(status || '-')
}

function videoStatusTagType(status: unknown): '' | 'success' | 'warning' | 'danger' | 'info' {
  const normalized = normalizeVideoStatus(status)
  if (['completed', 'succeeded', 'success'].includes(normalized)) return 'success'
  if (['failed', 'cancelled', 'canceled', 'deleted'].includes(normalized)) return 'danger'
  if (['queued', 'pending', 'running', 'processing'].includes(normalized)) return 'warning'
  return 'info'
}

function formatCreatedAt(value: unknown) {
  const timestamp = Number(value)
  if (!Number.isFinite(timestamp) || timestamp <= 0) return '-'
  return new Date(timestamp * 1000).toLocaleString('zh-CN', { timeZone: 'Asia/Shanghai', hour12: false })
}

function upsertRecentVideo(item: VideoGeneration) {
  const next = recentVideos.value.filter((video) => video.id !== item.id)
  next.push(item)
  recentVideos.value = next.sort((a, b) => Number(b.created_at || 0) - Number(a.created_at || 0))
}

async function updateVideoQuery(videoId: string) {
  await router.replace({
    query: {
      ...route.query,
      videoId,
    },
  })
}

async function setActiveVideo(item: VideoGeneration) {
  stopPolling()
  releaseVideoURL()
  generation.value = item
  await updateVideoQuery(item.id)
}

async function selectVideo(item: VideoGeneration) {
  await setActiveVideo(item)
  await refreshStatus()
}

async function refreshRecentVideos(showError = true) {
  if (!serviceId || !modelId) return
  loadingRecent.value = true
  try {
    const result = (await listVideos(serviceId, modelId)) as unknown as {
      data?: VideoGeneration[]
    }
    recentVideos.value = [...(result?.data || [])].sort(
      (a, b) => Number(b.created_at || 0) - Number(a.created_at || 0),
    )
  } catch (error) {
    if (showError) {
      ElMessage.error(
        error instanceof Error
          ? error.message
          : t(localizeUiText("加载最近任务失败。"), localizeUiText("Failed to load recent video jobs.")),
      )
    }
  } finally {
    loadingRecent.value = false
  }
}

async function restoreInitialVideo() {
  if (!initialVideoId || !serviceId || !modelId) return
  try {
    const item = (await getVideo(initialVideoId, serviceId, modelId)) as unknown as VideoGeneration
    await setActiveVideo(item)
    upsertRecentVideo(item)
    if (isCompleted.value) await loadVideoContent()
    else if (!isFailed.value) schedulePoll()
  } catch (error) {
    ElMessage.error(
      error instanceof Error
        ? error.message
        : t(localizeUiText("恢复视频任务失败。"), localizeUiText("Failed to restore the video job.")),
    )
  }
}

async function loadVideoContent() {
  if (!generation.value?.id || videoURL.value || loadingVideo.value) return
  loadingVideo.value = true
  try {
    const blob = (await getVideoContent(generation.value.id, serviceId, modelId)) as unknown as Blob
    if (!(blob instanceof Blob))
      throw new Error(t('返回内容不是有效的视频文件。', 'The response is not a valid video file.'))
    releaseVideoURL()
    videoURL.value = URL.createObjectURL(blob)
  } catch (error) {
    ElMessage.error(
      error instanceof Error ? error.message : t(localizeUiText("加载视频失败。"), localizeUiText("Failed to load video.")),
    )
  } finally {
    loadingVideo.value = false
  }
}

function downloadVideo() {
  if (!videoURL.value || !generation.value?.id) return
  const anchor = document.createElement('a')
  anchor.href = videoURL.value
  anchor.download = `${generation.value.id}.mp4`
  anchor.click()
}

function releaseVideoURL() {
  if (videoURL.value) URL.revokeObjectURL(videoURL.value)
  videoURL.value = ''
}

onMounted(async () => {
  await refreshRecentVideos(false)
  await restoreInitialVideo()
})

onBeforeUnmount(() => {
  stopPolling()
  releaseVideoURL()
})
</script>

<style scoped lang="scss">
.video-playground-page {
  padding: 4px 0 32px;
}

.page-header {
  margin-bottom: 18px;

  .title-row {
    display: flex;
    align-items: flex-start;
    justify-content: space-between;
    gap: 20px;
    margin-top: 8px;
  }

  h2 {
    margin: 0;
    font-size: 24px;
  }

  p {
    margin: 8px 0 0;
    color: var(--el-text-color-secondary);
  }
}

.service-tags,
.card-title,
.condition-title-row,
.reference-row {
  display: flex;
  align-items: center;
  gap: 10px;
}

.service-tags {
  flex-wrap: wrap;
  justify-content: flex-end;
}

.content-grid {
  display: grid;
  grid-template-columns: minmax(520px, 1.15fr) minmax(360px, 0.85fr);
  gap: 18px;
  align-items: start;
}

.recent-card {
  margin-top: 18px;
}

.task-id {
  font-family: var(--el-font-family-monospace, monospace);
  overflow-wrap: anywhere;
}

.card-title {
  justify-content: space-between;
  font-size: 16px;
  font-weight: 600;
}

.form-grid {
  display: grid;
  grid-template-columns: repeat(3, minmax(0, 1fr));
  gap: 14px;
}

.w-full {
  width: 100%;
}

.field-help {
  width: 100%;
  margin-top: 6px;
  color: var(--el-text-color-secondary);
  font-size: 12px;
  line-height: 1.5;
}

.condition-panel {
  margin: 8px 0 20px;
  padding: 16px;
  border: 1px solid var(--el-border-color-light);
  border-radius: 10px;
  background: var(--el-fill-color-lighter);

  h3 {
    margin: 0 0 14px;
    font-size: 15px;
  }
}

.condition-title-row {
  justify-content: space-between;
  margin-bottom: 12px;

  h3 {
    margin: 0;
  }
}

.reference-row {
  margin-bottom: 10px;
}

.reference-type {
  width: 150px;
  flex: 0 0 150px;
}

.submit-row {
  display: flex;
  justify-content: flex-end;
  margin-top: 12px;
}

.progress-block,
.video-result {
  margin-top: 18px;
}

.video-result {
  display: flex;
  flex-direction: column;
  align-items: flex-start;
  gap: 12px;

  video {
    width: 100%;
    max-height: 560px;
    border-radius: 10px;
    background: #000;
  }
}

.mb-4 {
  margin-bottom: 16px;
}

.mt-4 {
  margin-top: 16px;
}

@media (max-width: 1100px) {
  .content-grid {
    grid-template-columns: 1fr;
  }
}

@media (max-width: 720px) {
  .page-header .title-row,
  .reference-row {
    align-items: stretch;
    flex-direction: column;
  }

  .service-tags {
    justify-content: flex-start;
  }

  .form-grid {
    grid-template-columns: 1fr;
  }

  .reference-type {
    width: 100%;
  }
}
</style>
