<template>
  <GrafanaIframe
    path="/lens/grafana/d/training-workload/training-workload"
    :orgId="1"
    datasource=""
    varKey="var-workload_uid"
    :varValue="workloadUid"
    :time="defaultTime"
    theme="dark"
    kiosk
    refresh="30s"
    height="1050px"
    :cluster="cluster"
  />
</template>

<script setup lang="ts">
import { computed } from 'vue'
import GrafanaIframe from '@/components/Base/GrafanaIframe.vue'
import { calculateDefaultTime } from '@/utils'

const props = defineProps<{
  workloadUid?: string
  startTime?: string
  endTime?: string
  creationTime?: string
  cluster?: string
}>()

const defaultTime = computed<[Date, Date | 'now'] | null>(() =>
  calculateDefaultTime(props.startTime, props.endTime, props.creationTime),
)

const workloadUid = computed(() => props.workloadUid)
const cluster = computed(() => props.cluster)
</script>
