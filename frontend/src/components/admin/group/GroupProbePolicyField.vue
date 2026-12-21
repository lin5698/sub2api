<script setup lang="ts">
import { onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { adminAPI } from '@/api/admin'
import type { GlobalProbePolicy } from '@/api/admin/groups'
import type { ProbePolicy } from '@/types'
import { extractApiErrorMessage } from '@/utils/apiError'

const { t } = useI18n()
const policy = defineModel<ProbePolicy>({ required: true })
const globalPolicy = ref<GlobalProbePolicy>()
const error = ref('')

onMounted(async () => {
  try {
    globalPolicy.value = await adminAPI.groups.getProbePolicy()
  } catch (err) {
    error.value = extractApiErrorMessage(err, t('admin.groups.probePolicy.loadFailed'))
  }
})
</script>

<template>
  <fieldset class="space-y-3">
    <legend class="input-label">{{ t('admin.groups.probePolicy.title') }}</legend>
    <div class="flex flex-wrap gap-x-5 gap-y-2">
      <label
        v-for="option in ['inherit', 'block', 'mark']"
        :key="option"
        class="flex cursor-pointer items-center gap-2 text-sm text-ink"
      >
        <input v-model="policy" type="radio" name="probe_policy" :value="option" class="accent-primary-600" />
        {{ t(`admin.groups.probePolicy.${option}`) }}
      </label>
    </div>
    <div aria-live="polite" class="rounded-lg bg-gray-50 p-3 text-sm text-ink dark:bg-dark-700">
      <p v-if="policy === 'block'">{{ t('admin.groups.probePolicy.groupBlock') }}</p>
      <p v-else-if="policy === 'mark'">{{ t('admin.groups.probePolicy.groupMark') }}</p>
      <p v-else-if="error" role="alert" class="text-danger-600 dark:text-danger-400">{{ error }}</p>
      <template v-else-if="globalPolicy">
        <p>{{ t(globalPolicy.enabled ? 'admin.groups.probePolicy.globalBlock' : 'admin.groups.probePolicy.globalMark') }}</p>
        <p v-if="globalPolicy.enabled && globalPolicy.observe_new_rules">{{ t('admin.groups.probePolicy.observeMark') }}</p>
      </template>
      <p v-else>{{ t('common.loading') }}</p>
      <p class="input-hint">{{ t('admin.groups.probePolicy.hint') }}</p>
    </div>
  </fieldset>
</template>
