<template>
  <AppLayout>
    <div class="space-y-6">
      <div v-if="loading" class="flex justify-center py-12">
        <div
          class="h-8 w-8 animate-spin rounded-full border-2 border-primary-500 border-t-transparent"
        ></div>
      </div>

      <template v-else-if="detail">
        <div class="grid gap-4 sm:grid-cols-2 lg:grid-cols-4">
          <div class="card p-5">
   <p class="flex items-center gap-1.5 text-sm text-ink-soft">
              <Icon name="dollar" size="sm" class="text-primary-500" />
              {{ t('affiliate.stats.rebateRate') }}
            </p>
            <p class="mt-2 text-2xl font-semibold text-primary-600 dark:text-primary-400">
              {{ formattedRebateRate }}<span class="ml-0.5 text-base font-medium">%</span>
            </p>
   <p class="mt-1 text-xs text-ink-faint">
              {{ t('affiliate.stats.rebateRateHint') }}
            </p>
          </div>
          <div class="card p-5">
   <p class="text-sm text-ink-soft">{{ t('affiliate.stats.invitedUsers') }}</p>
   <p class="mt-2 text-2xl font-semibold text-ink">
              {{ formatCount(detail.aff_count) }}
            </p>
          </div>
          <div class="card p-5">
   <p class="text-sm text-ink-soft">{{ t('affiliate.stats.availableQuota') }}</p>
   <p class="mt-2 text-2xl font-semibold text-success-600 dark:text-success-400">
              {{ formatStoredCustomerCredit(detail.aff_quota, 2) }}
            </p>
          </div>
          <div class="card p-5">
   <p class="text-sm text-ink-soft">{{ t('affiliate.stats.totalQuota') }}</p>
   <p class="mt-2 text-2xl font-semibold text-ink">
              {{ formatStoredCustomerCredit(detail.aff_history_quota, 2) }}
            </p>
   <p v-if="detail.aff_frozen_quota > 0" class="mt-1 text-xs text-warning-600 dark:text-warning-400">
              {{ t('affiliate.stats.frozenQuota') }}: {{ formatStoredCustomerCredit(detail.aff_frozen_quota, 2) }}
            </p>
          </div>
        </div>

        <div v-if="summaryFailed" class="card flex flex-wrap items-center justify-between gap-3 p-4 text-sm" role="alert">
          {{ t('affiliateGuard.user.loadFailed') }}
          <button class="btn btn-secondary btn-sm" @click="loadReviewSummary">{{ t('common.retry') }}</button>
        </div>
        <section
          v-else-if="summary && (summary.pending_count > 0 || summary.retry_count > 0)"
          class="card space-y-3 p-5 text-sm text-ink-soft"
          aria-live="polite"
        >
          <h3 class="font-semibold text-ink">{{ t('affiliateGuard.user.title') }}</h3>
          <div v-if="summary.pending_count > 0" class="flex flex-wrap items-center justify-between gap-2">
            <span>{{ t('affiliateGuard.user.pending', { count: summary.pending_count }) }}</span>
            <strong class="tabular-nums text-ink">{{ formatStoredCustomerCredit(summary.pending_amount, 2) }}</strong>
          </div>
          <div v-if="summary.retry_count > 0" class="flex flex-wrap items-center justify-between gap-2">
            <span>{{ t('affiliateGuard.user.retry', { count: summary.retry_count }) }}</span>
            <strong class="tabular-nums text-ink">{{ formatStoredCustomerCredit(summary.retry_amount, 2) }}</strong>
          </div>
          <p class="break-words border-t border-rule pt-3">
            {{ t('affiliateGuard.user.hint') }}
            <template v-if="summary.pending_count > 0">
              {{ appStore.contactInfo?.trim() ? t('affiliateGuard.user.contact', { contact: appStore.contactInfo }) : t('affiliateGuard.user.contactAdmin') }}
            </template>
          </p>
        </section>

        <div class="card p-6">
   <h3 class="text-base font-semibold text-ink">{{ t('affiliate.title') }}</h3>
   <p class="mt-1 text-sm text-ink-soft">{{ t('affiliate.description') }}</p>

          <div class="mt-5 grid gap-4 md:grid-cols-2">
            <div class="space-y-2">
   <p class="text-sm font-medium text-ink">{{ t('affiliate.yourCode') }}</p>
   <div class="flex flex-col items-stretch gap-2 rounded-xl border border-rule bg-paper-inset px-3 py-2 sm:flex-row sm:items-center">
   <code class="min-w-0 break-all text-sm font-semibold text-ink sm:flex-1 sm:truncate">{{ detail.aff_code }}</code>
                <button class="btn btn-secondary btn-sm w-full sm:w-auto sm:shrink-0" @click="copyCode">
                  <Icon name="copy" size="sm" />
                  <span>{{ t('affiliate.copyCode') }}</span>
                </button>
              </div>
            </div>

            <div class="space-y-2">
   <p class="text-sm font-medium text-ink">{{ t('affiliate.inviteLink') }}</p>
   <div class="flex flex-col items-stretch gap-2 rounded-xl border border-rule bg-paper-inset px-3 py-2 sm:flex-row sm:items-center">
   <code class="min-w-0 break-all text-sm text-ink sm:flex-1 sm:truncate">{{ inviteLink }}</code>
                <button class="btn btn-secondary btn-sm w-full sm:w-auto sm:shrink-0" @click="copyInviteLink">
                  <Icon name="copy" size="sm" />
                  <span>{{ t('affiliate.copyLink') }}</span>
                </button>
              </div>
            </div>
          </div>

          <div class="mt-5 rounded-xl border border-primary-200 bg-primary-50 p-4 dark:border-primary-900/40 dark:bg-primary-900/20">
            <p class="text-sm font-medium text-primary-800 dark:text-primary-200">{{ t('affiliate.tips.title') }}</p>
            <ul class="mt-2 space-y-1 text-sm text-primary-700 dark:text-primary-300">
              <li>1. {{ t('affiliate.tips.line1') }}</li>
              <li>2. {{ t('affiliate.tips.line2', { rate: `${formattedRebateRate}%` }) }}</li>
              <li>3. {{ t('affiliate.tips.line3') }}</li>
              <li v-if="detail.aff_frozen_quota > 0">4. {{ t('affiliate.tips.line4') }}</li>
            </ul>
          </div>
        </div>

        <div class="card p-6">
          <div class="flex flex-col gap-3 sm:flex-row sm:items-center sm:justify-between">
            <div>
   <h3 class="text-base font-semibold text-ink">{{ t('affiliate.transfer.title') }}</h3>
   <p class="mt-1 text-sm text-ink-soft">{{ t('affiliate.transfer.description') }}</p>
            </div>
            <button
              class="btn btn-primary"
              :disabled="transferring || detail.aff_quota <= 0"
              @click="transferQuota"
            >
              <Icon v-if="transferring" name="refresh" size="sm" class="animate-spin" />
              <Icon v-else name="dollar" size="sm" />
              <span>{{ transferring ? t('affiliate.transfer.transferring') : t('affiliate.transfer.button') }}</span>
            </button>
          </div>
   <p v-if="detail.aff_quota <= 0" class="mt-3 text-sm text-warning-600 dark:text-warning-400">
            {{ t('affiliate.transfer.empty') }}
          </p>
        </div>

        <div class="card p-6">
   <h3 class="text-base font-semibold text-ink">{{ t('affiliate.invitees.title') }}</h3>
   <div v-if="detail.invitees.length === 0" class="mt-4 rounded-xl border border-dashed border-rule-strong p-6 text-center text-sm text-ink-soft">
            {{ t('affiliate.invitees.empty') }}
          </div>
          <div v-else class="mt-4 overflow-x-auto">
            <table class="w-full min-w-[560px] text-left text-sm">
              <thead>
   <tr class="border-b border-rule text-ink-soft">
                  <th class="px-3 py-2 font-medium">{{ t('affiliate.invitees.columns.email') }}</th>
                  <th class="px-3 py-2 font-medium">{{ t('affiliate.invitees.columns.username') }}</th>
                  <th class="px-3 py-2 font-medium text-right">{{ t('affiliate.invitees.columns.rebate') }}</th>
                  <th class="px-3 py-2 font-medium">{{ t('affiliate.invitees.columns.joinedAt') }}</th>
                </tr>
              </thead>
              <tbody>
                <tr
                  v-for="item in detail.invitees"
                  :key="item.user_id"
   class="border-b border-rule last:border-b-0"
                >
   <td class="px-3 py-3 text-ink">{{ item.email || '-' }}</td>
   <td class="px-3 py-3 text-ink">{{ item.username || '-' }}</td>
   <td class="px-3 py-3 text-right font-medium text-success-600 dark:text-success-400">{{ formatStoredCustomerCredit(item.total_rebate, 2) }}</td>
   <td class="px-3 py-3 text-ink">{{ formatDateTime(item.created_at) || '-' }}</td>
                </tr>
              </tbody>
            </table>
          </div>
        </div>
      </template>
    </div>
  </AppLayout>
