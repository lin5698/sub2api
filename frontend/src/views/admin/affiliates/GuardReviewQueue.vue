<template>
  <section class="card overflow-hidden text-sm">
    <form class="flex flex-wrap items-end gap-3 border-b border-rule p-4" @submit.prevent="search">
      <label class="min-w-36">
        <span class="mb-1 block text-ink-soft">{{ t('common.status') }}</span>
        <select v-model="status" class="input" :disabled="!validInviter" @change="search">
          <option value="">{{ t('common.all') }}</option>
          <option v-for="value in reviewStatuses[type]" :key="value" :value="value">{{ t('affiliateGuard.status.' + value) }}</option>
        </select>
      </label>
      <template v-if="type === 'affiliate'">
        <div class="min-w-0">
          <label for="guard-inviter" class="mb-1 block text-ink-soft">{{ t('affiliateGuard.inviter') }}</label>
          <input id="guard-inviter" v-model="inviter" class="input" inputmode="numeric" :placeholder="t('common.all')"
            :aria-invalid="!validInviter" :aria-describedby="validInviter ? undefined : 'guard-inviter-error'" />
        </div>
        <button class="btn btn-secondary" type="submit" :disabled="!validInviter">{{ t('common.search') }}</button>
      </template>
      <button class="btn btn-secondary ml-auto" type="button" :disabled="loading || !validInviter" @click="search">
        {{ t('common.refresh') }}
      </button>
      <p v-if="!validInviter" id="guard-inviter-error" role="alert" class="w-full text-red-600 dark:text-red-400">
        {{ t('affiliateGuard.invalid.inviter') }}
      </p>
    </form>
    <p v-if="loading" role="status" class="p-8 text-center text-ink-soft">{{ t('common.loading') }}</p>
    <div v-else-if="error" role="alert" class="flex flex-wrap items-center justify-between gap-3 p-5">
      <span>{{ error }}</span>
      <button class="btn btn-secondary btn-sm" @click="load(page)">{{ t('common.retry') }}</button>
    </div>
    <p v-else-if="!items.length" class="p-8 text-center text-ink-soft">{{ t('affiliateGuard.empty') }}</p>
    <article v-for="item in items" :key="item.id" class="space-y-2 border-b border-rule p-4">
      <div class="flex flex-wrap items-center justify-between gap-3">
        <div class="flex min-w-0 flex-wrap items-center gap-2">
          <span class="text-ink-soft">#{{ item.id }}</span>
          <strong v-if="'amount' in item" class="tabular-nums text-ink">{{ formatStoredCustomerCredit(item.amount, 2) }}</strong>
          <strong v-else class="break-all text-ink">{{ t('affiliateGuard.action.' + item.action) }} · {{ item.masked_email }}<template v-if="item.user_id"> #{{ item.user_id }}</template></strong>
          <span v-if="'amount' in item && item.withheld_amount" class="rounded bg-amber-100 px-2 py-1 text-xs font-medium text-amber-900 dark:bg-amber-950 dark:text-amber-200">
            {{ t('affiliateGuard.withheld', { amount: formatStoredCustomerCredit(item.withheld_amount, 2) }) }}
          </span>
          <span v-else class="rounded bg-paper-inset px-2 py-1 text-xs font-medium text-ink">{{ t('affiliateGuard.status.' + item.status) }}</span>
          <span v-if="'amount' in item && item.reversed_amount" class="text-sm text-ink-soft">
            {{ t('affiliateGuard.reversed', { amount: formatStoredCustomerCredit(item.reversed_amount, 2) }) }}
          </span>
        </div>
        <div v-if="item.status === 'pending'" class="flex gap-2">
          <button class="btn btn-sm btn-secondary" @click="open(item, false)">{{ t('affiliateGuard.reject') }}</button>
          <button class="btn btn-sm btn-primary" @click="open(item, true)">{{ t('affiliateGuard.approve') }}</button>
        </div>
      </div>
      <div class="flex flex-wrap gap-x-5 gap-y-1 text-ink-soft">
        <template v-if="'amount' in item">
          <span>{{ parties(item) }}</span>
          <span>{{ label('source', item.source_kind) }}<template v-if="item.source_order_id"> · {{ t('affiliateGuard.order', { id: item.source_order_id }) }}</template></span>
          <span v-if="item.frozen_until && item.status === 'frozen'">{{ t('affiliateGuard.frozenUntil', { date: formatDateTimeToMinute(item.frozen_until) }) }}</span>
          <span v-if="item.released_at">{{ t('affiliateGuard.releasedAt', { date: formatDateTimeToMinute(item.released_at) }) }}</span>
        </template>
        <template v-else>
          <span>{{ t('affiliateGuard.counts', { register: item.registered_count, login: item.login_count }) }}</span>
          <span>{{ t('affiliateGuard.expiresAt', { date: formatDateTimeToMinute(item.expires_at) }) }}</span>
        </template>
        <span>{{ t('affiliateGuard.createdAt', { date: formatDateTimeToMinute(item.created_at) }) }}</span>
      </div>
      <p v-if="item.reason" class="break-words text-ink">{{ reasons(item.reason) }}</p>
      <AffiliateReviewEvidence v-if="'amount' in item && item.evidence" :evidence="item.evidence" />
      <p v-if="item.reviewed_at" class="break-words text-ink-soft">
        {{ t('affiliateGuard.reviewed', { by: item.reviewed_by, date: formatDateTimeToMinute(item.reviewed_at) }) }} {{ item.review_note }}
      </p>
    </article>
    <Pagination v-if="total > 0" :total="total" :page="page" :page-size="pageSize" :show-page-size-selector="false" @update:page="load" />
  </section>
  <BaseDialog
    :show="!!selected && !stepUp.visible.value" :title="t(approve ? 'affiliateGuard.approve' : 'affiliateGuard.reject')"
    :show-close-button="!submitting" :close-on-escape="!submitting" @close="close"
  >
    <div v-if="selected" class="space-y-3 text-sm text-ink">
      <p class="break-words font-medium">
        #{{ selected.id }} ·
        <template v-if="'amount' in selected">{{ parties(selected) }} · {{ formatStoredCustomerCredit(selected.amount, 2) }}</template>
        <template v-else>{{ t('affiliateGuard.action.' + selected.action) }} · {{ selected.masked_email }}</template>
      </p>
      <p class="text-ink-soft">{{ t('affiliateGuard.decision.' + type + (approve ? 'Approve' : 'Reject')) }}</p>
      <AffiliateReviewEvidence v-if="'amount' in selected && selected.evidence" :evidence="selected.evidence" expanded />
      <label class="block">
        <span class="mb-1 block">{{ t('affiliateGuard.note') }}</span>
        <textarea v-model="note" class="input" rows="3" required :disabled="submitting" :aria-invalid="noteLength > 500" />
      </label>
      <p class="text-right text-xs" :class="noteLength > 500 ? 'text-red-600' : 'text-ink-soft'">{{ noteLength }} / 500</p>
    </div>
    <template #footer>
      <button class="btn btn-secondary" :disabled="submitting" @click="close">{{ t('common.cancel') }}</button>
      <button :class="['btn', approve ? 'btn-primary' : 'btn-danger']" :disabled="submitting || !validNote" @click="decide">
        {{ t(submitting ? 'common.submitting' : 'common.confirm') }}
      </button>
    </template>
  </BaseDialog>
  <TotpStepUpDialog :controller="stepUp" />
