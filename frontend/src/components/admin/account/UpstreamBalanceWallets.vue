<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import type { BalanceFilter, BalanceItem, BalanceList, BalanceReading } from '@/api/admin/upstreamBalance'
import Icon from '@/components/icons/Icon.vue'
import PlatformIcon from '@/components/common/PlatformIcon.vue'
import UpstreamBalanceCell from './UpstreamBalanceCell.vue'
import { formatBalanceAmount } from './upstreamBalanceDisplay'

const props = defineProps<{ data: BalanceList, filter: BalanceFilter, busy: ReadonlySet<number> }>()
const emit = defineEmits<{ detail: [id: number], refresh: [id: number] }>()
const { t, locale } = useI18n()

interface Wallet {
  row: BalanceItem
  members: BalanceItem[]
}

// Status filtering changes the visible rows only. The server computes the
// deduplicated total across the entire account search, including other pages.
const summary = computed(() => {
  const wallets = new Map<number, Wallet>()
  const others: BalanceItem[] = []
  for (const account of props.data.items) {
    if (props.filter !== 'all' && props.filter !== account.state) continue
    if (account.reading?.kind !== 'wallet') {
      others.push(account)
      continue
    }
    const id = account.source_id > 0 ? account.source_id : account.account_id
    const wallet = wallets.get(id)
    if (!wallet) {
      wallets.set(id, { row: account, members: [account] })
      continue
    }
    wallet.members.push(account)
    // The same amount can cross one account's threshold but not another's.
    if (account.state === 'low' && wallet.row.state === 'ok') wallet.row = account
  }
  return { wallets, others }
})

function quotaPercent(reading?: BalanceReading) {
  if (!reading || reading.unlimited || reading.amount == null) return null
  const limit = reading.unit === '%' ? 100 : reading.limit
  if (!limit || limit <= 0) return null
  return Math.min(100, Math.max(0, reading.amount / limit * 100))
}
</script>

<template>
  <div class="wallet-view">
    <div class="wallet-grid">
      <section class="ledger" :aria-label="t('upstreamBalanceDisplay.kind.wallet')">
        <header>
          <h3><Icon name="creditCard" size="md" />{{ t('upstreamBalanceDisplay.kind.wallet') }}</h3>
          <span>{{ t('upstreamBalanceDisplay.dedup') }}</span>
        </header>
        <div class="total" aria-live="polite">
          <span>{{ t('upstreamBalanceDisplay.total') }}</span>
          <strong data-testid="upstream-wallet-total">{{ formatBalanceAmount(data.wallet_total, locale) }}</strong>
          <span>{{ t('upstreamBalanceDisplay.counted', { count: data.wallet_count }) }}</span>
          <span v-if="filter !== 'all'">{{ t('upstreamBalanceDisplay.totalScope') }}</span>
        </div>
        <article
          v-for="[id, wallet] in summary.wallets" :key="id" class="wallet-entry" data-testid="upstream-wallet"
        >
          <div class="owner">
            <div class="source-line">
              <button type="button" class="source" :title="wallet.row.source" @click="emit('detail', wallet.row.account_id)">
                {{ wallet.row.source || wallet.row.name }}
              </button>
              <span v-if="wallet.row.shared > 1" class="badge badge-primary">
                <Icon name="link" size="xs" />{{ t('upstreamBalanceDisplay.shared', { count: wallet.row.shared }) }}
              </span>
            </div>
            <div class="members">
              <button
                v-for="member in wallet.members" :key="member.account_id" type="button" class="account"
                :title="member.name" @click="emit('detail', member.account_id)"
              >
                <PlatformIcon :platform="member.platform" size="sm" /><span>{{ member.name }}</span>
              </button>
            </div>
          </div>
          <UpstreamBalanceCell
            :item="wallet.row" :busy="wallet.members.some(member => busy.has(member.account_id))" summary
            @detail="emit('detail', $event)" @refresh="emit('refresh', $event)"
          />
        </article>
        <p v-if="!summary.wallets.size" class="notice">
          {{ t(summary.others.length ? 'upstreamBalanceDisplay.noWallet' : 'upstreamBalanceDisplay.empty') }}
        </p>
        <p v-if="data.excluded_count" class="notice excluded">
          <Icon name="infoCircle" size="sm" />{{ t('upstreamBalanceDisplay.excluded', { count: data.excluded_count }) }}
        </p>
      </section>
      <section v-if="summary.others.length" class="ledger" :aria-label="t('upstreamBalanceDisplay.other')">
        <header>
          <h3><Icon name="key" size="md" />{{ t('upstreamBalanceDisplay.other') }}</h3>
          <span>{{ t('upstreamBalanceDisplay.outsideTotal') }}</span>
        </header>
        <article v-for="row in summary.others" :key="row.account_id" class="quota-entry">
          <div class="account" :title="row.name">
            <PlatformIcon :platform="row.platform" size="md" /><span>{{ row.name }}</span>
          </div>
          <UpstreamBalanceCell
            :item="row" :busy="busy.has(row.account_id)" summary
            @detail="emit('detail', $event)" @refresh="emit('refresh', $event)"
          />
          <div v-if="row.state !== 'failed' && quotaPercent(row.reading) !== null" aria-hidden="true" class="meter">
            <div :style="{ width: quotaPercent(row.reading) + '%' }" :data-state="row.state"></div>
          </div>
        </article>
      </section>
    </div>
  </div>
