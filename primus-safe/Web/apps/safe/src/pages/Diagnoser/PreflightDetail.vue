<template>
  <WorkloadHeader
    v-if="preflightDetail"
    :detail-data="preflightDetail"
    :hide-edit="true"
    @clone="addVisible = true"
    @delete="onDelete"
    @stop="onStop"
  />

  <el-tabs v-model="activeTab" class="mt-4">
    <el-tab-pane :label="$t('diagnoser.pages_diagnoser_preflightdetail.overview_0efc2e6b')" name="overview">
      <el-card class="mt-2 safe-card" shadow="never">
        <div class="flex items-center">
          <div class="w-1 hx-16 bg-[var(--safe-primary)] mr-2 rounded-sm"></div>
          <span class="fs-subtitle font-medium">{{ $t('diagnoser.pages_diagnoser_preflightdetail.configuration_0652e436') }}</span>
        </div>

        <el-descriptions
          v-if="preflightDetail"
          class="m-t-4"
          border
          :column="5"
          direction="vertical"
        >
          <el-descriptions-item :label="$t('diagnoser.pages_diagnoser_preflightdetail.image_0e762927')">{{ preflightDetail.image }}</el-descriptions-item>
        </el-descriptions>
        <el-descriptions
          v-if="preflightDetail"
          border
          :column="5"
          direction="vertical"
          class="no-margin-top"
        >
          <el-descriptions-item :label="$t('diagnoser.pages_diagnoser_preflightdetail.entrypoint_f089c46a')" :span="3">
            <div>
              <span v-if="!entryPointExpanded">
                {{ truncatedEntryPoint }}...
                <el-button type="text" @click="entryPointExpanded = true">{{ $t('diagnoser.pages_diagnoser_preflightdetail.view_more_6319b15f') }}</el-button>
              </span>
              <span v-else>
                <pre style="white-space: pre-wrap; word-break: break-word">{{
                  decodeFromBase64String(preflightDetail.entryPoint)
                }}</pre>
                <el-button type="text" @click="entryPointExpanded = false">{{ $t('diagnoser.pages_diagnoser_preflightdetail.collapse_9cf188d3') }}</el-button>
              </span>
            </div>
          </el-descriptions-item>
          <el-descriptions-item
            v-if="preflightDetail?.env && Object.keys(preflightDetail.env).length > 0"
            :label="$t('diagnoser.pages_diagnoser_preflightdetail.env_920f8f58')"
            :span="2"
          >
            <div>
              <template v-if="Object.keys(preflightDetail.env).length === 1">
                <div>{{ firstEnvKey }}: {{ firstEnvValue }}</div>
              </template>
              <template v-else>
                <template v-if="!envExpanded">
                  <div>{{ firstEnvKey }}: {{ firstEnvValue }}</div>
                  <el-button type="text" @click="envExpanded = true">{{ $t('diagnoser.pages_diagnoser_preflightdetail.view_more_6319b15f') }}</el-button>
                </template>
                <template v-else>
                  <div v-for="(value, key) in preflightDetail.env" :key="key">
                    {{ key }}: {{ value }}
                  </div>
                  <el-button type="text" @click="envExpanded = false">{{ $t('diagnoser.pages_diagnoser_preflightdetail.collapse_9cf188d3') }}</el-button>
                </template>
              </template>
            </div>
          </el-descriptions-item>
          <el-descriptions-item :label="$t('diagnoser.pages_diagnoser_preflightdetail.inputs_66b0c73b')" :span="5">
            {{ inputsText }}
          </el-descriptions-item>
          <el-descriptions-item :label="$t('diagnoser.pages_diagnoser_preflightdetail.outputs_e71003c6')" :span="5">{{
            (preflightDetail?.outputs || []).find((o: any) => o?.name === 'result')?.value ?? '-'
          }}</el-descriptions-item>
        </el-descriptions>
      </el-card>

      <el-card class="mt-6 safe-card" shadow="never">
        <div class="flex items-center">
          <div class="w-1 hx-16 bg-[var(--safe-primary)] mr-2 rounded-sm"></div>
          <span class="fs-subtitle font-medium">{{ $t('diagnoser.pages_diagnoser_preflightdetail.resource_7a104738') }}</span>
        </div>
        <div class="grid gap-3 mt-4 sm:grid-cols-2 lg:grid-cols-3">
          <StatCard label="CPU" :value="preflightDetail?.resource?.cpu ?? '-'" :icon="Cpu" />
          <StatCard label="GPU" :value="preflightDetail?.resource?.gpu ?? '-'" :icon="Monitor" />
          <StatCard :label="$t('diagnoser.pages_diagnoser_preflightdetail.memory_89c8a285')" :value="preflightDetail?.resource?.memory ?? '-'" :icon="Box" />
          <StatCard
            :label="$t('diagnoser.pages_diagnoser_preflightdetail.ephemeral_storage_666e7705')"
            :value="preflightDetail?.resource?.ephemeralStorage ?? '-'"
            :icon="Collection"
          />
        </div>
      </el-card>
    </el-tab-pane>
    <el-tab-pane :label="$t('diagnoser.pages_diagnoser_preflightdetail.pods_b3ade5b9')" name="pods">
      <WorkloadPodsTable
        :pods="workloadDetail?.pods"
        :workload-phase="workloadDetail?.phase"
        :refresh-loading="detailLoading"
        :show-ssh="false"
        :disable-ssh="!canWrite"
        @open-log="openLog"
        @refresh="refreshPods"
      />
    </el-tab-pane>
    <el-tab-pane :label="$t('diagnoser.pages_diagnoser_preflightdetail.logs_126dd3b7')" name="logs" lazy v-if="userStore.envs?.enableLog">
      <LogTerminal
        :wlid="workloadId"
        :dispatchCount="workloadDetail?.dispatchCount"
        :nodes="workloadDetail?.nodes"
        :isDownload="userStore.envs?.enableLogDownload"
      />
    </el-tab-pane>
    <el-tab-pane :label="$t('diagnoser.pages_diagnoser_preflightdetail.grafana_2fe5da1f')" name="Grafana" lazy>
      <WorkloadNodeGrafanaPanel
        :expected-workload-id="workloadId"
        :workload="workloadDetail"
        subject-label="基准测试任务"
        telemetry-description="展示所选基准测试节点的整机 HCU、CPU 与系统内存遥测，不代表当前测试独占资源；共享节点上的其他任务和未分配 HCU 也可能包含在内。"
      />
    </el-tab-pane>
  </el-tabs>
  <LogsDialog v-model:visible="logVisible" :wlid="workloadId" :podid="curPodId || ''" />
  <AddDialog
    v-model:visible="addVisible"
    :jobid="workloadId"
    action="Clone"
    @success="() => router.push('/preflight')"
  />
  <SshConfigDialog
    v-model:visible="sshVisible"
    :wlid="workloadId"
    :podid="curPodId || ''"
    :ssh-command="curSshCommand"
  />
