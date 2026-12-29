<template>
  <div class="flex justify-center h-[100vh]">
    <el-result icon="error" :title="$t('error.pages_error_404page.404_error_80bd97c6')" sub-title="the page is gone...">
      <template #extra>
        <el-button type="primary" @click="refreshPage">{{ $t('error.pages_error_404page.refresh_56e3badc') }}</el-button>
      </template>
    </el-result>
  </div>
</template>

<script lang="ts" setup>
const refreshPage = () => {
  window.location.reload()
}
</script>

<style></style>
