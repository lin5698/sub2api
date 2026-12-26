<template>
  <BaseDialog
    :show="show && !stepUp.visible.value"
    :title="t('admin.affiliates.withdraw.title')"
    width="normal"
    @close="handleClose"
  >
    <form class="space-y-4" @submit.prevent>
      <div>
        <label class="input-label" for="payout-user">{{ t('admin.affiliates.withdraw.user') }}</label>
        <div
          v-if="selectedUser"
          class="flex items-center justify-between gap-3 rounded-md border border-primary-200 bg-primary-50 px-3 py-2 dark:border-primary-700/50 dark:bg-primary-900/20"
          data-test="withdraw-selected-user"
        >
          <div class="min-w-0 truncate text-sm">
            <span class="font-mono text-ink-faint">#{{ selectedUser.id }}</span>
            <span class="ml-2 font-medium text-ink">{{ selectedUser.email }}</span>
            <span v-if="selectedUser.username" class="ml-1 text-xs text-ink-faint">({{ selectedUser.username }})</span>
          </div>
          <button
            type="button"
            class="text-lg leading-none text-gray-400 hover:text-danger-600 disabled:opacity-50"
            :title="t('admin.affiliates.withdraw.changeUser')"
            :disabled="submitting || outcomeUncertain || decisionUncertain"
            data-test="withdraw-clear-user"
            @click="resetForm"
          >
            ×
          </button>
        </div>
        <template v-else>
          <input
            id="payout-user"
            v-model="userQuery"
            type="text"
            class="input"
            :placeholder="t('admin.affiliates.withdraw.userPlaceholder')"
            data-test="withdraw-user-search"
            @input="onUserQueryInput"
          />
          <div
            v-if="userResults.length > 0"
            class="mt-1 max-h-40 overflow-y-auto rounded border border-gray-200 dark:border-dark-700"
          >
            <button
              v-for="user in userResults"
              :key="user.id"
              type="button"
              class="w-full px-3 py-1.5 text-left text-sm text-ink hover:bg-paper-inset"
              data-test="withdraw-user-option"
              @click="selectUser(user)"
            >
              {{ user.email }} <span class="text-xs text-ink-faint">({{ user.username }})</span>
            </button>
          </div>
          <p v-else-if="searched" class="input-hint">{{ t('admin.affiliates.withdraw.noUserFound') }}</p>
          <p class="input-hint">{{ t('affiliateGuard.payout.searchHint') }}</p>
        </template>
      </div>

      <div v-if="overviewFailed" role="alert" class="flex items-center justify-between gap-3 text-sm text-ink">
        {{ t('affiliateGuard.payout.loadFailed') }}
        <button type="button" class="btn btn-secondary btn-sm" @click="reload">{{ t('common.retry') }}</button>
      </div>
      <div
        v-else-if="selectedUser"
        class="rounded-lg border border-gray-100 bg-gray-50 p-3 dark:border-dark-700 dark:bg-dark-800"
      >
        <div class="flex items-center justify-between text-sm">
          <span class="text-ink-faint">{{ t('admin.affiliates.withdraw.availableQuota') }}</span>
          <span
            v-if="overviewLoading"
            class="h-4 w-4 animate-spin rounded-full border-2 border-primary-500 border-t-transparent"
          ></span>
          <span v-else class="font-semibold text-ink" data-test="withdraw-available-quota">
            {{ formatStoredCustomerCredit(availableQuota, 2) }}
          </span>
        </div>
        <p class="mt-1 text-xs text-ink-faint">{{ t('admin.affiliates.withdraw.frozenHint') }}</p>
      </div>

      <div v-if="reservation && !overviewFailed && !overviewLoading" class="space-y-3 text-sm" data-test="payout-reserved">
        <div class="rounded-lg border border-rule p-3">
          <div class="flex flex-wrap items-center justify-between gap-1">
            <strong>{{ t('affiliateGuard.payout.reservation', { id: reservation.id }) }}</strong>
            <strong class="tabular-nums">{{ formatStoredCustomerCredit(reservation.amount, 2) }}</strong>
          </div>
          <p class="mt-1 text-xs text-ink-soft">{{ t('affiliateGuard.payout.created', { admin: reservation.created_by, date: formatDateTimeToMinute(reservation.created_at) }) }}</p>
          <button type="button" class="btn btn-secondary btn-sm mt-2" :disabled="submitting || decisionUncertain" @click="reload">{{ t('common.refresh') }}</button>
        </div>
        <p v-if="decisionUncertain" role="alert" class="text-warning-700 dark:text-warning-300">{{ t('affiliateGuard.payout.uncertainDecision') }}</p>
        <p v-else-if="reservation.payout_blocked" role="alert" class="text-red-600 dark:text-red-400">{{ t('affiliateGuard.payout.blocked') }}</p>
        <p v-else class="text-ink-soft">{{ t('affiliateGuard.payout.instructions') }}</p>
        <fieldset :disabled="submitting || decisionUncertain" class="space-y-2">
          <legend class="sr-only">{{ t('affiliateGuard.payout.action') }}</legend>
          <label class="flex items-start gap-2" :class="{ 'opacity-50': reservation.payout_blocked }">
            <input v-model="decision" type="radio" name="payout-action" class="mt-1" value="paid" :disabled="reservation.payout_blocked" />
            {{ t('affiliateGuard.payout.paid') }}
          </label>
          <label class="flex items-start gap-2">
            <input v-model="decision" type="radio" name="payout-action" class="mt-1" value="cancelled" />
            {{ t('affiliateGuard.payout.cancelled') }}
          </label>
        </fieldset>
      </div>
      <template v-else-if="selectedUser && !overviewFailed && !overviewLoading">
        <fieldset class="flex flex-wrap gap-3 text-sm" :disabled="submitting || outcomeUncertain">
          <legend class="sr-only">{{ t('affiliateGuard.payout.mode') }}</legend>
          <label class="flex items-center gap-2">
            <input v-model="mode" name="payout-mode" type="radio" value="reserve" />
            {{ t('affiliateGuard.payout.reserve') }}
          </label>
          <label class="flex items-center gap-2">
            <input v-model="mode" name="payout-mode" type="radio" value="withdraw" />
            {{ t('affiliateGuard.payout.legacy') }}
          </label>
        </fieldset>
        <div>
          <label class="input-label" for="payout-amount">{{ t('admin.affiliates.withdraw.amount') }}</label>
          <div class="flex gap-2">
            <input
              id="payout-amount"
              v-model="amount"
              type="text"
              inputmode="decimal"
              class="input"
              :disabled="!selectedUser || overviewLoading || submitting || outcomeUncertain"
              data-test="withdraw-amount"
            />
            <button
              type="button"
              class="btn btn-secondary shrink-0"
              :disabled="!selectedUser || overviewLoading || submitting || outcomeUncertain || availableQuota <= 0"
              data-test="withdraw-fill-all"
              @click="fillAll"
            >
              {{ t('admin.affiliates.withdraw.fillAll') }}
            </button>
          </div>
          <p v-if="amountError" class="input-error-text" data-test="withdraw-amount-error">{{ amountError }}</p>
          <p v-else class="input-hint">{{ t(mode === 'reserve' ? 'affiliateGuard.payout.amountHint' : 'admin.affiliates.withdraw.amountHint') }}</p>
        </div>

        <div
          v-if="outcomeUncertain"
          class="rounded-lg border border-primary-200 bg-primary-50 p-3 text-sm text-primary-800 dark:border-primary-700/50 dark:bg-primary-900/20 dark:text-primary-300"
          data-test="withdraw-uncertain-hint"
        >
          {{ t(mode === 'reserve' ? 'affiliateGuard.payout.uncertainReserve' : 'admin.affiliates.withdraw.uncertainHint') }}
        </div>

        <div class="rounded-lg border border-warning-200 bg-warning-50 p-3 text-sm text-warning-800 dark:border-warning-700/50 dark:bg-warning-900/20 dark:text-warning-300">
          {{ t(mode === 'reserve' ? 'affiliateGuard.payout.reserveHint' : 'admin.affiliates.withdraw.warning') }}
        </div>
      </template>
    </form>

    <template #footer>
      <div class="flex flex-wrap justify-end gap-3">
        <button type="button" class="btn btn-secondary" :disabled="submitting" @click="handleClose">
          {{ t('common.close') }}
        </button>
        <button
          type="button"
          class="btn btn-primary"
          :disabled="!canSubmit"
          data-test="withdraw-submit"
          @click="submit"
        >
          {{ submitLabel }}
        </button>
      </div>
    </template>
  </BaseDialog>
  <TotpStepUpDialog :controller="stepUp" />
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import BaseDialog from '@/components/common/BaseDialog.vue'
import TotpStepUpDialog from '@/components/auth/TotpStepUpDialog.vue'
import { isStepUpBlocked, isStepUpCancelled, stepUpBlockReason, useStepUp } from '@/composables/useStepUp'
import { guardAPI, type AffiliatePayout, type PayoutDecision } from '@/api/admin/guard'
import { formatStoredCustomerCredit } from '@/utils/billingCredits'
import { formatDateTimeToMinute } from '@/utils/format'
import { useAppStore } from '@/stores/app'
import { affiliatesAPI, type AffiliateWithdrawResult, type SimpleUser } from '@/api/admin/affiliates'
import { extractApiErrorCode, extractI18nErrorMessage } from '@/utils/apiError'
import {
  completeAffiliateWithdrawOperation,
  prepareAffiliateWithdrawOperation,
  type AffiliateWithdrawOperation,
} from './affiliateWithdrawOperation'

