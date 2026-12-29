<template>
  <iframe
    :src="src"
    :style="`width: 100%; height: ${height}; border: 0`"
    loading="lazy"
    referrerpolicy="no-referrer"
    allow="fullscreen; clipboard-read; clipboard-write"
  />
</template>
<script setup lang="ts">
import { computed } from 'vue'
import { useDark } from '@vueuse/core'
import { buildGrafanaIframeUrl } from './grafanaIframeUrl'

const isDark = useDark()

const props = defineProps<{
  path: string
  orgId?: number | string
  datasource?: string
  /** Variable key */
  varKey?: string
  /** Variable value */
  varValue?: string
  /** Grafana template variables. Array values are emitted as repeated query parameters. */
  variables?: Record<string, string | string[]>
  time?: [Date, Date | 'now'] | null
  refresh?: string
  theme?: 'light' | 'dark'
  kiosk?: boolean
  height?: string
  cluster?: string
}>()

const src = computed(() => buildGrafanaIframeUrl(props, isDark.value))

const height = computed(() => props.height || '600px')
</script>