</template>

<style scoped>
.wallet-view {
  container: wallet / inline-size;
  min-width: 0;
  min-height: 0;
  flex: 1 1 auto;
  overflow-y: auto;
  color: rgb(var(--ink));
  font-size: 13px;
  line-height: 1.45;
}
.wallet-grid { --gutter: 18px; display: grid; grid-template-columns: minmax(0, 1.9fr) minmax(300px, 1fr); align-items: start; gap: 16px; padding: 14px; }
.ledger { min-width: 0; background: rgb(var(--surface)); border: 1px solid rgb(var(--rule)); border-radius: var(--radius-cut); }
.ledger:only-child { grid-column: 1 / -1; }
header, h3, .source-line, .members, .account, .notice, .total { display: flex; align-items: center; gap: 6px; }
header, .source-line, .members, .total { flex-wrap: wrap; }
header, .notice, .total { color: rgb(var(--ink-faint)); font-size: 12px; }
header { justify-content: space-between; min-height: 50px; padding: 11px var(--gutter); }
h3 { color: rgb(var(--ink)); font-size: 15px; font-weight: 600; gap: 8px; }
h3 svg, .notice svg, .account svg { flex: none; color: rgb(var(--signal)); }
.total { padding: 14px var(--gutter); gap: 4px 14px; background: rgb(var(--signal) / .055); }
.total strong { font: 600 26px/1.3 var(--font-read); font-variant-numeric: tabular-nums; letter-spacing: -.025em; color: rgb(var(--signal)); overflow-wrap: anywhere; }
.total > :first-child { color: rgb(var(--ink-soft)); font-weight: 500; }
article, .notice { padding: 14px var(--gutter); border-top: 1px solid rgb(var(--rule)); }
article:hover { background: rgb(var(--signal) / .025); }
.wallet-entry { display: grid; grid-template-columns: minmax(0, 1fr) minmax(185px, 40%); align-items: center; gap: 16px; }
.owner, .account, .source { min-width: 0; max-width: 100%; }
.source, .quota-entry .account { font-size: 14px; font-weight: 600; color: rgb(var(--ink)); }
.source, .account span { overflow: hidden; white-space: nowrap; text-overflow: ellipsis; }
.members { margin-top: 5px; column-gap: 14px; }
.members .account { font-size: 12px; color: rgb(var(--ink-soft)); }
.badge { gap: 4px; }
button:hover, .members button:hover { color: rgb(var(--signal)); text-decoration: underline; text-underline-offset: 3px; }
button:focus-visible { outline: 2px solid rgb(var(--signal)); outline-offset: 3px; }
.quota-entry .account { margin-bottom: 6px; }
.meter { height: 5px; margin-top: 6px; background: rgb(var(--rule) / .8); border-radius: 5px; overflow: hidden; }
.meter > div { height: 100%; border-radius: inherit; background: rgb(var(--signal)); }
.meter [data-state="low"] { background: rgb(var(--status-warning)); }
@container wallet (max-width: 900px) {
  .wallet-grid { grid-template-columns: minmax(0, 1fr); gap: 12px; }
}
@container wallet (max-width: 545px) {
  .wallet-grid { --gutter: 12px; padding: 8px; }
  .wallet-entry { grid-template-columns: minmax(0, 1fr); gap: 5px; }
  .total strong { font-size: 22px; }
  h3 { font-size: 14px; }
}
</style>