const props = defineProps<{
  show: boolean
}>()

const emit = defineEmits<{
  close: []
  success: [result: AffiliateWithdrawResult | AffiliatePayout]
}>()

// 返利额度按 8 位小数记账，金额比较在同一精度上进行。
const LEDGER_SCALE = 1e8

const { t } = useI18n()
const appStore = useAppStore()
const stepUp = useStepUp()

const userQuery = ref('')
const userResults = ref<SimpleUser[]>([])
const searched = ref(false)
const selectedUser = ref<SimpleUser | null>(null)
const availableQuota = ref(0)
const overviewLoading = ref(false)
const overviewFailed = ref(false)
const mode = ref<'reserve' | 'withdraw'>('reserve')
const reservation = ref<AffiliatePayout | null>(null)
const decision = ref<PayoutDecision | ''>('')
const decisionUncertain = ref(false)
const amount = ref<number | string>('')
const submitting = ref(false)
// 已提交、尚未拿到确定结果的登记。结果未知时锁定用户与金额，重试沿用它的幂等键。
const pendingOperation = ref<AffiliateWithdrawOperation | null>(null)
const outcomeUncertain = computed(() => pendingOperation.value?.outcomeUncertain === true)

let searchTimer: ReturnType<typeof setTimeout> | null = null
let searchSeq = 0
let overviewSeq = 0

