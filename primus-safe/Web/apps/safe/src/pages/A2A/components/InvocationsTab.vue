<template>
  <el-card class="mt-4 safe-card" shadow="never">
    <el-table
      :height="'calc(100vh / var(--zoom) - 235px)'"
      :data="data"
      size="large"
      v-loading="loading"
    >
      <el-table-column prop="id" label="ID" width="80" fixed="left" />
      <el-table-column prop="traceId" :label="$t('a2a.pages_a2a_components_invocationstab.trace_id_976f74ba')" min-width="200" show-overflow-tooltip fixed="left" />
      <el-table-column prop="callerServiceName" :label="$t('a2a.pages_a2a_components_invocationstab.caller_3fda6d67')" min-width="120" show-overflow-tooltip />
      <el-table-column prop="callerUserName" :label="$t('a2a.pages_a2a_components_invocationstab.caller_user_7ccb533c')" min-width="160" show-overflow-tooltip />
      <el-table-column prop="targetServiceName" :label="$t('a2a.pages_a2a_components_invocationstab.target_61ad50a9')" min-width="120" show-overflow-tooltip />
      <el-table-column :label="$t('a2a.pages_a2a_components_invocationstab.status_bae7d5be')" width="110">
        <template #default="{ row }">
          <el-tag :type="row.status === 'success' ? 'success' : 'danger'" size="small">
            {{ row.status }}
          </el-tag>
        </template>
      </el-table-column>
      <el-table-column :label="$t('a2a.pages_a2a_components_invocationstab.latency_3e399725')" width="110" align="right">
        <template #default="{ row }">{{ row.latencyMs }}{{ $t('a2a.pages_a2a_components_invocationstab.ms_26cc3217') }}</template>
      </el-table-column>
      <el-table-column :label="$t('a2a.pages_a2a_components_invocationstab.req_size_29bd489e')" width="110" align="right">
        <template #default="{ row }">{{ formatBytes(row.requestSizeBytes) }}</template>
      </el-table-column>
      <el-table-column :label="$t('a2a.pages_a2a_components_invocationstab.resp_size_259d5cc4')" width="110" align="right">
        <template #default="{ row }">{{ formatBytes(row.responseSizeBytes) }}</template>
      </el-table-column>
    </el-table>

    <el-pagination
      class="mt-4"
      :current-page="page"
      :page-size="pageSize"
      :total="total"
      @current-change="$emit('pageChange', $event)"
      @size-change="$emit('sizeChange', $event)"
      layout="total, sizes, prev, pager, next"
      :page-sizes="[10, 20, 50, 100]"
    />
  </el-card>
</template>

<script lang="ts" setup>
import { formatBytes } from '@/utils'
import type { A2ACallLog } from '@/services'

defineProps<{
  data: A2ACallLog[]
  loading: boolean
  total: number
  page: number
  pageSize: number
}>()

defineEmits<{
  pageChange: [page: number]
  sizeChange: [size: number]
}>()
</script>