</template>
<script lang="ts" setup>
import { onMounted, ref, computed } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { Cpu, Monitor, Collection, Box } from '@element-plus/icons-vue'
import LogsDialog from '@/components/Workload/LogsDialog.vue'
import SshConfigDialog from '@/components/Workload/SshConfigDialog.vue'
import AddDialog from './Components/AddDialog.vue'
import LogTerminal from '@/components/Workload/LogTerminal.vue'
import StatCard from '@/components/Base/StatCard.vue'
import WorkloadHeader from '@/components/Workload/WorkloadHeader.vue'
import WorkloadPodsTable from '@/components/Workload/WorkloadPodsTable.vue'
import WorkloadNodeGrafanaPanel from '@/components/Workload/WorkloadNodeGrafanaPanel.vue'
import { useUserStore } from '@/stores/user'
import { decodeFromBase64String } from '@/utils'
import { usePodActions } from '@/composables/usePodActions'
import { useWorkloadDetail } from '@/composables/useWorkloadDetail'
import { useWorkloadWriteGuard } from '@/composables/useWorkloadWriteGuard'
import { usePreflightDetailPolling } from '@/composables/usePreflightDetailPolling'

const route = useRoute()
const router = useRouter()
const userStore = useUserStore()

// Special handling: preflight uses a different API
const workloadId = computed(() => route.query.id as string)
const preflightDetail = ref<any>(null)

const {
  detailData: workloadDetail,
  getDetail: getWorkloadDetailData,
  onDelete,
  onStop,
} = useWorkloadDetail({
  redirectPath: '/preflight',
  autoFetch: false,
})

const { loading: detailLoading, refresh: refreshDetails } = usePreflightDetailPolling({
  workloadId,
  workloadDetail,
  getWorkloadDetail: getWorkloadDetailData,
  opsJobDetail: preflightDetail,
})

const { curPodId, curSshCommand, logVisible, sshVisible, openLog } = usePodActions()
const { canWrite } = useWorkloadWriteGuard()

const activeTab = ref('overview')
const addVisible = ref(false)

const refreshPods = async () => {
  await refreshDetails()
  activeTab.value = 'pods'
}
const entryPointExpanded = ref(false)
const envExpanded = ref(false)

const truncatedEntryPoint = computed(() => {
  if (!preflightDetail?.value.entryPoint) return ''
  return decodeFromBase64String(preflightDetail.value.entryPoint).slice(0, 50)
})

const firstEnvKey = computed(() => {
  if (!preflightDetail?.value.env) return ''
  return Object.keys(preflightDetail.value.env)[0] || ''
})
const firstEnvValue = computed(() => {
  if (!preflightDetail?.value.env) return ''
  const key = Object.keys(preflightDetail.value.env)[0]
  return key ? preflightDetail.value.env[key] : ''
})

type InputNV = { name?: string; value?: string }

const inputsText = computed(() => {
  const arr: InputNV[] = (preflightDetail.value?.inputs as InputNV[] | undefined) ?? []
  if (!arr.length) return '-'

  const nodeVals = arr
    .filter((i) => i?.name === 'node' && i?.value?.trim())
    .map((i) => i!.value!.trim())
  if (nodeVals.length) return `node: ${Array.from(new Set(nodeVals)).join(', ')}`

  const first = arr.find((i) => i?.name && i?.value?.trim())
  return first ? `${first.name}: ${first.value!.trim()}` : '-'
})

onMounted(() => {
  userStore.fetchEnvs()
})
</script>
<style scoped>
.pulse-scale {
  animation: pulse-scale 1.4s ease-in-out infinite;
}
@keyframes pulse-scale {
  0%,
  100% {
    transform: scale(1);
  }
  50% {
    transform: scale(1.2);
  }
}
.el-descriptions__body {
  background-color: none !important;
}
.no-margin-top {
  margin-top: -1px;
}
</style>