</template>

<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import AppLayout from '@/components/layout/AppLayout.vue'
import Icon from '@/components/icons/Icon.vue'
import userAPI, { type AffiliateReviewSummary } from '@/api/user'
import { formatStoredCustomerCredit } from '@/utils/billingCredits'
import type { UserAffiliateDetail } from '@/types'
import { useAppStore } from '@/stores/app'
import { useAuthStore } from '@/stores/auth'
import { useClipboard } from '@/composables/useClipboard'
import { formatDateTime } from '@/utils/format'
import { extractApiErrorMessage } from '@/utils/apiError'

const { t } = useI18n()
const appStore = useAppStore()
const authStore = useAuthStore()
const { copyToClipboard } = useClipboard()

const loading = ref(true)
const transferring = ref(false)
const detail = ref<UserAffiliateDetail | null>(null)
const summary = ref<AffiliateReviewSummary | null>(null)
const summaryFailed = ref(false)
let summaryRequest = 0

async function loadReviewSummary(): Promise<void> {
  const request = ++summaryRequest
  summaryFailed.value = false
  summary.value = null
  try {
    const result = await userAPI.getAffiliateReviewSummary()
    if (request === summaryRequest) summary.value = result
  } catch {
    if (request === summaryRequest) summaryFailed.value = true
  }
}

