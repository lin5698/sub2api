<template>
  <details v-if="fields.length" :open="expanded" class="rounded-lg bg-paper-inset px-3 py-2 text-sm">
    <summary class="cursor-pointer font-medium text-ink">{{ t('affiliateGuard.evidence.title') }}</summary>
    <dl class="mt-3 grid gap-3 min-[370px]:grid-cols-2 lg:grid-cols-3">
      <div v-for="field in fields" :key="field.key" class="min-w-0">
        <dt class="text-xs text-ink-soft">{{ t('affiliateGuard.evidence.' + field.key) }}</dt>
        <dd class="mt-0.5 break-words tabular-nums text-ink">{{ field.value }}</dd>
      </div>
    </dl>
  </details>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import type { AffiliateReviewEvidence as Evidence } from '@/api/admin/guard'
import { formatStoredCustomerCredit } from '@/utils/billingCredits'
import { formatDateTimeToMinute } from '@/utils/format'

const props = defineProps<{ evidence: Evidence; expanded?: boolean }>()
const { t } = useI18n()

// Only display fields captured at evaluation. An absent budget is not a zero limit.
const fields = computed(() => {
  const data = props.evidence
  const rows: { key: keyof Evidence; value: string | number }[] = []
  if (data.evaluated_at) rows.push({ key: 'evaluated_at', value: formatDateTimeToMinute(data.evaluated_at) })
  if (data.mode) rows.push({ key: 'mode', value: t('affiliateGuard.modes.' + data.mode) })
  if (data.window_days != null) rows.push({ key: 'window_days', value: data.window_days })
  for (const key of ['inviter_login_at', 'invitee_login_at', 'last_refund_at'] as const) {
    if (data[key]) rows.push({ key, value: formatDateTimeToMinute(data[key]) })
  }
  if (data.refunded_peers != null) rows.push({ key: 'refunded_peers', value: data.refunded_peers })
  for (const key of ['inviter_used_7d', 'inviter_limit_7d', 'site_used_24h', 'site_limit_24h'] as const) {
    if (data[key] != null) rows.push({ key, value: formatStoredCustomerCredit(data[key], 2) })
  }
  if (data.version != null) rows.push({ key: 'version', value: data.version })
  return rows
})
</script>
