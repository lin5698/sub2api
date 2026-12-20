<template>
  <AppLayout>
    <section class="audit space-y-4 pb-6">
      <div>
        <h1 class="page-title text-xl">{{ t('nav.upstreamAudit') }}</h1>
        <p class="mt-1 text-sm text-ink-soft">{{ tr('description') }}</p>
        <p class="mt-1 text-xs leading-5 text-ink-soft">{{ tr('scope') }}</p>
      </div>
      <UpstreamAuditOverview ref="overview" v-slot="{ from, until }">
        <section aria-labelledby="audit-bills-title" class="space-y-2 border-t border-rule pt-3">
          <h3 id="audit-bills-title" class="font-semibold">{{ tr('billTitle') }}</h3>
          <p class="text-xs leading-5 text-ink-soft">{{ tr('billScope') }}</p>
          <dl class="grid grid-cols-2 gap-3 sm:grid-cols-4">
            <div v-for="metric in billMetrics(from, until)" :key="metric.label">
              <dt>{{ tr(metric.label) }}</dt>
              <dd :class="metric.color">{{ metric.value }}</dd>
            </div>
          </dl>
        </section>
      </UpstreamAuditOverview>
      <form class="panel flex flex-wrap items-center gap-3" @submit.prevent="load(1, query)">
        <div class="flex min-w-0 flex-1 basis-60 gap-2">
          <input v-model.trim="query" type="search" :disabled="busy" class="input min-w-0" :placeholder="tr('search')" :aria-label="tr('search')" />
          <button class="btn btn-secondary" :disabled="busy" :aria-label="t('common.search')"><Icon name="search" /></button>
        </div>
        <label class="flex items-center gap-2">{{ tr('threshold') }}
          <select v-model.number="tolerance" class="input !w-auto">
            <option v-for="value in [1, 5, 10, 20]" :key="value" :value="value">{{ value }}%</option>
          </select>
        </label>
        <label class="flex items-center gap-2"><input v-model="alertsOnly" type="checkbox" />{{ tr('alertsOnly') }}</label>
        <button v-if="bills.size" class="btn btn-ghost" type="button" :disabled="saving" @click="clearAll">{{ tr('clearAll') }}</button>
        <button class="btn btn-primary" type="button" :disabled="busy" @click="load(query === search ? page : 1, query)">
          <Icon name="refresh" size="sm" :class="{ 'motion-safe:animate-spin': busy }" />{{ tr('reload') }}
        </button>
      </form>
      <details class="text-xs leading-5 text-ink-soft">
        <summary class="cursor-pointer font-medium text-signal">{{ tr('rules') }}</summary>
        <p>{{ tr('matching') }} {{ tr('current') }}</p>
        <p>{{ tr('formula') }} {{ tr('thresholdHint', { threshold: tolerance }) }}</p>
        <p>{{ tr('profitRule') }}</p>
      </details>
      <div v-if="error" role="alert" class="panel flex flex-wrap items-center gap-3 text-danger-700">
        {{ error }}
        <button class="btn btn-secondary" @click="load(1, query)">{{ tr('retry') }}</button>
      </div>
      <p v-else-if="busy" role="status" class="panel">{{ t('common.loading') }}</p>
      <template v-else>
        <dl class="grid gap-3 sm:grid-cols-3">
          <div class="panel"><dt>{{ tr('alerts') }}</dt><dd :class="{ 'text-danger-700': summary.alerts }">{{ summary.alerts }}</dd><small>{{ tr('accounts', { count: rows.length }) }}</small></div>
          <div class="panel"><dt>{{ tr('matched') }}</dt><dd>{{ summary.matched }} / {{ summary.samples }}</dd><small>{{ tr('matchedNote') }}</small></div>
          <div class="panel"><dt>{{ tr('debits') }}</dt><dd>{{ num(summary.actual) }}</dd><small>{{ tr('matchedExpected') }} {{ num(summary.expected) }}</small></div>
        </dl>
        <div v-if="visible.length" class="cards">
          <article v-for="row in visible" :key="row.account.id" class="panel flex min-w-0 flex-col gap-4" :class="row.state">
            <header class="flex items-center gap-3">
              <div class="min-w-0 flex-1">
                <h2 class="truncate text-base font-semibold" :title="row.account.name">{{ row.account.name }}</h2>
                <small>{{ row.account.platform }} · #{{ row.account.id }}</small>
              </div>
              <span class="badge-state max-w-[48%]">{{ tr(row.state) }}</span>
            </header>
            <div class="grid grid-cols-2 gap-3 rounded-lg bg-paper p-3">
              <div>
                <small>{{ tr('local') }}</small><strong>{{ rate(row.account.rate) }}</strong>
                <small :class="{ 'text-warning-700': row.different }">{{ tr('declared') }} {{ rate(row.account.declared) }}</small>
              </div>
              <div class="border-l border-rule pl-3">
                <small>{{ tr('estimate') }}</small><strong>{{ num(row.estimate) }} <small>Credit</small></strong>
                <small>{{ tr('matched') }} {{ row.matched }} / {{ row.samples.length }}</small>
              </div>
              <div v-if="row.history.length" class="col-span-2 flex flex-wrap items-center justify-between gap-2 border-t border-rule pt-2">
                <small>{{ tr('history') }} · {{ rate(row.history[0]) }} → {{ rate(row.history[row.history.length - 1]) }}</small>
                <svg v-if="row.history.length > 1" width="90" height="24" viewBox="0 0 90 24" aria-hidden="true" class="shrink-0 text-signal">
                  <polyline :points="trend(row.history)" fill="none" stroke="currentColor" stroke-width="1.7" />
                </svg>
              </div>
            </div>
            <div v-if="row.matched" class="space-y-1">
              <div class="pair"><span>{{ tr('actual') }} / {{ tr('expected') }}</span><b>{{ num(row.actual) }} / {{ num(row.expected) }}</b></div>
              <div class="pair"><span>{{ tr('actualRate') }} · {{ tr('deviation') }}</span><b>{{ rate(row.actualRate) }} · {{ pct(row.deviation) }}</b></div>
              <div class="pair"><span>{{ tr('revenue') }} / {{ tr('purchase') }}</span><b>{{ yuan(row.revenue) }} / {{ yuan(row.purchase) }}</b></div>
              <div class="pair"><span>{{ tr('profit') }}</span><b :class="profitColor(row.profit)">{{ yuan(row.profit) }} · {{ pct(row.margin) }}</b></div>
              <p v-if="row.outliers" class="text-danger-700">{{ tr('outliers', { count: row.outliers }) }}</p>
            </div>
            <p v-else-if="!row.samples.length" class="text-ink-faint">{{ tr('noSamples') }}</p>
            <p v-else-if="row.missing + row.duplicate === row.samples.length" class="text-ink-soft">{{ tr('noId') }}</p>
            <p v-if="row.excluded" class="text-xs leading-5 text-ink-soft">
              {{ tr('exclusions', { count: row.excluded, missing: row.missing, duplicate: row.duplicate, noRate: row.noRate }) }}
            </p>
            <p v-if="row.different" class="text-warning-700">{{ tr('mismatch') }}</p>
            <p v-if="row.unmatched" class="text-warning-700">{{ tr('unmatched', { count: row.unmatched }) }}</p>
            <footer class="mt-auto flex flex-wrap items-center gap-2 border-t border-rule pt-3">
              <span v-for="group in row.account.groups" :key="group" class="chip">{{ group }}</span>
              <button class="btn btn-ghost ml-auto font-semibold text-signal" @click="open(row.account)">{{ tr('details') }} <Icon name="chevronRight" size="sm" /></button>
            </footer>
          </article>
        </div>
        <p v-else class="panel text-center text-ink-soft">{{ tr(alertsOnly && rows.length ? 'emptyAlerts' : 'empty') }}</p>
        <nav v-if="pages > 1 || page > 1" class="flex flex-wrap items-center justify-center gap-2 sm:gap-4">
          <button class="btn btn-secondary" :disabled="page === 1" @click="load(page - 1)">{{ tr('prev') }}</button>
          {{ tr('page', { page, pages }) }}
          <button class="btn btn-secondary" :disabled="page >= pages" @click="load(page + 1)">{{ tr('next') }}</button>
        </nav>
      </template>
    </section>
    <BaseDialog :show="!!selected" width="extra-wide" :title="tr('details')"
      :close-on-escape="!saving" :show-close-button="!saving" @close="close">
      <form v-if="selected" id="audit-bill" autocomplete="off" class="space-y-4 text-sm" @submit.prevent="applyBill" @input="invalid = ''">
        <h2 class="break-all font-semibold">{{ selected.account.name }} · #{{ selected.account.id }}</h2>
        <div class="grid gap-4 md:grid-cols-3">
          <div class="space-y-2 md:col-span-2">
            <label for="bill" class="font-semibold">{{ tr('bill') }}</label>
            <p id="bill-hint" class="text-xs leading-5 text-ink-soft">{{ tr('billHint') }} {{ tr('amountHint') }}</p>
            <textarea id="bill" v-model="draft" :disabled="saving" class="input font-mono" rows="3" :placeholder="'req-001\t0.023\nreq-002\t0.041'" aria-describedby="bill-hint" spellcheck="false"></textarea>
            <p v-if="invalid" class="text-danger-700" role="alert">{{ invalid }}</p>
          </div>
          <div class="space-y-3">
            <label class="block">{{ tr('buy') }}<input v-model.trim="buy" :disabled="saving" class="input mt-1" id="buy" type="text" inputmode="decimal" :placeholder="tr('optional')" /></label>
            <label class="block">{{ tr('conversion') }}<input v-model.trim="conversion" :disabled="saving" class="input mt-1" id="conversion" type="text" inputmode="decimal" :placeholder="tr('optional')" /></label>
            <label class="block">{{ tr('sell') }}<input v-model.trim="sell" :disabled="saving" class="input mt-1" id="sell" type="text" inputmode="decimal" :placeholder="tr('optional')" /></label>
          </div>
        </div>
        <div class="space-y-1 text-xs leading-5 text-ink-soft">
          <p>{{ tr('saveHint') }}</p>
          <p>{{ tr('applied') }} {{ tr('thresholdHint', { threshold: tolerance }) }}</p>
          <p>{{ tr('scope') }}</p>
        </div>
        <p v-if="selected.unmatched" class="text-warning-700">{{ tr('unmatched', { count: selected.unmatched }) }}</p>
        <p v-if="!selected.samples.length">{{ tr('noSamples') }}</p>
        <div v-else class="overflow-x-auto" tabindex="0" role="region" :aria-label="tr('details')">
          <table class="w-full text-right text-xs tabular-nums">
            <thead><tr>
              <th v-for="key in columns" :key="key" scope="col">{{ tr(key) }}</th>
            </tr></thead>
            <tbody>
              <tr v-for="(s, index) in selected.samples" :key="index" :class="{ 'text-danger-700 bg-danger-50': s.outlier }">
                <td>
                  <div class="min-w-28 max-w-60 break-all font-mono">{{ s.request_id || '—' }}</div>
                  <b v-if="s.id_status !== 'unique'" class="block">{{ tr(s.id_status) }}</b>
                  <small>{{ timestamp(s.at) }}</small>
                </td>
                <td class="min-w-24 break-all">{{ s.model }}<small class="block">{{ s.group }}</small></td>
                <td>{{ num(s.base) }}</td>
                <td>{{ s.rate === null ? tr('fallback') : rate(s.rate) }}</td>
                <td>{{ num(s.cost) }}</td>
                <td>{{ num(s.debit) }}</td>
                <td>{{ num(s.difference) }}</td>
                <td>{{ num(s.limit) }}</td>
                <td>
                  {{ pct(s.deviation) }}
                  <b class="block">{{ tr(s.debit === null ? 'noMatch' : s.outlier === null ? 'incomparable' : s.outlier ? 'beyond' : 'within') }}</b>
                </td>
                <td>{{ s.charged }}</td>
                <td>{{ rate(s.sale_rate) }}</td>
                <td>{{ yuan(s.estimatedProfit) }} · {{ pct(s.estimatedMargin) }}</td>
              </tr>
            </tbody>
          </table>
        </div>
      </form>
      <template #footer>
        <button type="button" class="btn btn-ghost mr-auto" :disabled="saving" @click="clearBill">{{ tr('clear') }}</button>
        <button class="btn btn-secondary" :disabled="saving" @click="close">{{ t('common.cancel') }}</button>
        <button form="audit-bill" class="btn btn-primary" :disabled="saving">{{ saving ? t('common.saving') : tr('apply') }}</button>
      </template>
    </BaseDialog>
  </AppLayout>
