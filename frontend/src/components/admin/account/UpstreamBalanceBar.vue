<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import type { BalanceFilter, BalanceItem } from '@/api/admin/upstreamBalance'
import Icon from '@/components/icons/Icon.vue'
import { balanceStateKey, canRefreshBalance } from './upstreamBalanceDisplay'

const props = defineProps<{
  items: BalanceItem[]
  filter: BalanceFilter
  wallets: boolean
  busy: boolean
  selectedCount: number
  loading: boolean
  error: boolean
}>()
const emit = defineEmits<{ filter: [value: BalanceFilter], toggle: [], refresh: [], retry: [] }>()
const { t } = useI18n()
const filters: BalanceFilter[] = ['all', 'low', 'empty', 'failed', 'pending', 'off', 'unsupported', 'ok']
const counts = computed(() => {
  const result: Record<BalanceFilter, number> = {
    all: props.items.length, ok: 0, low: 0, empty: 0, failed: 0, pending: 0, off: 0, unsupported: 0
  }
  for (const item of props.items) result[item.state]++
  return result
})
const visibleFilters = computed(() => filters.filter(key => key === 'all' || props.filter === key || counts.value[key] > 0))
const configuredCount = computed(() => props.items.filter(item =>
  (props.filter === 'all' || props.filter === item.state) && canRefreshBalance(item)
).length)
const batchText = computed(() => {
  if (props.busy) return t('upstreamBalanceDisplay.querying')
  return props.selectedCount
    ? t('upstreamBalanceDisplay.selected', { count: props.selectedCount })
    : t('upstreamBalanceDisplay.batch', { count: configuredCount.value })
})
</script>

<template>
  <div class="balance-bar" :aria-busy="busy || loading">
    <div class="heading"><Icon name="creditCard" size="md" />{{ t('upstreamBalanceDisplay.column') }}</div>
    <div v-if="error" class="message" role="alert">
      <span>{{ t('upstreamBalanceDisplay.loadError') }}</span>
      <template v-if="filter !== 'all'">
        <span class="badge badge-primary">{{ t(balanceStateKey(filter)) }}</span>
        <button type="button" data-testid="upstream-balance-clear-filter" @click="emit('filter', 'all')">
          {{ t('upstreamBalanceDisplay.clearFilter') }}
        </button>
      </template>
      <button type="button" data-testid="upstream-balance-retry" :disabled="loading" @click="emit('retry')">
        <Icon name="refresh" size="sm" />{{ t('upstreamBalanceDisplay.retry') }}
      </button>
    </div>
    <span v-else-if="loading && !items.length" class="message" role="status">{{ t('upstreamBalanceDisplay.loading') }}</span>
    <div v-else class="filters" role="group" :aria-label="t('upstreamBalanceDisplay.filter')">
      <button
        v-for="key in visibleFilters" :key="key" type="button" :data-balance-filter="key"
        :aria-pressed="key === filter" :disabled="loading" @click="emit('filter', key)"
      >
        <i v-if="key !== 'all'" aria-hidden="true"></i>
        {{ t(balanceStateKey(key)) }}<span>{{ counts[key] }}</span>
      </button>
    </div>
    <div class="tools">
      <button
        type="button" data-testid="upstream-wallet-toggle" :disabled="!wallets && (loading || error)"
        @click="emit('toggle')"
      >
        <Icon :name="wallets ? 'chevronLeft' : 'chartBar'" size="sm" />
        {{ t(wallets ? 'upstreamBalanceDisplay.accounts' : 'upstreamBalanceDisplay.wallets') }}
      </button>
      <button
        type="button" class="batch" data-testid="upstream-balance-batch"
        :title="t(selectedCount ? 'upstreamBalanceDisplay.selectedHint' : 'upstreamBalanceDisplay.batchHint')"
        :disabled="busy || loading || error || (!selectedCount && !configuredCount)" @click="emit('refresh')"
      >
        <Icon name="refresh" size="sm" :class="{ 'motion-safe:animate-spin': busy }" />{{ batchText }}
      </button>
    </div>
  </div>
</template>

<style scoped>
.balance-bar {
  display: flex;
  flex: none;
  align-items: center;
  flex-wrap: wrap;
  gap: 8px 14px;
  margin-top: 8px;
  padding: 6px 12px;
  background: rgb(var(--surface));
  border: 1px solid rgb(var(--rule));
  border-radius: var(--radius-cut);
  color: rgb(var(--ink));
  font-size: 13px;
  line-height: 1.4;
}
.heading, .filters, .tools, .message, button { display: flex; align-items: center; gap: 5px; }
.heading { font-weight: 600; gap: 7px; }
.heading svg, .message button, .tools button { color: rgb(var(--signal)); }
.message { flex-wrap: wrap; gap: 4px 10px; color: rgb(var(--ink-faint)); }
.message[role="alert"] { color: rgb(var(--status-danger)); }
.filters { min-width: 0; max-width: 100%; overflow-x: auto; padding-block: 2px; gap: 2px; scrollbar-width: thin; }
button { flex-shrink: 0; min-height: 30px; padding: 4px 8px; border-radius: var(--radius-cut); font-size: 12px; color: rgb(var(--ink-soft)); white-space: nowrap; }
button:hover:not(:disabled), button[aria-pressed="true"] { background: rgb(var(--signal) / .08); color: rgb(var(--signal)); }
button[aria-pressed="true"] { font-weight: 600; }
button:focus-visible { outline: 2px solid rgb(var(--signal)); outline-offset: -2px; }
button:disabled { opacity: .55; cursor: not-allowed; }
.filters span { font-family: var(--font-read); font-variant-numeric: tabular-nums; }
.filters i { width: 6px; height: 6px; border-radius: 50%; background: rgb(var(--ink-faint)); }
[data-balance-filter="ok"] i { background: rgb(var(--status-success)); }
[data-balance-filter="low"] i { background: rgb(var(--status-warning)); }
[data-balance-filter="empty"] i, [data-balance-filter="failed"] i { background: rgb(var(--status-danger)); }
.tools { margin-left: auto; flex-wrap: wrap; }
.tools button { font-weight: 500; }
.batch { border: 1px solid rgb(var(--signal) / .25); }
@media (max-width: 767px) {
  .balance-bar { padding: 8px 10px; gap: 4px 8px; }
  .filters, .message { order: 3; width: 100%; }
  button { min-height: 34px; padding-inline: 6px; }
  .tools { gap: 2px; }
}
</style>