const amountText = computed(() => String(amount.value ?? '').trim())
const parsedAmount = computed(() => (amountText.value === '' ? Number.NaN : Number(amountText.value)))

const amountError = computed(() => {
  if (outcomeUncertain.value || !selectedUser.value || overviewLoading.value || amountText.value === '') return ''
  const value = parsedAmount.value
  if (!/^[0-9]+(?:[.][0-9]{1,8})?$/.test(amountText.value) || value >= 1e12) return t('affiliateGuard.payout.precision')
  if (!Number.isFinite(value) || Math.round(value * LEDGER_SCALE) <= 0) {
    return t('admin.affiliates.withdraw.amountRequired')
  }
  if (Math.round(value * LEDGER_SCALE) > Math.round(availableQuota.value * LEDGER_SCALE)) {
    return t('admin.affiliates.withdraw.amountExceeds')
  }
  return ''
})

// 结果未知的登记可能已经扣减，重试不受刷新后的可提取额度约束。
const canSubmit = computed(() => {
  if (!selectedUser.value || submitting.value || overviewFailed.value || overviewLoading.value) return false
  if (reservation.value) return decision.value === 'cancelled' || (decision.value === 'paid' && !reservation.value.payout_blocked)
  if (outcomeUncertain.value) return true
  return amountText.value !== '' && amountError.value === ''
})

const submitLabel = computed(() => {
  if (submitting.value) return t('common.submitting')
  if (decisionUncertain.value || outcomeUncertain.value) return t('common.retry')
  if (reservation.value && !decision.value) return t('affiliateGuard.payout.decideSubmit')
  if (reservation.value) return t(decision.value === 'cancelled' ? 'affiliateGuard.payout.cancelSubmit' : 'affiliateGuard.payout.paidSubmit')
  return t(mode.value === 'reserve' ? 'affiliateGuard.payout.reserveSubmit' : 'admin.affiliates.withdraw.submit')
})

