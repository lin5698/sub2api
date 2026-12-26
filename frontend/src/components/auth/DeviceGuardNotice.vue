<template>
  <div
    :class="lookupOnly ? 'text-xs text-ink-soft' : 'space-y-3 rounded-xl border border-rule bg-paper-inset p-4 text-sm text-ink'"
    role="status" aria-live="polite"
  >
    <p v-if="state?.latest || state?.operation" class="font-medium">
      <span v-if="state.latest">{{ t('deviceGuard.latestResult') }}</span>
      <span v-if="state.latest && state.operation"> · </span>
      <span v-if="state.operation">{{ t(state.operation === 'register' ? 'deviceGuard.register' : 'deviceGuard.login') }}</span>
    </p>
    <p v-if="!lookupOnly">{{ t('deviceGuard.' + (state?.status || 'connection')) }}</p>
    <p v-if="state?.status === 'approved' && state.expires_at">
      {{ t('deviceGuard.validUntil', { time: new Date(state.expires_at).toLocaleString(locale) }) }}
    </p>
    <p v-if="checkFailed" class="text-ink-soft">{{ t('deviceGuard.checkFailed') }}</p>
    <div v-if="!state || state.status === 'pending' || restart" class="flex flex-wrap items-center gap-3">
      <button
        v-if="lookupOnly || state?.status === 'pending'" type="button"
        :class="lookupOnly ? 'text-start underline underline-offset-4 hover:text-ink' : 'btn btn-secondary btn-sm'"
        :disabled="checking" @click="checkReview"
      >
        {{ t(checking ? 'deviceGuard.checking' : state?.reviewRef ? 'deviceGuard.check' : 'deviceGuard.latest') }}
      </button>
      <button v-else-if="!state" type="button" class="btn btn-secondary btn-sm" :disabled="preparing" @click="emit('retry')">
        {{ t('deviceGuard.retry') }}
      </button>
      <RouterLink v-if="restart" :to="restart" class="font-medium text-primary-600 hover:underline">
        {{ t(restart === '/login' ? 'deviceGuard.loginAgain' : 'deviceGuard.registerAgain') }}
      </RouterLink>
    </div>
  </div>
</template>

<script setup lang="ts">
import { ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { getDeviceReview } from '@/api/deviceGuard'
import type { DeviceNotice } from '@/composables/useDeviceGuard'

defineProps<{ restart?: '/login' | '/register'; preparing?: boolean; lookupOnly?: boolean }>()
const state = defineModel<DeviceNotice>('state')
const emit = defineEmits<{ retry: [] }>()
const { t, locale } = useI18n()
const checking = ref(false)
const checkFailed = ref(false)

async function checkReview() {
  if (checking.value) return
  checking.value = true
  checkFailed.value = false
  const request = state.value
  try {
    const review = await getDeviceReview(request?.reviewRef)
    if (state.value !== request) return
    state.value = { ...review, reviewRef: request?.reviewRef, latest: request?.reviewRef === undefined }
  } catch {
    if (state.value === request) checkFailed.value = true
  } finally {
    checking.value = false
  }
}
</script>
