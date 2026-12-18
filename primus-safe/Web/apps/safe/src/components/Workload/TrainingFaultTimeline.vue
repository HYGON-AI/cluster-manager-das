<template>
  <section class="fault-timeline" :aria-label="$t('native_zh.100505d984')">
    <header class="fault-timeline__header">
      <div class="flex flex-wrap items-center gap-2">
        <span class="fault-timeline__title">{{ $t('native_zh.100505d984') }}</span>
        <el-tag type="danger" effect="dark" size="small">{{ entries.length }} {{ $t('native_zh.29cfe382ad') }}</el-tag>
        <el-tag v-if="currentSession" type="info" size="small"> {{ $t('common.components_workload_trainingfaulttimeline.dispatch_840e1b36') }} {{ currentSession.dispatch }} · {{ currentSession.phase }} ·
          {{ currentSession.observedPods }}/{{ currentSession.expectedPods }} {{ $t('common.components_workload_trainingfaulttimeline.pods_b3ade5b9') }} </el-tag>
      </div>
      <div class="flex flex-wrap items-center gap-2">
        <el-tooltip
          v-for="source in unavailableSources"
          :key="source.name"
          :content="source.message"
          placement="top"
        >
          <el-tag type="warning" size="small">{{ source.label }}{{ $t('native_zh.beff4a1cd1') }}</el-tag>
        </el-tooltip>
        <span class="fault-timeline__updated">{{ $t('native_zh.1e1ed72b9a') }} {{ formatTime(diagnosis.generatedAt) }}</span>
      </div>
    </header>

    <el-alert
      v-if="currentSession?.lastSourceError"
      class="fault-timeline__source-error"
      type="error"
      :closable="false"
      show-icon
      :title="$t('native_zh.a69246b796')"
      :description="currentSession.lastSourceError"
    />

    <div class="fault-timeline__body">
      <article v-for="entry in entries" :key="entry.id" class="fault-entry">
        <div class="fault-entry__rail">
          <span class="fault-entry__dot" :class="`is-${entry.severity.toLowerCase()}`"></span>
          <span class="fault-entry__line"></span>
        </div>

        <div class="fault-entry__content">
          <div class="fault-entry__summary">
            <div class="flex flex-wrap items-center gap-2">
              <el-tag :type="severityTag(entry.severity)" effect="dark" size="small">
                {{ entry.severity }}
              </el-tag>
              <strong>{{ entry.title }}</strong>
              <el-tag v-if="entry.dispatch" size="small">{{ $t('common.components_workload_trainingfaulttimeline.dispatch_840e1b36') }} {{ entry.dispatch }}</el-tag>
              <el-tag v-if="entry.pod" type="info" size="small">{{ $t('common.components_workload_trainingfaulttimeline.pod_eb8e24a7') }} {{ entry.pod }}</el-tag>
              <el-tag v-if="entry.node" type="info" size="small">{{ $t('native_zh.e840cd6f1e') }} {{ entry.node }}</el-tag>
              <el-tag v-if="entry.rank !== undefined" type="info" size="small"
                >{{ $t('common.components_workload_trainingfaulttimeline.rank_9f0d6627') }} {{ entry.rank }}</el-tag
              >
            </div>
            <time>{{ formatTime(entry.time) }}</time>
          </div>

          <div class="fault-entry__evidence">
            <div v-if="entry.training" class="evidence-card evidence-card--training">
              <div class="evidence-card__label">{{ $t('native_zh.2d2879dc0b') }}</div>
              <div class="evidence-card__message" :title="formatDiagnosticText(entry.training.message)">
                {{ formatDiagnosticText(entry.training.message) }}
              </div>
              <div class="evidence-card__meta"> {{ $t('native_zh.ed904c685a') }} {{ entry.training.rule }} · {{ entry.training.occurrences }} {{ $t('native_zh.0879ded7e9') }} {{ entry.training.role || '未知角色' }}
              </div>
            </div>

            <div v-if="entry.nodeFault" class="evidence-card evidence-card--node">
              <div class="evidence-card__label">{{ $t('common.components_workload_trainingfaulttimeline.node_agent_f647a62f') }}</div>
              <div class="evidence-card__message" :title="formatDiagnosticText(entry.nodeFault.message)">
                {{ formatDiagnosticText(entry.nodeFault.message) }}
              </div>
              <div class="evidence-card__meta"> {{ $t('common.components_workload_trainingfaulttimeline.monitor_9796809f') }} {{ entry.nodeFault.monitorId || '-' }} ·
                {{ entry.nodeFault.open ? $uiText("仍未恢复") : $uiText("已恢复") }}
              </div>
            </div>

            <div v-if="entry.operator" class="evidence-card evidence-card--operator">
              <div class="evidence-card__label">{{ $t('common.components_workload_trainingfaulttimeline.training_operator_c67ee7ec') }}</div>
              <div class="evidence-card__message" :title="formatDiagnosticText(entry.operator.message)">
                {{ formatDiagnosticText(entry.operator.message) }}
              </div>
              <div class="evidence-card__meta">
                {{ entry.operator.type }} · {{ entry.operator.reason }}
              </div>
            </div>
          </div>

          <div
            v-if="entry.executedActions.length || entry.suggestedActions.length"
            class="fault-entry__actions"
          >
            <span v-if="entry.executedActions.length">
              <b>{{ $t('native_zh.2c0d64dcab') }}</b>{{ entry.executedActions.join('；') }}
            </span>
            <span v-if="entry.suggestedActions.length">
              <b>{{ $t('native_zh.025837508a') }}</b>{{ entry.suggestedActions.join('；') }}
            </span>
          </div>

          <el-button
            v-if="entry.training"
            class="fault-entry__raw"
            type="primary"
            link
            size="small"
            @click="$emit('locate-log', entry.training)"
          > {{ $t('native_zh.f5d9b380e2') }} </el-button>
        </div>
      </article>
    </div>
  </section>