function showError(error: unknown) {
  if (isStepUpBlocked(error)) {
    appStore.showError(t(stepUpBlockReason(error) === 'STEP_UP_TOTP_NOT_ENABLED' ? 'stepUp.notEnabled' : 'stepUp.adminApiKeyForbidden'))
    return
  }
  appStore.showError(extractI18nErrorMessage(error, t, 'admin.affiliates.errors', t('common.error')))
}

function clearSearchTimer() {
  if (searchTimer) {
    clearTimeout(searchTimer)
    searchTimer = null
  }
}

function onUserQueryInput() {
  clearSearchTimer()
  searchSeq++
  userResults.value = []
  searched.value = false
  const query = userQuery.value.trim()
  if (!query) return
  searchTimer = setTimeout(() => {
    void searchUsers(query)
  }, 300)
}

async function searchUsers(query: string) {
  const seq = ++searchSeq
  try {
    const users = await affiliatesAPI.lookupUsers(query)
    if (seq !== searchSeq) return
    userResults.value = users || []
    searched.value = true
  } catch (error) {
    if (seq !== searchSeq) return
    showError(error)
  }
}

async function loadAvailableQuota(userId: number) {
  const seq = ++overviewSeq
  overviewLoading.value = true
  overviewFailed.value = false
  decision.value = ''
  decisionUncertain.value = false
  try {
    // Both endpoints recheck refunds. Fetch the reservation last so the payment
    // controls always reflect the latest eligibility check for this user.
    const overview = await affiliatesAPI.getUserOverview(userId).catch(error => {
      if (extractApiErrorCode(error) === 'USER_NOT_FOUND') return null
      throw error
    })
    if (seq !== overviewSeq) return
    if (overview && (overview.user_id !== userId || !Number.isFinite(overview.available_quota))) {
      throw new Error(t('affiliateGuard.payout.loadFailed'))
    }
    const payouts = overview ? await guardAPI.listPayouts(userId) : []
    if (seq !== overviewSeq) return
    if (!Array.isArray(payouts) || payouts.length > 1 || payouts.some(item =>
      item.user_id !== userId || item.status !== 'reserved' || typeof item.payout_blocked !== 'boolean' ||
      !Number.isSafeInteger(item.id) || item.id <= 0 || !Number.isFinite(item.amount) || item.amount <= 0,
    )) throw new Error(t('affiliateGuard.payout.loadFailed'))
    availableQuota.value = overview?.available_quota ?? 0
    reservation.value = payouts[0] ?? null
    if (reservation.value) {
      if (pendingOperation.value && mode.value === 'reserve') completeAffiliateWithdrawOperation(pendingOperation.value)
      pendingOperation.value = null
      mode.value = 'reserve'
      amount.value = ''
    }
  } catch (error) {
    if (seq !== overviewSeq) return
    overviewFailed.value = true
    showError(error)
  } finally {
    if (seq === overviewSeq) overviewLoading.value = false
  }
}

function reload() {
  if (selectedUser.value && !submitting.value && !decisionUncertain.value) void loadAvailableQuota(selectedUser.value.id)
}

function selectUser(user: SimpleUser) {
  resetForm()
  selectedUser.value = user
  void loadAvailableQuota(user.id)
}

function fillAll() {
  amount.value = availableQuota.value.toLocaleString('en-US', { useGrouping: false, maximumFractionDigits: 8 })
}

function resetForm() {
  clearSearchTimer()
  searchSeq++
  overviewSeq++
  userQuery.value = ''
  userResults.value = []
  searched.value = false
  selectedUser.value = null
  availableQuota.value = 0
  overviewLoading.value = false
  overviewFailed.value = false
  amount.value = ''
  mode.value = 'reserve'
  reservation.value = null
  decision.value = ''
  decisionUncertain.value = false
  submitting.value = false
  pendingOperation.value = null
}

function handleClose() {
  if (submitting.value) return
  emit('close')
}

function confirmed(operation: AffiliateWithdrawOperation) {
  completeAffiliateWithdrawOperation(operation)
  pendingOperation.value = null
}

