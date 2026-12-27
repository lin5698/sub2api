<template>
  <BaseDialog :show="!!record && !stepUp.visible.value" :title="t('verificationRecords.details')" width="wide"
    :close-on-escape="!submitting" :show-close-button="!submitting" @close="close">
    <div v-if="record" class="text-sm text-ink">
      <div class="flex flex-wrap items-center justify-between gap-2 border-b border-rule pb-3">
        <div class="flex min-w-0 items-center gap-2">
          <span v-if="record.kind === 'assist' && record.expires_at" class="shrink-0 text-ink-soft">{{ t('verificationRecords.review.code') }}</span>
          <code class="select-all break-all font-read text-xs sm:text-sm">{{ record.id }}</code>
          <button type="button" class="btn btn-ghost btn-icon shrink-0" :aria-label="t('verificationRecords.copyId')" @click="copyToClipboard(record.id)">
            <Icon :name="copied ? 'check' : 'copy'" size="sm" aria-hidden="true" />
          </button>
        </div>
        <span class="badge" :class="statusBadge[record.status]">{{ label('status', record.status) }}</span>
      </div>
      <dl class="grid grid-cols-2 gap-3 py-4 sm:grid-cols-4">
        <div><dt>{{ t('verificationRecords.operation') }}</dt><dd>{{ label('action', record.action) }}</dd></div>
        <div><dt>{{ t('verificationRecords.target') }}</dt><dd><bdi>{{ record.masked_target || t('common.unknown') }}</bdi></dd></div>
        <div><dt>{{ t('verificationRecords.method') }}</dt><dd>{{ label('kind', record.kind) }}</dd></div>
        <div><dt>{{ t('verificationRecords.created') }}</dt><dd>{{ timestamp(record.created_at) }}</dd></div>
      </dl>
      <section v-if="needsReview(record)" class="mb-4 space-y-3 rounded border border-rule bg-paper-inset p-4">
        <h4 class="flex flex-wrap items-center gap-1 font-medium">
          <Icon name="clock" size="sm" aria-hidden="true" />{{ t('verificationRecords.expires', { date: timestamp(record.expires_at) }) }}
        </h4>
        <p v-if="expired" role="alert">{{ t('verificationRecords.review.expired') }}</p>
        <template v-else>
          <p class="text-ink-soft">{{ t('verificationRecords.review.hint') }}</p>
          <label class="flex items-start gap-2">
            <input v-model="verified" type="checkbox" class="mt-0.5 h-4 w-4 shrink-0 accent-signal" :disabled="submitting" />
            {{ t('verificationRecords.review.verified') }}
          </label>
          <label class="block">
            <span class="mb-1 block font-medium">{{ t('verificationRecords.review.reason') }}</span>
            <textarea v-model="note" rows="2" class="input" :disabled="submitting" required
              :aria-invalid="!!note && !validNote" :aria-describedby="hintId" />
          </label>
          <div :id="hintId" class="flex flex-wrap justify-between gap-1 text-xs text-ink-soft">
            <span v-if="note && !validNote" class="text-danger-700 dark:text-danger-400">{{ t('verificationRecords.review.invalid') }}</span>
            <span v-else>{{ t('verificationRecords.review.noteHint') }}</span>
            <span class="tabular-nums">{{ noteLength }} / 500</span>
          </div>
          <p v-if="error" role="alert" class="text-danger-700 dark:text-danger-400">{{ error }}</p>
        </template>
      </section>
      <VerificationEvidence :key="record.id" :record="record" />
    </div>
    <template #footer>
      <button type="button" class="btn btn-secondary" :disabled="submitting" @click="close">{{ t('common.close') }}</button>
      <template v-if="record && needsReview(record) && !expired">
        <button type="button" class="btn btn-danger" :disabled="submitting || !validNote" @click="decide(false)">
          {{ t('verificationRecords.review.reject') }}
        </button>
        <button type="button" class="btn btn-primary" :disabled="submitting || !validNote || !verified" @click="decide(true)">
          {{ t('verificationRecords.review.approve') }}
        </button>
      </template>
    </template>
  </BaseDialog>
  <TotpStepUpDialog :controller="stepUp" />
</template>

<script setup lang="ts">
import { computed, onUnmounted, ref, useId, watch } from 'vue'
import { verificationRecordsAPI, type VerificationRecord } from '@/api/admin/localCaptcha'
import TotpStepUpDialog from '@/components/auth/TotpStepUpDialog.vue'
import BaseDialog from '@/components/common/BaseDialog.vue'
import Icon from '@/components/icons/Icon.vue'
import { useClipboard } from '@/composables/useClipboard'
import { isStepUpCancelled, useStepUp } from '@/composables/useStepUp'
import { useAppStore } from '@/stores/app'
import { extractApiErrorCode } from '@/utils/apiError'
import VerificationEvidence from './VerificationEvidence.vue'
import { needsReview, statusBadge, useVerificationLabels } from './useVerificationLabels'

const props = defineProps<{ record: VerificationRecord | null }>()
const emit = defineEmits<{ close: []; reviewed: [] }>()
const { t, label, timestamp } = useVerificationLabels()
const { copyToClipboard, copied } = useClipboard()
const stepUp = useStepUp()
const store = useAppStore()
const hintId = useId()
const note = ref('')
const verified = ref(false)
const submitting = ref(false)
const expired = ref(false)
const error = ref('')
const noteLength = computed(() => Array.from(note.value.trim()).length)
const validNote = computed(() => noteLength.value > 0 && noteLength.value <= 500 && !note.value.includes(String.fromCharCode(0)))

watch(() => props.record, (record, _, onCleanup) => {
  note.value = ''
  verified.value = false
  expired.value = false
  error.value = ''
  copied.value = false
  if (!record || !needsReview(record) || !record.expires_at) return
  const remaining = Date.parse(record.expires_at) - Date.now()
  if (remaining <= 0) expired.value = true
  else if (remaining > 0 && remaining <= 2147483647) {
    const timer = setTimeout(() => { expired.value = true }, remaining)
    onCleanup(() => clearTimeout(timer))
  }
}, { immediate: true })

function close() {
  if (!submitting.value) emit('close')
}

async function decide(approve: boolean) {
  const record = props.record
  if (!record || !needsReview(record) || submitting.value || !validNote.value || (approve && !verified.value) || expired.value) return
  const reason = note.value.trim()
  submitting.value = true
  error.value = ''
  try {
    const result = await stepUp.run(() => verificationRecordsAPI.decide(record.id, approve, reason))
    store.showSuccess(record.id + ' · ' + label('status', result.status))
    emit('reviewed')
  } catch (err) {
    if (isStepUpCancelled(err)) return
    const code = extractApiErrorCode(err)
    if (code === 'LOCAL_CAPTCHA_EXPIRED' || (err as { status?: number })?.status === 409) {
      store.showError(t('verificationRecords.review.conflict'))
      emit('reviewed')
    } else if (code === 'STEP_UP_TOTP_NOT_ENABLED') {
      error.value = t('stepUp.notEnabled')
    } else if (code === 'STEP_UP_ADMIN_API_KEY_FORBIDDEN') {
      error.value = t('stepUp.adminApiKeyForbidden')
    } else {
      error.value = t('verificationRecords.review.failed')
    }
  } finally {
    submitting.value = false
  }
}

onUnmounted(stepUp.onCancel)
</script>

<style scoped>
dt { @apply mb-1 text-xs text-ink-soft; }
dd { @apply font-medium tabular-nums; overflow-wrap: anywhere; }
</style>
