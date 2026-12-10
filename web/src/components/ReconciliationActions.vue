<script setup lang="ts">
import { computed } from 'vue'
import { reconciliationActions, reconciliationRequestLink } from '../request-reconciliation'
import { session } from '../session'

const props = defineProps<{ row: Record<string, unknown>; disabled?: boolean }>()
const emit = defineEmits<{ settle: []; release: []; approve: [] }>()
const actions = computed(() => reconciliationActions(props.row, session.me?.user.platform_role, session.me?.user.id))
const requestTarget = computed(() => reconciliationRequestLink(props.row))
</script>

<template>
  <div class="reconciliation-actions">
    <router-link v-if="requestTarget" :to="requestTarget">查看请求</router-link>
    <el-button v-if="actions.settle" link type="primary" :disabled="disabled" @click="emit('settle')">提交证据</el-button>
    <el-button v-if="actions.release" link type="warning" :disabled="disabled" @click="emit('release')">释放</el-button>
    <el-button v-if="actions.approve" link type="primary" :disabled="disabled" @click="emit('approve')">批准</el-button>
  </div>
</template>

<style scoped>
.reconciliation-actions { display: flex; flex-wrap: wrap; align-items: center; gap: 8px 12px; }
.reconciliation-actions a { color: var(--el-color-primary); font-weight: 500; font-size: 13px; }
.reconciliation-actions .el-button { margin: 0; }
</style>
