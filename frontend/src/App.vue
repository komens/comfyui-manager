<script setup lang="ts">
import AppShell from './components/AppShell.vue'
import AccessGate from './components/AccessGate.vue'
import zhCn from 'element-plus/es/locale/lang/zh-cn'
</script>

<template>
  <el-config-provider :locale="zhCn">
    <AccessGate>
      <AppShell />
    </AccessGate>
  </el-config-provider>
</template>
