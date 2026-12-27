<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import type { BalanceItem } from '@/api/admin/upstreamBalance'
import Icon from '@/components/icons/Icon.vue'
import { formatDate, formatDateTimeToMinute } from '@/utils/format'
import { balanceErrorKey, balanceKindKey, balanceStateKey, canRefreshBalance, formatBalanceAmount, formatBalanceReading, useBalanceRetryAt } from './upstreamBalanceDisplay'

const props = defineProps<{
  item?: BalanceItem
  busy: boolean
  loading?: boolean
  error?: boolean
  summary?: boolean
}>()
const emit = defineEmits<{ detail: [id: number], refresh: [id: number] }>()
const { t, locale } = useI18n()
const value = computed(() => formatBalanceReading(props.item?.reading, locale.value))
const time = computed(() => props.item?.success_at || props.item?.checked_at)
const shortTime = computed(() => formatDate(time.value, {
  month: '2-digit', day: '2-digit', hour: '2-digit', minute: '2-digit', hour12: false
}, locale.value))
const retryAt = useBalanceRetryAt(() => props.item)
const refreshText = computed(() => {
  if (props.busy) return t('upstreamBalanceDisplay.querying')
  if (retryAt.value) return t('upstreamBalanceDisplay.retryAt', { time: formatDate(retryAt.value, undefined, locale.value) })
  return props.item?.state === 'failed' ? t('upstreamBalanceDisplay.retry') : t('upstreamBalanceDisplay.refresh')
})
</script>

<template>
  <span v-if="error || !item" class="placeholder">
    {{ error ? t('upstreamBalanceDisplay.loadError') : loading ? t('upstreamBalanceDisplay.loading') : '—' }}
  </span>
  <span v-else-if="item.state === 'unsupported' && !item.template" class="placeholder">{{ t(balanceStateKey(item.state)) }}</span>
  <div v-else class="balance-cell" :class="{ summary }" :data-state="item.state" :aria-busy="busy">
    <button
      type="button" class="details" data-testid="upstream-balance-details"
      :title="t('upstreamBalanceDisplay.details')" @click.stop="emit('detail', item.account_id)"
    >
      <span class="sr-only">{{ item.name }} · </span>
      <span v-if="item.state === 'off'" class="setup">
        <Icon name="cog" size="sm" />{{ t('upstreamBalanceDisplay.setup') }}
      </span>
      <span v-else-if="item.state === 'unsupported'" class="setup">
        <Icon name="cog" size="sm" />{{ t(balanceStateKey(item.state)) }}
      </span>
      <template v-else>
        <span class="value-line">
          <span v-if="item.state === 'failed' && value !== '—'" class="muted">{{ t('upstreamBalanceDisplay.previous') }}</span>
          <strong v-if="item.state !== 'pending'">{{ value }}</strong>
          <span v-if="item.reading?.kind === 'key' && !item.reading.unlimited && item.reading.limit != null" class="muted">
            / {{ formatBalanceAmount(item.reading.limit, locale) }}
          </span>
          <span v-if="item.state === 'failed' || item.state === 'empty'" class="badge badge-danger">{{ t(balanceStateKey(item.state)) }}</span>
          <span v-else-if="item.state === 'low'" class="badge badge-warning">{{ t(balanceStateKey(item.state)) }}</span>
          <span v-else-if="item.state === 'pending'" class="muted">{{ t(balanceStateKey(item.state)) }}</span>
          <span v-else-if="item.shared > 1 && !summary" class="badge badge-primary">
            <Icon name="link" size="xs" />{{ t('upstreamBalanceDisplay.shared', { count: item.shared }) }}
          </span>
        </span>
        <span class="metadata">
          <span v-if="item.reading && !(summary && item.reading.kind === 'wallet')">{{ t(balanceKindKey(item.reading.kind)) }}</span>
          <span v-if="item.reading?.window">{{ item.reading.window }}</span>
          <span v-if="item.state === 'failed'">{{ t(balanceErrorKey(item.error_code)) }}</span>
          <span v-else-if="summary && item.reading?.kind === 'wallet' && item.state === 'ok'" class="normal">{{ t(balanceStateKey(item.state)) }}</span>
          <time v-if="time" :datetime="time" :title="formatDateTimeToMinute(time, locale)">{{ shortTime }}</time>
          <span v-if="item.reading?.reset_at && item.state !== 'failed'">
            {{ t('upstreamBalanceDisplay.resetAt', { time: formatDateTimeToMinute(item.reading.reset_at, locale) }) }}
          </span>
        </span>
      </template>
    </button>
    <button
      v-if="canRefreshBalance(item)" type="button" class="refresh"
      :disabled="busy || loading || !!retryAt" :aria-label="refreshText + ' · ' + item.name" :title="refreshText"
      data-testid="upstream-balance-refresh" @click.stop="emit('refresh', item.account_id)"
    >
      <Icon name="refresh" size="sm" :class="{ 'motion-safe:animate-spin': busy }" />
    </button>
  </div>
</template>

<style scoped>
.balance-cell {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
  width: 220px;
  max-width: 100%;
  color: rgb(var(--ink));
  font-variant-numeric: tabular-nums;
  white-space: normal;
}
.details { min-width: 0; padding: 4px 0; text-align: left; overflow-wrap: anywhere; }
@media (min-width: 1024px) {
  .balance-cell:not(.summary) .details { padding-block: 0; }
}
.value-line, .setup, .metadata, .refresh { display: flex; align-items: center; gap: 4px; }
.value-line, .metadata { flex-wrap: wrap; }
.value-line strong { font: 600 16px/1.3 var(--font-read); letter-spacing: -.02em; }
.muted, .metadata, .placeholder { font-size: 12px; color: rgb(var(--ink-faint)); line-height: 1.45; }
.metadata { margin-top: 2px; gap: 0 5px; }
.metadata > * + *::before { content: '·'; color: rgb(var(--ink-faint)); margin-right: 5px; }
.badge { line-height: 1.35; font-size: 11px; gap: 3px; }
[data-state="failed"] strong { color: rgb(var(--ink-faint)); font-size: 14px; }
[data-state="low"] strong { color: rgb(var(--status-warning)); }
[data-state="empty"] strong { color: rgb(var(--status-danger)); }
.normal { color: rgb(var(--status-success)); }
.setup, .refresh { font-size: 13px; color: rgb(var(--signal)); font-weight: 500; }
.refresh { flex: none; justify-content: center; width: 30px; height: 30px; border-radius: var(--radius-cut); }
.refresh:disabled { cursor: progress; opacity: .6; }
.refresh:hover { background: rgb(var(--signal) / .08); }
.details:hover strong, .details:hover .setup { color: rgb(var(--signal)); text-decoration: underline; text-underline-offset: 3px; }
button:focus-visible { outline: 2px solid rgb(var(--signal)); outline-offset: 2px; }
.summary { width: 100%; }
.summary .refresh { border: 1px solid rgb(var(--rule)); width: 34px; height: 34px; }
.summary .value-line strong { font-size: 18px; }
@media (max-width: 767px) {
  .balance-cell { width: 100%; }
  .refresh { width: 36px; height: 36px; background: rgb(var(--signal) / .06); }
}
</style>