</template>

<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import AppLayout from '@/components/layout/AppLayout.vue'
import BaseDialog from '@/components/common/BaseDialog.vue'
import Icon from '@/components/icons/Icon.vue'
import UpstreamAuditOverview from './UpstreamAuditOverview.vue'
import { apiClient } from '@/api/client'
import type { PaginatedResponse } from '@/types'
import { extractApiErrorMessage } from '@/utils/apiError'
import { auditAccount, parseBill, summarizeAudit, validAmount, type AuditAccount } from '@/utils/upstreamAudit'

const columns = ['request', 'model', 'base', 'rate', 'expected', 'actual', 'difference', 'limit', 'deviation', 'sales', 'saleRate', 'estimateAndMargin']
const { t, locale } = useI18n()
const tr = (key: string, args = {}) => t(`admin.upstreamAudit.${key}`, args)
const accounts = ref<AuditAccount[]>([])
const busy = ref(false), error = ref(''), search = ref(''), query = ref('')
const page = ref(1), pages = ref(1), alertsOnly = ref(false), tolerance = ref(5)
const overview = ref<InstanceType<typeof UpstreamAuditOverview>>()
const bills = ref(new Map<number, { text: string; amounts: Map<string, string>; account: AuditAccount }>())
const salePrice = ref<string | null>(null)
const rows = computed(() => accounts.value.map(account => {
  const bill = bills.value.get(account.id)
  const history = account.samples.flatMap(s => s.rate === null ? [] : [s.rate]).reverse()
  return { ...auditAccount(account, bill?.amounts ?? new Map(), tolerance.value, account.purchase_price ?? undefined, salePrice.value ?? undefined), history }
}))
const summary = computed(() => summarizeAudit(rows.value))
const visible = computed(() => alertsOnly.value ? rows.value.filter(row => row.different || row.outliers) : rows.value)
const selectedId = ref<number | null>(null)
const saving = ref(false)
const selected = computed(() => rows.value.find(row => row.account.id === selectedId.value))
const draft = ref(''), invalid = ref(''), buy = ref(''), sell = ref(''), conversion = ref('')