</template>

<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { guardAPI, reviewStatuses, type AffiliateReview, type GuardReview, type ReviewType } from '@/api/admin/guard'
import TotpStepUpDialog from '@/components/auth/TotpStepUpDialog.vue'
import BaseDialog from '@/components/common/BaseDialog.vue'
import Pagination from '@/components/common/Pagination.vue'
import { isStepUpCancelled, useStepUp } from '@/composables/useStepUp'
import { useAppStore } from '@/stores/app'
import { extractApiErrorCode, extractApiErrorMessage } from '@/utils/apiError'
import { formatStoredCustomerCredit } from '@/utils/billingCredits'
import { formatDateTimeToMinute } from '@/utils/format'
import AffiliateReviewEvidence from './AffiliateReviewEvidence.vue'

const props = defineProps<{ type: ReviewType }>()
const { t, te } = useI18n()
const store = useAppStore()
const stepUp = useStepUp()
const items = ref<GuardReview[]>([])
const loading = ref(true)
const error = ref('')
const page = ref(1)
const total = ref(0)
const pageSize = 20
const status = ref('pending')
const inviter = ref('')
const inviterID = ref<number>()
const validInviter = computed(() => {
  const id = inviter.value.trim()
  return !id || (/^[0-9]+$/.test(id) && Number.isSafeInteger(Number(id)) && Number(id) > 0)
})
const selected = ref<GuardReview | null>(null)
const approve = ref(false)
const note = ref('')
const noteLength = computed(() => Array.from(note.value.trim()).length)
const validNote = computed(() => noteLength.value > 0 && noteLength.value <= 500 && !note.value.includes(String.fromCharCode(0)))
const submitting = ref(false)
let latestRequest = 0