const inviteLink = computed(() => {
  if (!detail.value) return ''
  if (typeof window === 'undefined') return `/register?aff=${encodeURIComponent(detail.value.aff_code)}`
  return `${window.location.origin}/register?aff=${encodeURIComponent(detail.value.aff_code)}`
})

// Rebate rate is a percentage in the range [0, 100]; backend already clamps it.
// We trim trailing zeros (e.g. 20.00 → "20", 12.50 → "12.5") for a cleaner UI.
const formattedRebateRate = computed(() => {
  const v = detail.value?.effective_rebate_rate_percent ?? 0
  const rounded = Math.round(v * 100) / 100
  return Number.isInteger(rounded) ? String(rounded) : rounded.toString()
})

function formatCount(value: number): string {
  return value.toLocaleString()
}

async function loadAffiliateDetail(silent = false): Promise<void> {
  if (!silent) {
    loading.value = true
  }
  try {
    detail.value = await userAPI.getAffiliateDetail()
    // The detail request may release mature rebates; read pending totals afterwards.
    void loadReviewSummary()
  } catch (error) {
    appStore.showError(extractApiErrorMessage(error, t('affiliate.loadFailed')))
  } finally {
    if (!silent) {
      loading.value = false
    }
  }
}

async function copyCode(): Promise<void> {
  if (!detail.value?.aff_code) return
  await copyToClipboard(detail.value.aff_code, t('affiliate.codeCopied'))
}

async function copyInviteLink(): Promise<void> {
  if (!inviteLink.value) return
  await copyToClipboard(inviteLink.value, t('affiliate.linkCopied'))
}

async function transferQuota(): Promise<void> {
  if (!detail.value || detail.value.aff_quota <= 0 || transferring.value) return
  transferring.value = true
  try {
    const resp = await userAPI.transferAffiliateQuota()
    appStore.showSuccess(t('affiliate.transfer.success', { amount: formatStoredCustomerCredit(resp.transferred_quota, 2) }))
    await Promise.all([
      loadAffiliateDetail(true),
      authStore.refreshUser().catch(() => undefined),
    ])
  } catch (error) {
    appStore.showError(extractApiErrorMessage(error, t('affiliate.transferFailed')))
  } finally {
    transferring.value = false
  }
}

onMounted(() => {
  void loadAffiliateDetail()
})
</script>