function billMetrics(from: string | null, until: string) {
  const start = from === null ? -Infinity : Date.parse(from)
  const end = Date.parse(until)
  const matches = Array.from(bills.value.values(), ({ account, amounts }) => {
    const samples = account.samples.filter(sample => {
      const time = Date.parse(sample.at)
      return time >= start && time < end
    })
    return auditAccount({ ...account, samples }, amounts, tolerance.value, account.purchase_price ?? undefined, salePrice.value ?? undefined)
  })
  const totals = summarizeAudit(matches)
  return [
    { label: 'billCount', value: totals.matched },
    { label: 'purchase', value: yuan(totals.purchase) },
    { label: 'scenarioProfit', value: yuan(totals.profit), color: profitColor(totals.profit) },
    { label: 'weightedMargin', value: pct(totals.margin) }
  ]
}

async function load(target: number, keyword = search.value) {
  if (busy.value) return
  busy.value = true
  error.value = ''
  const fetchPage = async (n: number) => {
    const { data } = await apiClient.get<PaginatedResponse<AuditAccount>>('/admin/usage/upstream-audit', {
      params: { page: n, search: keyword }
    })
    return data
  }
  try {
    let data = await fetchPage(target)
    if (target > 1 && (!data.items.length || target > data.pages)) data = await fetchPage(1)
    search.value = keyword
    accounts.value = data.items
    if (data.items.length) salePrice.value = data.items[0].sale_price ?? null
    for (const account of data.items) {
      const bill = bills.value.get(account.id)
      if (bill) bill.account.purchase_price = account.purchase_price
    }
    page.value = data.page
    pages.value = data.pages
  } catch (err) {
    error.value = extractApiErrorMessage(err, tr('loadError'))
  } finally {
    busy.value = false
  }
}
onMounted(() => load(1))