function label(group: string, code: string) {
  const key = 'affiliateGuard.' + group + '.' + code
  return te(key) ? t(key) : code
}
function reasons(reason: string) {
  return reason.split(',').map(code => label('reason', code.trim())).join(' · ')
}
function parties(item: AffiliateReview) {
  return t('affiliateGuard.parties', { inviter: item.inviter_id, invitee: item.invitee_id })
}

function search() {
  if (!validInviter.value) return
  inviterID.value = inviter.value.trim() ? Number(inviter.value) : undefined
  void load(1)
}

async function load(next: number): Promise<void> {
  const request = ++latestRequest
  loading.value = true
  error.value = ''
  items.value = []
  total.value = 0
  page.value = next
  try {
    const result = await guardAPI.listReviews(props.type, {
      page: next, page_size: pageSize, status: status.value || undefined,
      ...(props.type === 'affiliate' && inviterID.value ? { inviter_id: inviterID.value } : {}),
    })
    if (request !== latestRequest) return
    const lastPage = Math.max(1, Math.ceil(result.total / pageSize))
    if (next > lastPage) return load(lastPage)
    items.value = result.items
    total.value = result.total
  } catch (err) {
    if (request === latestRequest) error.value = extractApiErrorMessage(err, t('affiliateGuard.loadFailed'))
  } finally {
    if (request === latestRequest) loading.value = false
  }
}

function open(item: GuardReview, approval: boolean) {
  if (submitting.value || item.status !== 'pending') return
  selected.value = item
  approve.value = approval
  note.value = ''
}
function close() {
  if (!submitting.value) selected.value = null
}

async function decide() {
  if (!selected.value || !validNote.value || submitting.value) return
  const type = props.type
  const id = selected.value.id
  const approval = approve.value
  const reason = note.value.trim()
  submitting.value = true
  try {
    const result = await stepUp.run(() => guardAPI.decide(type, id, approval, reason))
    if ('status' in result) {
      // Order eligibility may have changed while the reviewer was deciding.
      const outcome = '#' + id + ' · ' + label('status', result.status)
      if (approval && result.status === 'rejected') {
        store.showError(outcome + ' · ' + reasons(result.reason))
      } else {
        store.showSuccess(outcome + ' · ' + formatStoredCustomerCredit(result.amount, 2))
      }
    } else {
      store.showSuccess(t('affiliateGuard.processed'))
    }
    selected.value = null
    await load(page.value)
  } catch (err) {
    if (isStepUpCancelled(err)) return
    const code = extractApiErrorCode(err)
    if (code === 'DEVICE_REVIEW_CONFLICT' || code === 'AFFILIATE_REVIEW_CONFLICT') {
      selected.value = null
      store.showError(t('affiliateGuard.conflict'))
      await load(page.value)
    } else {
      store.showError(extractApiErrorMessage(err, t('affiliateGuard.saveFailed'), {
        STEP_UP_TOTP_NOT_ENABLED: t('stepUp.notEnabled'),
        STEP_UP_ADMIN_API_KEY_FORBIDDEN: t('stepUp.adminApiKeyForbidden'),
      }))
    }
  } finally {
    submitting.value = false
  }
}

onMounted(() => load(1))
onUnmounted(() => {
  latestRequest++
  stepUp.onCancel()
})
</script>
