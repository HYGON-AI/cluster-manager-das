<template>
  <el-config-provider :locale="elementLocale">
    <RouterView />
  </el-config-provider>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import en from 'element-plus/es/locale/lang/en'
import zhCn from 'element-plus/es/locale/lang/zh-cn'
import { safeLocale } from '@/i18n/locale'

const elementLocale = computed(() => (safeLocale.value === 'zh-CN' ? zhCn : en))
</script>