function finishPayout(payout: AffiliatePayout) {
  appStore.showSuccess(t(payout.status === 'paid' ? 'affiliateGuard.payout.paidSuccess' : 'affiliateGuard.payout.cancelSuccess', {
    id: payout.id, amount: formatStoredCustomerCredit(payout.amount, 2),
  }))
  emit('success', payout)
}

async function decideReservation(payout: AffiliatePayout, action: PayoutDecision) {
  try {
    const result = await stepUp.run(() => guardAPI.decidePayout(payout.user_id, payout.id, action))
    if (result.id !== payout.id || result.user_id !== payout.user_id || result.status !== action) {
      throw new Error(t('affiliateGuard.payout.uncertainDecision'))
    }
    finishPayout(result)
  } catch (error) {
    if (isStepUpCancelled(error)) return
    showError(error)
    if (isStepUpBlocked(error)) return
    const status = (error as { status?: number } | null)?.status
    if (extractApiErrorCode(error)?.startsWith('AFFILIATE_PAYOUT_') || (status && status >= 400 && status < 500 && status !== 408)) {
      await loadAvailableQuota(payout.user_id)
    } else {
      // The first request may already have succeeded. Only repeat this exact
      // decision for this ledger ID; never record another payment on retry.
      decisionUncertain.value = true
    }
  }
}

async function submit() {
  const user = selectedUser.value
  if (!user || !canSubmit.value) return
  submitting.value = true
  try {
    if (reservation.value && decision.value) {
      await decideReservation(reservation.value, decision.value)
      return
    }
    const kind = mode.value
    const operation = pendingOperation.value ?? prepareAffiliateWithdrawOperation(user.id, parsedAmount.value, kind)
    pendingOperation.value = operation
    if (operation.kind !== kind) {
      // Explain the pending operation and require an explicit retry of its
      // original action, even across a page reload or dialog closure.
      mode.value = operation.kind
      return
    }
    if (kind === 'reserve') {
      const payout = await stepUp.run(() => guardAPI.reservePayout(operation.userId, operation.amount, operation.key))
      if (payout.user_id !== user.id || payout.amount !== operation.amount || !['reserved', 'paid', 'cancelled'].includes(payout.status)) {
        throw new Error(t('affiliateGuard.payout.uncertainReserve'))
      }
      confirmed(operation)
      if (payout.status !== 'reserved') {
        finishPayout(payout)
        return
      }
      amount.value = ''
      await loadAvailableQuota(user.id)
      if (overviewFailed.value) return
      if (reservation.value?.id === payout.id) {
        appStore.showSuccess(t('affiliateGuard.payout.reservedSuccess', { id: payout.id }))
      } else {
        appStore.showError(t('affiliateGuard.payout.reservationChanged'))
      }
      return
    }
    const { result, replayed } = await stepUp.run(() => affiliatesAPI.withdrawUserQuota(
      operation.userId, { amount: operation.amount }, operation.key,
    ))
    confirmed(operation)
    appStore.showSuccess(
      t(replayed ? 'admin.affiliates.withdraw.replayed' : 'admin.affiliates.withdraw.success', {
        amount: formatStoredCustomerCredit(result.amount, 2),
        remaining: formatStoredCustomerCredit(result.available_quota_after, 2),
      }),
    )
    emit('success', result)
  } catch (error) {
    const operation = pendingOperation.value
    if (!isStepUpCancelled(error)) showError(error)
    if (!operation) return
    const status = (error as { status?: number } | null)?.status
    if (isStepUpCancelled(error) || isStepUpBlocked(error)) {
      if (!operation.outcomeUncertain) confirmed(operation)
      return
    }
    if (extractApiErrorCode(error) === 'AFFILIATE_PAYOUT_CONFLICT' ||
        (!operation.outcomeUncertain && status && status >= 400 && status < 500 && status !== 408 && status !== 409)) {
      confirmed(operation)
    } else {
      operation.outcomeUncertain = true
    }
    await loadAvailableQuota(operation.userId)
  } finally {
    submitting.value = false
  }
}

watch(
  () => props.show,
  (show) => {
    if (show) resetForm()
  },
  { immediate: true },
)

onBeforeUnmount(() => {
  clearSearchTimer()
  searchSeq++
  overviewSeq++
  stepUp.onCancel()
})
</script>
