<template>
  <el-form-item v-if="writableVolumes.length > 0" :label="$t('modelsquare.pages_modelsquare_components_volumeselector.target_volume_347badce')">
    <el-select
      :model-value="modelValue"
      :placeholder="$t('modelsquare.pages_modelsquare_components_volumeselector.select_target_volume_b1938b82')"
      class="w-full"
      @update:model-value="$emit('update:modelValue', $event)"
    >
      <el-option
        v-for="v in writableVolumes"
        :key="v.mountPath"
        :label="`${v.mountPath} (${v.type}, ${v.accessMode})`"
        :value="v.mountPath"
      />
    </el-select>
    <div class="tip">{{ $t('modelsquare.pages_modelsquare_components_volumeselector.readonlymany_volumes_are_hidden_data_will_be_written_addef92c') }}</div>
  </el-form-item>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import type { WorkspaceVolume } from '@/services/base/type'

const props = defineProps<{
  modelValue: string
  volumes: WorkspaceVolume[]
}>()

defineEmits<{ 'update:modelValue': [val: string] }>()

const writableVolumes = computed(() =>
  props.volumes.filter((v) => v.accessMode !== 'ReadOnlyMany'),
)
</script>

<style scoped>
.w-full { width: 100%; }
.tip {
  font-size: 12px;
  color: var(--el-text-color-secondary);
  margin-top: 4px;
}
</style>