</template>

<script lang="ts" setup>
import { formatDiagnosticText } from '@/utils/displayTime'

import { computed } from 'vue'
import type { TrainingAnalysisEvent, TrainingDiagnosisResponse } from '@/services/workload/type'
import { buildTrainingFaultTimeline } from './trainingFaultTimeline'

const props = defineProps<{ diagnosis: TrainingDiagnosisResponse }>()
defineEmits<{ 'locate-log': [event: TrainingAnalysisEvent] }>()

const SHANGHAI_TIME = new Intl.DateTimeFormat('zh-CN', {
  timeZone: 'Asia/Shanghai',
  year: 'numeric',
  month: '2-digit',
  day: '2-digit',
  hour: '2-digit',
  minute: '2-digit',
  second: '2-digit',
  hour12: false,
})

const currentSession = computed(() => props.diagnosis.sessions[0])

const unavailableSources = computed(() => {
  const labels: Record<string, string> = {
    trainingAnalysis: '日志解析',
    nodeAgent: 'node-agent',
    trainingOperator: 'Training Operator',
  }
  return Object.entries(props.diagnosis.sources)
    .filter(([, source]) => !source.available)
    .map(([name, source]) => ({
      name,
      label: labels[name] ?? name,
      message: source.message || '数据源不可用',
    }))
})

const entries = computed(() => buildTrainingFaultTimeline(props.diagnosis))

const formatTime = (value: string) => {
  const parsed = new Date(value)
  return Number.isNaN(parsed.getTime()) ? value || '-' : `${SHANGHAI_TIME.format(parsed)} UTC+08:00`
}

const severityTag = (severity: string) => {
  if (severity === 'Critical' || severity === 'Error') return 'danger'
  if (severity === 'Warning') return 'warning'
  return 'info'
}
</script>

<style scoped>
.fault-timeline {
  height: max(420px, calc(100vh / var(--zoom) - 190px));
  overflow: hidden;
  display: flex;
  flex-direction: column;
  border: 1px solid var(--el-border-color);
  border-radius: 8px;
  background: var(--el-bg-color);
}
.fault-timeline__header {
  min-height: 44px;
  padding: 9px 12px;
  flex: 0 0 auto;
  display: flex;
  align-items: flex-start;
  flex-direction: column;
  gap: 6px;
  border-bottom: 1px solid var(--el-border-color-light);
  background: var(--el-fill-color-light);
}
.fault-timeline__title {
  font-weight: 700;
}
.fault-timeline__updated {
  color: var(--el-text-color-secondary);
  font-size: 12px;
  white-space: nowrap;
}
.fault-timeline__body {
  min-height: 0;
  flex: 1;
  overflow: auto;
  padding: 12px 10px 4px;
}
.fault-entry {
  display: grid;
  grid-template-columns: 18px minmax(0, 1fr);
  gap: 8px;
}
.fault-entry__rail {
  position: relative;
  display: flex;
  justify-content: center;
}
.fault-entry__dot {
  position: relative;
  z-index: 1;
  width: 10px;
  height: 10px;
  margin-top: 5px;
  border-radius: 50%;
  background: var(--el-color-info);
  box-shadow: 0 0 0 3px var(--el-color-info-light-8);
}
.fault-entry__dot.is-critical,
.fault-entry__dot.is-error {
  background: var(--el-color-danger);
  box-shadow: 0 0 0 3px var(--el-color-danger-light-8);
}
.fault-entry__dot.is-warning {
  background: var(--el-color-warning);
  box-shadow: 0 0 0 3px var(--el-color-warning-light-8);
}
.fault-entry__line {
  position: absolute;
  top: 15px;
  bottom: 0;
  width: 1px;
  background: var(--el-border-color);
}
.fault-entry:last-child .fault-entry__line {
  display: none;
}
.fault-entry__content {
  min-width: 0;
  padding-bottom: 14px;
}
.fault-entry__summary {
  display: flex;
  align-items: flex-start;
  flex-direction: column;
  gap: 12px;
  margin-bottom: 7px;
}
.fault-entry__summary time {
  color: var(--el-text-color-secondary);
  font-size: 12px;
  white-space: nowrap;
}
.fault-entry__evidence {
  display: grid;
  grid-template-columns: minmax(0, 1fr);
  gap: 8px;
}
.evidence-card {
  min-width: 0;
  padding: 8px 10px;
  border-left: 3px solid var(--el-color-info);
  border-radius: 4px;
  background: var(--el-fill-color-lighter);
}
.evidence-card--training {
  border-left-color: var(--el-color-danger);
}
.evidence-card--node {
  border-left-color: var(--el-color-warning);
}
.evidence-card--operator {
  border-left-color: var(--el-color-primary);
}
.evidence-card__label {
  margin-bottom: 3px;
  font-size: 12px;
  font-weight: 700;
  color: var(--el-text-color-secondary);
}
.evidence-card__message {
  overflow: hidden;
  display: -webkit-box;
  -webkit-line-clamp: 2;
  -webkit-box-orient: vertical;
  overflow-wrap: anywhere;
}
.evidence-card__meta,
.fault-entry__actions {
  margin-top: 4px;
  color: var(--el-text-color-secondary);
  font-size: 12px;
}
.fault-entry__actions {
  display: flex;
  flex-wrap: wrap;
  gap: 12px;
}
.fault-entry__raw {
  margin-top: 3px;
}
@media (max-width: 900px) {
  .fault-timeline__header {
    align-items: flex-start;
    flex-direction: column;
  }
}
</style>