function open(account: AuditAccount) {
  const bill = bills.value.get(account.id)
  selectedId.value = account.id
  draft.value = bill?.text ?? ''
  buy.value = account.purchase_price ?? ''
  sell.value = salePrice.value ?? ''
  conversion.value = account.usd_to_credits ?? ''
  invalid.value = ''
}

function close() {
  selectedId.value = null
  draft.value = buy.value = sell.value = conversion.value = invalid.value = ''
}

function clearBill() {
  if (selectedId.value !== null) bills.value.delete(selectedId.value)
  draft.value = invalid.value = ''
}

function clearAll() {
  bills.value.clear()
}

async function applyBill() {
  if (saving.value || selectedId.value === null) return
  if ((buy.value && !validAmount(buy.value)) || (sell.value && !validAmount(sell.value))) {
    invalid.value = tr('invalidPrice')
    return
  }
  if (conversion.value && (!validAmount(conversion.value) || !/[1-9]/.test(conversion.value))) {
    invalid.value = tr('invalidConversion')
    return
  }
  const text = draft.value
  let amounts: Map<string, string>
  try {
    amounts = parseBill(text)
  } catch (err) {
    if (!(err instanceof SyntaxError)) throw err
    invalid.value = tr('invalid', { line: err.message })
    return
  }
  const account = selected.value!.account
  const changes: Pick<AuditAccount, 'purchase_price' | 'sale_price' | 'usd_to_credits'> = {}
  if (buy.value !== (account.purchase_price ?? '')) changes.purchase_price = buy.value || null
  if (sell.value !== (salePrice.value ?? '')) changes.sale_price = sell.value || null
  if (conversion.value !== (account.usd_to_credits ?? '')) changes.usd_to_credits = conversion.value || null
  if (Object.keys(changes).length) {
    saving.value = true
    invalid.value = ''
    try {
      await apiClient.put('/admin/usage/upstream-audit/' + account.id + '/prices', changes)
    } catch (err) {
      invalid.value = extractApiErrorMessage(err, tr('saveError'))
      return
    } finally {
      saving.value = false
    }
    if (!overview.value) return
    Object.assign(account, changes)
    if (changes.sale_price !== undefined) salePrice.value = changes.sale_price
    void overview.value.reload()
  }
  if (amounts.size) {
    bills.value.set(account.id, { text, amounts, account })
  } else {
    bills.value.delete(account.id)
  }
  close()
}

