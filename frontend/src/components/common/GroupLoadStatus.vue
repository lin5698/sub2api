<template>
  <p v-if="state === 'loading'" role="status" class="py-2 text-sm text-ink-soft">
    {{ t('admin.accounts.columns.groups') }} · {{ t('common.loading') }}
  </p>
  <div v-else-if="state === 'error'" role="alert" class="flex items-center gap-2 py-2 text-sm">
    {{ t('common.groupLoadFailed') }}
    <button type="button" class="btn btn-secondary px-2 py-1 text-xs" @click="emit('retry')">{{ t('common.retry') }}</button>
  </div>
</template>

<script setup lang="ts">
import { useI18n } from 'vue-i18n'
import type { GroupLoadState } from '@/composables/useAdminGroups'

defineProps<{ state?: GroupLoadState }>()
const emit = defineEmits<{ retry: [] }>()
const { t } = useI18n()
</script>