const timestamp = (iso: string) => new Date(iso).toLocaleString(locale.value, {
  timeZone: 'Asia/Shanghai', hourCycle: 'h23', dateStyle: 'medium', timeStyle: 'medium'
})
const num = (value: string | null) => value ?? '—'
const rate = (value: string | null) => value === null ? '—' : `×${value}`
const yuan = (value: string | null) => value === null ? '—' : `¥${value}`
const pct = (value: string | null) => value === null ? '—' : `${value}%`
const profitColor = (value: string | null) => !value || value === '0' ? '' : value.startsWith('-') ? 'text-danger-700' : 'text-success-700'

// Only chart coordinates use floating point. Labels and audit calculations keep the decimal strings.
function trend(history: string[]) {
  const rates = history.map(Number)
  const low = Math.min(...rates), span = Math.max(...rates) - low
  return rates.map((v, i) => `${90 * i / (rates.length - 1)},${span ? 22 - (v - low) / span * 20 : 12}`).join(' ')
}
</script>

<style scoped>
.audit { @apply text-sm tabular-nums; }
.panel { @apply rounded-xl border border-rule bg-surface p-4; overflow-wrap: anywhere; }
.cards { display: grid; gap: 1rem; grid-template-columns: repeat(auto-fit, minmax(min(100%, 20rem), 1fr)); }
dt, small { @apply text-xs text-ink-faint; }
dd { @apply my-1 text-xl font-semibold; }
strong { @apply my-1 block text-lg font-semibold; }
.badge-state, .chip { @apply rounded-md bg-paper px-2 py-1 text-xs font-medium text-ink-soft; }
.anomaly { @apply border-danger-400; }
.different { @apply border-warning-400; }
.anomaly .badge-state { @apply bg-danger-50 text-danger-700; }
.different .badge-state { @apply bg-warning-50 text-warning-700; }
.verified .badge-state { @apply bg-success-50 text-success-700; }
.pair { @apply flex flex-wrap justify-between gap-1 text-xs text-ink-soft; }
th, td { @apply border-b border-rule px-2 py-2; }
th { @apply whitespace-nowrap text-ink-faint; }
th:nth-child(-n+2), td:nth-child(-n+2) { @apply text-left; }
td:nth-child(n+3) { @apply whitespace-nowrap; }
</style>
